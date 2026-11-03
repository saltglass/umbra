//go:build unix

package engine

import (
	"errors"
	"io/fs"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// fakeDisk makes every folder one disk whose free space the test sets,
// measured often. Files written under folder take space from it as they
// grow (blocks in use: a Mac's file storage takes a whole file's space at
// its first write, Linux's as data arrives), so a download fills it.
type fakeDisk struct {
	folder   string
	capacity atomic.Int64
}

func newFakeDisk(t *testing.T, folder string, free int64) *fakeDisk {
	t.Helper()
	d := &fakeDisk{folder: folder}
	d.capacity.Store(free)
	origSpace, origEvery := diskSpace, spaceEvery
	diskSpace = func(string) (disk, error) { return disk{id: 1, free: d.capacity.Load() - d.used()}, nil }
	spaceEvery = 50 * time.Millisecond
	t.Cleanup(func() { diskSpace, spaceEvery = origSpace, origEvery })
	return d
}

func (d *fakeDisk) used() (n int64) {
	_ = filepath.WalkDir(d.folder, func(_ string, de fs.DirEntry, err error) error {
		if err == nil && !de.IsDir() {
			if fi, err := de.Info(); err == nil {
				if st, ok := fi.Sys().(*syscall.Stat_t); ok {
					n += st.Blocks * 512
				}
			}
		}
		return nil
	})
	return n
}

// setFree makes the disk have free bytes free now.
func (d *fakeDisk) setFree(free int64) { d.capacity.Store(free + d.used()) }

// A download that would take its disk below the space kept free waits,
// takes no slot, isn't started by force, and starts by itself once there's
// room. A running download claims what it still has to write, so a second
// that would fit alone waits for it; and it carries on until the disk
// actually reaches the level, then waits until all it needs fits.
func TestDownloadsWaitForDiskSpace(t *testing.T) {
	big := makeContent(t, "Big.First.In.Queue.2020", contentOpts{big: 3 << 20})
	small := makeContent(t, "Small.Second.2021", contentOpts{})
	s := startSeeder(t, seederOpts{}, big, small)
	const keep = 10 << 20
	folder := t.TempDir()
	d := newFakeDisk(t, folder, keep+100<<10) // room for neither
	e, _ := openEngine(t, &loopbackNet{}, engineOpts{down: folder, cfg: func(c *Config) {
		c.KeepFree = keep
		c.MaxActiveDownloads = 1
		c.DownloadLimitKBs = 400 // the big one takes several seconds
	}})
	hBig, _ := e.Add(AddRequest{Torrent: big.torrent, Category: cat})
	hSmall, _ := e.Add(AddRequest{Torrent: small.torrent, Category: cat})

	waiting := func(st Status) bool { return st.State == StateQueued && st.Space != nil }
	st := waitFor(t, e, hBig, "waiting for disk space", 10*time.Second, waiting)
	if st.Space.Need != big.totalLen || st.Space.Keep != keep || st.Space.Free != keep+100<<10 || st.Space.Others != 0 {
		t.Errorf("why the big one waits: %+v (needs %d)", *st.Space, big.totalLen)
	}
	waitFor(t, e, hSmall, "waiting for disk space", 10*time.Second, waiting)
	// Force start skips the queue, not the disk.
	if err := e.ForceStart([]string{hBig}, true); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if isRunning(e, hBig) || isRunning(e, hSmall) {
		t.Fatal("a download started with no room on its disk")
	}
	if err := e.ForceStart([]string{hBig}, false); err != nil {
		t.Fatal(err)
	}

	// Room for the big one and a little more: it runs; the small one waits
	// for the disk (not for the slot the big one has), the big one's claim
	// named as other downloads'.
	d.setFree(keep + big.totalLen + 200<<10)
	feed(t, e, hBig, s)
	st = waitFor(t, e, hSmall, "waiting behind the big one's claim", 10*time.Second, waiting)
	if st.Space.Others <= 0 || st.Space.Others > big.totalLen {
		t.Errorf("the others' claim: %+v", *st.Space)
	}
	waitFor(t, e, hBig, "a start on the big one", 30*time.Second, func(st Status) bool { return st.Have > 256<<10 })

	// Something else takes space: the big one no longer fits, but the disk
	// is still above the level, so it carries on.
	d.setFree(keep + 1<<20)
	time.Sleep(300 * time.Millisecond)
	if st := status(t, e, hBig); !isRunning(e, hBig) || st.Space != nil {
		t.Errorf("a running download stopped above the level: %+v", st.Space)
	}
	// The disk reaches the level: it stops, and says why.
	d.setFree(keep - 1<<20)
	waitFor(t, e, hBig, "stopping at the level", 10*time.Second, waiting)
	if isRunning(e, hBig) {
		t.Error("still running with the disk at the level")
	}

	// Room again: the big one starts by itself and finishes. Meanwhile the
	// small one still waits: the big one has claimed all but 300 KB.
	d.setFree(keep + status(t, e, hBig).Left + 300<<10)
	feed(t, e, hBig, s)
	time.Sleep(300 * time.Millisecond)
	if st := status(t, e, hSmall); !waiting(st) || isRunning(e, hSmall) {
		t.Errorf("the small one with no room: %+v", st.Space)
	}
	waitFor(t, e, hBig, "the big one to finish", 60*time.Second, func(st Status) bool { return st.Progress >= 1 })
	d.setFree(keep + small.totalLen + 300<<10)
	feed(t, e, hSmall, s)
	waitFor(t, e, hSmall, "the small one to finish", 30*time.Second, func(st Status) bool { return st.Progress >= 1 && st.Space == nil })

	// With the level off, nothing waits.
	d.setFree(0)
	hThird, _ := e.Add(AddRequest{Torrent: makeContent(t, "Third.2022", contentOpts{}).torrent, Category: cat})
	waitFor(t, e, hThird, "waiting on a full disk", 10*time.Second, waiting)
	cfg := e.Config()
	cfg.KeepFree = 0
	e.Configure(cfg)
	eventually(t, "a download to start with the level off", func() bool { return isRunning(e, hThird) })
	if st := status(t, e, hThird); st.Space != nil {
		t.Errorf("still says it waits for space: %+v", st)
	}
}

// A disk whose free space can't be told holds nothing back.
func TestUnknownFreeSpaceHoldsNothingBack(t *testing.T) {
	a := makeContent(t, "Unknown.Disk.2020", contentOpts{})
	orig := diskSpace
	diskSpace = func(string) (disk, error) { return disk{free: -1}, errors.New("can't tell") }
	t.Cleanup(func() { diskSpace = orig })
	e, _ := openEngine(t, &loopbackNet{}, engineOpts{cfg: func(c *Config) { c.KeepFree = 10 << 20 }})
	h, _ := e.Add(AddRequest{Torrent: a.torrent, Category: cat})
	eventually(t, "the download to start", func() bool { return isRunning(e, h) })
	if st := status(t, e, h); st.Space != nil {
		t.Errorf("waits for space on a disk nobody can measure: %+v", st)
	}
}
