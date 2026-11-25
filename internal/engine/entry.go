package engine

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/metainfo"
)

const torrentsDir = "torrents"

// entry is one torrent the engine knows about: its saved record plus what is
// true of it right now. The engine's mutex guards all of it.
type entry struct {
	rec record
	// info is the torrent's details, once known.
	info *metainfo.Info
	// t is the anacrolix torrent, while the torrent is handed to the client
	// (running); nil while it is queued, stopped or being checked. A torrent
	// that isn't running has no connections and moves no data (one that was paused in
	// place, see parked, still announces to its trackers now and then).
	t       *torrent.Torrent
	started time.Time
	gone    chan struct{} // closed when the torrent stops running; ends its watcher
	// parked is the torrent while it is paused in place (see parkRunning): still
	// in the client, with no connections and no data moving either way. parkedMax
	// is the connection limit to give it back when it runs again, and
	// parkedPeers the peers to dial then (see parkRunning). baseDown and
	// baseUp are what the client's counters already held when it last started
	// running (a parked torrent's counters carry on from the run before).
	parked           *torrent.Torrent
	parkedMax        int
	parkedPeers      []torrent.PeerInfo
	baseDown, baseUp int64

	// have is the bytes verified so far, of all files; wantSize and
	// haveWant are the same for the files not skipped (see measure).
	have               int64
	wantSize, haveWant int64
	// verifying: the engine is checking its files against the pieces; cancel
	// ends the check (the torrent was removed).
	verifying bool
	cancel    chan struct{}
	// busy names something the engine is doing to its files ("moving").
	// moveLive: the move lets it keep seeding (see movable.go).
	busy      string
	moveLive  bool
	retryMove time.Time
	// mc is its storage while it is loaded in the client (see movable.go).
	mc *movableClient
	// problem is set when its files can't be read or written (Error) and
	// missing when finished files have gone (MissingFiles). Start or a
	// recheck clears them.
	problem string
	missing bool

	// What this run has moved, on top of what the record holds.
	liveUp, liveDown int64
	prevUp, prevDown int64
	upRate, downRate float64
	lastRecv         time.Time
	lastSent         time.Time
	peers, seeds     int
	// trackerEdits counts SetTrackers calls, so a slow name lookup for an
	// older edit doesn't undo a newer one.
	trackerEdits int
	// peerRates measures each connection's speeds for the Peers tab.
	peerRates *peerMeter
	nextDHT   time.Time
	// lastNudge is when its connections were last made anew (stall.go), and
	// stallRetries how many times in a row since then nothing arrived.
	lastNudge    time.Time
	stallRetries int
	// redial is the peers to dial again once the connections the stall
	// safeguard closed are gone (see redialLocked).
	redial *redial
	// space says why it waits for disk space, while it does (space.go).
	space *SpaceWait
	// share is its own speed limiters, made when it first runs (share.go).
	share *share
	dirty bool
}

func (en *entry) running() bool { return en.t != nil }

func (en *entry) complete() bool {
	return en.rec.HaveInfo && en.wantSize > 0 && en.haveWant >= en.wantSize
}

// emptyTorrent is a torrent of no bytes at all (it still finishes).
// hasNoData: nothing to download (an empty torrent, or every file skipped).
func (en *entry) hasNoData() bool { return en.rec.HaveInfo && en.wantSize == 0 }

func (en *entry) done() bool { return en.complete() || en.hasNoData() }

func (e *Engine) torrentPath(hash string) string {
	return filepath.Join(e.dir, torrentsDir, hash+".torrent")
}

// load brings back the torrents in the records. Finished ones are not
// checked again: the piece database says which pieces are good.
func (e *Engine) load() error {
	recs, err := e.st.all()
	if err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, r := range recs {
		if r.Pending {
			// A magnet the Add dialog was waiting on when Umbra stopped:
			// nobody is waiting any more.
			if err := e.st.remove(r.Hash); err != nil {
				return err
			}
			_ = os.Remove(e.torrentPath(r.Hash))
			continue
		}
		en := &entry{rec: r}
		if r.HaveInfo {
			if err := e.readInfo(en); err != nil {
				e.logger.Warn("a saved torrent can't be read; it is listed with an error", "hash", r.Hash, "error", err)
				en.problem = "its saved .torrent file can't be read: " + err.Error()
			}
		}
		if en.info != nil {
			en.have = e.verifiedBytes(en)
			e.measure(en)
		}
		if en.rec.Private {
			e.priv.set(r.Hash, true)
		}
		e.ents[r.Hash] = en
	}
	e.checkFilesLocked()
	return nil
}

// readInfo reads the saved .torrent file into en.info.
func (e *Engine) readInfo(en *entry) error {
	b, err := os.ReadFile(e.torrentPath(en.rec.Hash))
	if err != nil {
		return err
	}
	mi, err := metainfo.Load(bytes.NewReader(b))
	if err != nil {
		return err
	}
	info, err := mi.UnmarshalInfo()
	if err != nil {
		return err
	}
	en.info = &info
	return nil
}

// verifiedBytes is how many bytes of a torrent the piece database says are
// good, without reading any file.
func (e *Engine) verifiedBytes(en *entry) int64 {
	var n int64
	ih := metainfo.NewHashFromHex(en.rec.Hash)
	for i := range en.info.NumPieces() {
		c, err := e.pc.Get(metainfo.PieceKey{InfoHash: ih, Index: i})
		if err == nil && c.Ok && c.Complete {
			n += en.info.Piece(i).Length()
		}
	}
	return n
}

// ---- what the torrents look like from outside

// Status is a torrent as the outside world sees it.
type Status struct {
	Hash     string
	Name     string
	Category string
	Tags     []string
	State    State
	// Message says what is wrong, for the Error state.
	Message  string
	Progress float64
	// Size is the bytes of the files not skipped, Have the verified ones of
	// those, Left the rest; TotalSize counts every file.
	Size, Have, Left int64
	TotalSize        int64
	// Speed and UpSpeed are bytes per second.
	Speed      int64
	UpSpeed    int64
	Downloaded int64
	// Position is its place in the queue (lower runs first).
	Position int64
	// Force: force-started, ignoring the queue limits.
	Force bool
	// Held: it would run, but the engine is held or the VPN is down.
	Held        bool
	ETA         time.Duration
	SavePath    string
	ContentPath string
	Ratio       float64
	SeedingTime time.Duration
	Added       time.Time
	Completed   *time.Time
	// Seeds and Peers are the connected seeds and the connected peers that
	// aren't seeds; SwarmSeeds and SwarmPeers the tracker's totals of each.
	Seeds      int
	SwarmSeeds int
	Peers      int
	SwarmPeers int
	Uploaded   int64
	// Limits are its own share and speed limits; InForce the limits it
	// works to, resolved (goals.go).
	Limits  Limits
	InForce InForce
	// AtGoal is the seed goal it was stopped at, if it was.
	AtGoal Goal
	// Space says why it is waiting for disk space, while it is (Queued,
	// with no slot taken); nil otherwise.
	Space *SpaceWait
	// OwnFiles: Umbra made it from the person's own files and seeds it
	// from where they are (record.OwnFiles). Deleting its files deletes
	// their originals.
	OwnFiles bool
}

func (e *Engine) statusLocked(en *entry, now time.Time) Status {
	r := en.rec
	s := Status{
		Hash: r.Hash, Name: r.Name, Category: r.Category, Tags: append([]string(nil), r.Tags...),
		Size: en.wantSize, Have: en.haveWant, TotalSize: r.Size, SavePath: r.SavePath,
		Downloaded: en.downloaded(), Position: r.Position, Force: r.Force, Added: r.Added, Completed: r.Completed,
		Uploaded: en.uploaded(), SeedingTime: time.Duration(r.SeedSeconds) * time.Second,
		Peers: en.peers, Seeds: en.seeds, SwarmSeeds: e.trk.swarmSeeds(r.Hash), SwarmPeers: e.trk.swarmPeers(r.Hash),
		Message: en.problem, Limits: r.limits(), InForce: e.inForceLocked(en), AtGoal: r.AtGoal,
		Ratio: en.ratio(), OwnFiles: r.OwnFiles,
	}
	if s.Name == "" {
		s.Name = r.Hash
	}
	s.ContentPath = filepath.Join(r.SavePath, s.Name)
	if en.wantSize > 0 {
		s.Left = max(en.wantSize-en.haveWant, 0)
		s.Progress = min(float64(en.haveWant)/float64(en.wantSize), 1)
	} else if en.hasNoData() {
		s.Progress = 1
	}
	if en.running() {
		s.UpSpeed = int64(en.upRate)
	}
	if en.running() && !en.done() {
		s.Speed = int64(en.downRate)
		if s.Speed > 0 {
			s.ETA = time.Duration(float64(s.Left) / en.downRate * float64(time.Second))
		}
	}
	s.State = e.stateLocked(en, now)
	if en.space != nil && s.State == StateQueued {
		w := *en.space
		s.Space = &w
	}
	s.Held = e.blockedLocked() && !en.rec.Stopped && en.problem == "" && !en.missing
	return s
}

func (en *entry) uploaded() int64   { return en.rec.Uploaded + en.liveUp }
func (en *entry) downloaded() int64 { return en.rec.Downloaded + en.liveDown }

// stateLocked translates what the engine knows into Umbra's own states
// (internal/torrent), with the same meanings the other clients' states have:
//
//   - Metadata: no details yet (a magnet link), and not stopped.
//   - Checking: its files are being checked against the pieces.
//   - Moving: its files are being moved to another folder.
//   - Error and MissingFiles: its files can't be written, or have gone.
//   - Paused / SeedingPaused: someone stopped it, unfinished or finished.
//   - Queued: unfinished and waiting for a download slot (or for the VPN).
//   - Seeding: finished, whether it is uploading or waiting for one of the
//     limited seeding slots (qBittorrent's "queuedUP" counts as seeding too).
//   - SeedingStalled: finished and uploading, but nobody has been served
//     for StalledAfter.
//   - Downloading / Stalled: receiving data, or nothing has arrived for
//     StalledAfter (qBittorrent's "stalledDL").
func (e *Engine) stateLocked(en *entry, now time.Time) State {
	stalled := e.settings().StalledAfter
	// While everything is held (the VPN is down), unfinished torrents wait:
	// they read as Queued, not as stuck without details, so cleanup's
	// "stuck" rules don't count a hold against them.
	blocked := e.blockedLocked() && !en.running()
	switch {
	case en.verifying:
		return StateChecking
	case en.busy != "":
		return StateMoving
	case en.missing:
		return StateMissingFiles
	case en.problem != "":
		return StateError
	case en.rec.Stopped:
		if en.done() {
			return StateSeedingPaused
		}
		return StatePaused
	case blocked && !en.done():
		return StateQueued
	case !en.rec.HaveInfo:
		return StateMetadata
	case en.done():
		if en.running() && now.Sub(latest(en.lastSent, en.started)) >= stalled {
			return StateSeedingStalled
		}
		return StateSeeding
	case !en.running():
		return StateQueued
	case now.Sub(latest(en.lastRecv, en.started)) >= stalled:
		return StateStalled
	}
	return StateDownloading
}

func latest(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// ---- files

// fileList is the torrent's files, named as the other clients name them:
// relative to the save path, with the torrent's own name first (the folder of
// a torrent of several files, the file itself for a torrent of one). This is
// also where anacrolix's file storage puts them.
func fileList(info *metainfo.Info) []fileInfo {
	var out []fileInfo
	for _, f := range info.UpvertedFiles() {
		parts := append([]string{info.BestName()}, f.BestPath()...)
		out = append(out, fileInfo{Name: filepath.ToSlash(filepath.Join(parts...)), Size: f.Length})
	}
	return out
}

type fileInfo struct {
	Name string
	Size int64
}

// inside joins a torrent's file name onto its folder and says whether the
// result is still inside that folder (a torrent file with ".." in its names
// must never reach outside it).
func inside(folder, name string) (string, bool) {
	p := filepath.Join(folder, filepath.FromSlash(name))
	rel, err := filepath.Rel(folder, p)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return p, true
}

// filesPresent reports whether every wanted file of a finished torrent is on
// disk at its full size, and names the first that isn't. A skipped file
// (prios, as in the record: nil means every file is wanted) is never looked
// for: it may be absent, or partly there from the pieces it shares with a
// wanted file.
func filesPresent(info *metainfo.Info, folder string, prios []Priority) (bool, string) {
	for i, f := range fileList(info) {
		if i < len(prios) && prios[i] == PrioritySkip {
			continue
		}
		p, ok := inside(folder, f.Name)
		if !ok {
			return false, f.Name
		}
		st, err := os.Stat(p)
		if err != nil || st.Size() < f.Size {
			return false, f.Name
		}
	}
	return true, ""
}

// fileCheck is one finished torrent's files being looked for. Looking takes a
// moment per file on a network share, so the regular sweep (sweepFiles) does
// it without holding the engine's lock: what to check is noted under the lock,
// the files are looked at, and the answers are applied under the lock again.
type fileCheck struct {
	en     *entry
	info   *metainfo.Info
	folder string
	prios  []Priority
	ok     bool
	name   string // the first file that isn't there
}

// fileChecksLocked notes which torrents' files to look for: finished ones
// whose files aren't being checked or moved. A torrent that finished once but
// was then given a file it hadn't downloaded is downloading again, and that
// file isn't there yet, so it's left alone until it's done.
func (e *Engine) fileChecksLocked() []fileCheck {
	var out []fileCheck
	for _, en := range e.ents {
		if en.rec.Completed == nil || !en.done() || en.verifying || en.busy != "" || en.info == nil {
			continue
		}
		out = append(out, fileCheck{en: en, info: en.info, folder: en.rec.SavePath, prios: slices.Clone(en.rec.Priorities)})
	}
	return out
}

func lookForFiles(checks []fileCheck) {
	for i := range checks {
		c := &checks[i]
		c.ok, c.name = filesPresent(c.info, c.folder, c.prios)
	}
}

// applyFileChecksLocked marks torrents whose files have gone as missing (and
// clears it when they come back). An answer is dropped when the torrent was
// removed, moved or started being checked while its files were looked at.
func (e *Engine) applyFileChecksLocked(checks []fileCheck) {
	for _, c := range checks {
		en := c.en
		if e.ents[en.rec.Hash] != en || en.verifying || en.busy != "" || en.rec.SavePath != c.folder {
			continue
		}
		switch {
		case !c.ok && !en.missing:
			en.missing = true
			e.logger.Warn("a finished torrent's files have gone", "torrent", en.rec.Name, "file", c.name)
			e.stopRunning(en)
		case c.ok && en.missing:
			en.missing = false
		}
	}
}

// checkFilesLocked looks for finished torrents whose files have gone (or have
// come back), all under the lock (at startup, before anything else runs).
func (e *Engine) checkFilesLocked() {
	checks := e.fileChecksLocked()
	lookForFiles(checks)
	e.applyFileChecksLocked(checks)
}

// sweepFiles is checkFilesLocked without holding the lock while files are
// looked at, so the Queue and the rest of the engine don't wait for a slow disk.
func (e *Engine) sweepFiles() {
	e.mu.Lock()
	checks := e.fileChecksLocked()
	e.mu.Unlock()
	lookForFiles(checks)
	e.mu.Lock()
	e.applyFileChecksLocked(checks)
	e.mu.Unlock()
}
