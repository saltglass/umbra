package engine

import "time"

// Keeping space free (M4). Settings → Downloads' low-space level (Config.KeepFree)
// is kept free on every download disk. A download starts only when all it
// still has to write fits above that level, after what the other downloads
// on that disk still have to write; until then it waits, as "Waiting for
// disk space", without taking a download slot, and starts by itself once
// there is room. Running downloads are counted first, then the waiting ones
// claim what's left in queue order, so two that each fit alone don't both
// start when only one fits.
//
// A running download carries on until its disk actually reaches the level,
// even when it no longer "fits" (free space moves as other programs write):
// judged afresh each beat, one near the edge would start and stop over and
// over. Stopped there, it starts again only once all it needs fits.
//
// Free space is measured every spaceEvery, outside the engine's lock: asking
// a network disk (NFS) can hang, and that must never freeze the engine.

// spaceEvery is how often the download disks' free space is measured (a
// variable so tests needn't wait).
var spaceEvery = 5 * time.Second

// disk is what diskSpace tells of the disk a folder is on.
type disk struct {
	// id is the same for every folder on the same disk.
	id uint64
	// free is the bytes free, or -1 when it can't be told (that disk then
	// holds nothing back).
	free int64
}

// SpaceWait says why a download is waiting for disk space: it still has Need
// bytes to write, its disk has Free, Keep is to be kept free, and Others is
// what the other downloads on that disk still have to write.
type SpaceWait struct {
	Need, Free, Keep, Others int64
}

// FreeSpace is the bytes free on the disk holding folder, or on the nearest
// folder above it that exists (a download folder is made on first use).
func FreeSpace(folder string) (int64, error) {
	d, err := diskSpace(folder)
	return d.free, err
}

// measureSpace measures the disks of the folders downloads write to. It
// takes the engine's lock only to read the folders and store the answers.
func (e *Engine) measureSpace(now time.Time) {
	e.mu.Lock()
	e.measured, e.unmeasured = now, false
	if e.settings().KeepFree <= 0 {
		e.disks = nil
		e.mu.Unlock()
		return
	}
	folders := map[string]bool{}
	for _, en := range e.ents {
		if en.rec.HaveInfo && !en.done() && !en.rec.Stopped {
			folders[en.rec.SavePath] = true
		}
	}
	e.mu.Unlock()

	disks := make(map[string]disk, len(folders))
	for f := range folders {
		d, err := diskSpace(f)
		if err != nil {
			d = disk{free: -1}
		}
		disks[f] = d
	}

	e.mu.Lock()
	e.disks = disks
	e.mu.Unlock()
}

// spaceDue says whether the disks should be measured before this beat.
func (e *Engine) spaceDue(now time.Time) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.unmeasured || now.Sub(e.measured) >= spaceEvery
}

// roomOn is the room on each measured download disk: its free space less
// the space kept free and what its running downloads still have to write.
func (e *Engine) roomOn(downloads []*entry, keep int64) map[uint64]int64 {
	room := map[uint64]int64{}
	if keep <= 0 {
		return room
	}
	for _, en := range downloads {
		d, measured := e.disks[en.rec.SavePath]
		if !measured || d.free < 0 {
			continue
		}
		if _, seen := room[d.id]; !seen {
			room[d.id] = d.free - keep
		}
		if en.running() {
			room[d.id] -= en.left()
		}
	}
	return room
}

// roomFor decides whether a download may run as far as its disk goes (see
// the top of this file), given the room roomOn found, less what the waiting
// downloads before it have claimed. claim takes its part of the room, once
// it does start. When it must wait, en.space says why.
func (e *Engine) roomFor(en *entry, keep int64, room map[uint64]int64) (ok bool, claim func()) {
	none := func() {}
	if keep <= 0 {
		return true, none
	}
	d, measured := e.disks[en.rec.SavePath]
	if !measured {
		// A folder not measured yet (a new download, or the level just set):
		// measure it now. One already running carries on meanwhile.
		e.unmeasured = true
		e.poke()
		return en.running(), none
	}
	if d.free < 0 {
		return true, none
	}
	need := en.left()
	if en.running() {
		if d.free > keep {
			return true, none // already counted in room
		}
		en.space = &SpaceWait{Need: need, Free: d.free, Keep: keep}
		return false, none
	}
	if need > room[d.id] {
		en.space = &SpaceWait{Need: need, Free: d.free, Keep: keep, Others: max(d.free-keep-room[d.id], 0)}
		return false, none
	}
	return true, func() { room[d.id] -= need }
}

// left is what a download still has to write, of the files not skipped.
func (en *entry) left() int64 { return max(en.wantSize-en.haveWant, 0) }
