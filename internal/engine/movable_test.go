package engine

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/anacrolix/torrent"
)

// client is the engine's current anacrolix client: the same pointer before
// and after something means nothing made the client anew.
func client(e *Engine) *torrent.Client {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.cl
}

func isStale(e *Engine, hash string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.stale[hash]
}

// Moving a downloading torrent keeps it in the client: the client isn't
// made anew, another torrent carries on with the same handle, and the
// moved one (tracker-only, so it would be tracker-blind if it had been
// dropped and added again) still finishes.
func TestMoveMidDownloadKeepsTheClient(t *testing.T) {
	tr := startTracker(t)
	a := trackerContent(t, tr, "Move.Me.2024", 3<<20)
	b := trackerContent(t, tr, "Stay.Put.2024", 3<<20)
	s := startSeeder(t, seederOpts{}, a, b)
	tr.set(a.hash, "", s.addr())
	tr.set(b.hash, "", s.addr())
	e, cfg := openEngine(t, &loopbackNet{}, engineOpts{cfg: func(c *Config) { c.DownloadLimitKBs = 800 }})
	ha, _ := e.Add(AddRequest{Torrent: a.torrent})
	hb, _ := e.Add(AddRequest{Torrent: b.torrent})
	unstickByClosing(t, e, ha)
	unstickByClosing(t, e, hb)
	waitFor(t, e, ha, "a start", 30*time.Second, func(s Status) bool { return s.Have > 300<<10 })

	cl, tb := client(e), engineTorrent(e, hb)()
	to := filepath.Join(t.TempDir(), "moved")
	if err := e.SetFolder(ha, to); err != nil {
		t.Fatal(err)
	}
	if client(e) != cl || isStale(e, ha) {
		t.Fatal("the move took the torrent out of the client")
	}
	if engineTorrent(e, hb)() != tb {
		t.Error("the other torrent was interrupted")
	}
	st := waitFor(t, e, ha, "finishing in the new folder", 60*time.Second, func(s Status) bool { return s.Progress >= 1 })
	if st.SavePath != to {
		t.Errorf("save path %s", st.SavePath)
	}
	sameFiles(t, to, a)
	if _, err := os.Stat(filepath.Join(cfg.Folder, a.name)); !os.IsNotExist(err) {
		t.Error("the old folder is still there")
	}
}

// A finished torrent moved to another filesystem is copied while it
// seeds, then switched over; it keeps serving peers from the new folder.
func TestMoveOfAFinishedTorrentCopiesWhileSeeding(t *testing.T) {
	orig := sameFilesystem
	sameFilesystem = func(string, string) bool { return false } // every move is a copy
	t.Cleanup(func() { sameFilesystem = orig })

	c := makeContent(t, "Copy.Me.2024", contentOpts{big: 2 << 20})
	s := startSeeder(t, seederOpts{}, c)
	e, cfg := openEngine(t, &loopbackNet{}, engineOpts{})
	hash, _ := e.Add(AddRequest{Torrent: c.torrent})
	feed(t, e, hash, s)
	waitFor(t, e, hash, "finishing", 30*time.Second, func(s Status) bool { return s.Progress >= 1 })

	cl := client(e)
	to := filepath.Join(t.TempDir(), "elsewhere")
	if err := e.SetFolder(hash, to); err != nil {
		t.Fatal(err)
	}
	if client(e) != cl || isStale(e, hash) || !isRunning(e, hash) {
		t.Fatal("the finished torrent stopped seeding for the move")
	}
	sameFiles(t, to, c)
	if _, err := os.Stat(filepath.Join(cfg.Folder, c.name, "movie.mkv")); !os.IsNotExist(err) {
		t.Error("the original wasn't deleted after the copy")
	}
	// A new peer gets the whole torrent from the new folder.
	l := leech(t, c, e.Port())
	eventually(t, "the leech to finish", func() bool { return l.BytesMissing() == 0 })
}

// With an incomplete folder, a download stays there until it finishes and
// then moves to its own folder, without leaving the client.
func TestIncompleteFolder(t *testing.T) {
	c := makeContent(t, "Incomplete.2024", contentOpts{big: 2 << 20})
	s := startSeeder(t, seederOpts{}, c)
	inc := filepath.Join(t.TempDir(), "incomplete")
	e, cfg := openEngine(t, &loopbackNet{}, engineOpts{cfg: func(c *Config) {
		c.IncompleteFolder = inc
		c.DownloadLimitKBs = 1000
	}})
	hash, _ := e.Add(AddRequest{Torrent: c.torrent})
	if st := status(t, e, hash); st.SavePath != inc {
		t.Fatalf("it should start in the incomplete folder, not %s", st.SavePath)
	}
	feed(t, e, hash, s)
	cl := client(e)
	st := waitFor(t, e, hash, "moving to its folder once finished", 30*time.Second, func(s Status) bool {
		return s.Progress >= 1 && s.SavePath == cfg.Folder && s.State != StateMoving
	})
	if !sharing(st.State) {
		t.Errorf("state %s after the move", st.State)
	}
	if client(e) != cl || isStale(e, hash) {
		t.Error("finishing the move took it out of the client")
	}
	sameFiles(t, cfg.Folder, c)
	if _, err := os.Stat(filepath.Join(inc, c.name)); !os.IsNotExist(err) {
		t.Error("it left its folder in the incomplete folder")
	}

	// The plan is done: a restart doesn't move it again.
	e.mu.Lock()
	final := e.ents[hash].rec.FinalPath
	e.mu.Unlock()
	if final != "" {
		t.Errorf("final path %q still set", final)
	}
}

// Choosing a folder by hand while a torrent waits in the incomplete folder
// cancels the plan: it finishes where the person put it.
func TestMoveByHandOverridesTheIncompleteFolder(t *testing.T) {
	inc := filepath.Join(t.TempDir(), "incomplete")
	e, _ := openEngine(t, &loopbackNet{}, engineOpts{cfg: func(c *Config) { c.IncompleteFolder = inc }})
	hash, err := e.Add(AddRequest{Torrent: makeContent(t, "By.Hand.2024", contentOpts{}).torrent, Stopped: true})
	if err != nil {
		t.Fatal(err)
	}
	mine := filepath.Join(t.TempDir(), "mine")
	if err := e.SetFolder(hash, mine); err != nil {
		t.Fatal(err)
	}
	e.mu.Lock()
	rec := e.ents[hash].rec
	e.mu.Unlock()
	if rec.SavePath != mine || rec.FinalPath != "" {
		t.Errorf("save %s final %q", rec.SavePath, rec.FinalPath)
	}
}

// A move that fails part way puts back the files it had moved, so they are
// all in the torrent's recorded folder again and trying again works. The
// torrent's own folder is made read-only, so Subs/en.srt (first, in a folder
// of its own) moves and movie.mkv (next, straight in it) can't.
func TestAFailedMovePutsBackWhatItMoved(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can rename out of a read-only folder")
	}
	check := func(t *testing.T, c *content, folder string) {
		t.Helper()
		for rel, data := range c.files {
			got, err := os.ReadFile(filepath.Join(folder, c.name, filepath.FromSlash(rel)))
			if err != nil || len(got) != len(data) {
				t.Errorf("%s isn't whole in %s: %v", rel, folder, err)
			}
		}
	}
	lock := func(t *testing.T, c *content) func() {
		t.Helper()
		if err := os.Chmod(c.root, 0o555); err != nil { //nolint:gosec // a test folder
			t.Fatal(err)
		}
		return func() { _ = os.Chmod(c.root, 0o755) } //nolint:gosec // a test folder
	}

	t.Run("not loaded", func(t *testing.T) {
		c := makeContent(t, "Locked.2020", contentOpts{})
		info, err := c.mi.UnmarshalInfo()
		if err != nil {
			t.Fatal(err)
		}
		to := t.TempDir()
		unlock := lock(t, c)
		if err := moveFiles(&info, c.parent, to); err == nil {
			t.Fatal("the move worked from a read-only folder")
		}
		unlock()
		check(t, c, c.parent)
		if _, err := os.Stat(filepath.Join(to, c.name)); err == nil {
			t.Errorf("the failed move left %s behind", filepath.Join(to, c.name))
		}
		if err := moveFiles(&info, c.parent, to); err != nil {
			t.Fatalf("trying again: %v", err)
		}
		check(t, c, to)
	})

	t.Run("loaded", func(t *testing.T) {
		c := makeContent(t, "LockedLoaded.2020", contentOpts{})
		e, _ := openEngine(t, &loopbackNet{}, engineOpts{})
		hash, _ := e.Add(AddRequest{Torrent: c.torrent, Category: cat, SavePath: c.parent})
		waitFor(t, e, hash, "being finished", 20*time.Second, func(s Status) bool { return s.Progress >= 1 })
		to := t.TempDir()
		unlock := lock(t, c)
		if err := e.SetFolder(hash, to); err == nil {
			t.Fatal("the move worked from a read-only folder")
		}
		unlock()
		check(t, c, c.parent)
		if st := status(t, e, hash); st.SavePath != c.parent {
			t.Errorf("the torrent's folder is %s after a failed move", st.SavePath)
		}
		if err := e.SetFolder(hash, to); err != nil {
			t.Fatalf("trying again: %v", err)
		}
		check(t, c, to)
	})
}
