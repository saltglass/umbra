package engine

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestMagnetGetsItsDetailsFromAPeer(t *testing.T) {
	c := makeContent(t, "Magnet.Movie.2021", contentOpts{})
	s := startSeeder(t, seederOpts{}, c)
	e, cfg := openEngine(t, &loopbackNet{}, engineOpts{})

	hash, err := e.Add(AddRequest{Magnet: c.magnet(), Category: cat})
	if err != nil {
		t.Fatal(err)
	}
	st := status(t, e, hash)
	if st.State != StateMetadata || st.Size != 0 {
		t.Fatalf("before any peer: %+v", st)
	}
	if src, err := e.Source(hash); err != nil || src.Magnet == "" || src.Torrent != nil {
		t.Fatalf("source of a magnet: %+v %v", src, err)
	}
	if l, err := e.Layout(hash); err != nil || len(l.Files) != 0 || l.Folder != cfg.Folder {
		t.Fatalf("layout before details: %+v %v", l, err)
	}
	feed(t, e, hash, s)
	st = waitFor(t, e, hash, "finishing", 30*time.Second, func(s Status) bool { return s.Progress >= 1 })
	if st.Name != c.name || st.Size != c.totalLen {
		t.Errorf("after details: %+v", st)
	}
	sameFiles(t, cfg.Folder, c)
	// The details were saved as a .torrent file, and the magnet link let go.
	src, err := e.Source(hash)
	if err != nil || len(src.Torrent) == 0 || src.Magnet != "" {
		t.Fatalf("source after details: %d bytes, magnet %q, %v", len(src.Torrent), src.Magnet, err)
	}
	l, err := e.Layout(hash)
	if err != nil || len(l.Files) != 3 || l.Files[0].Name == "" || !strings.HasPrefix(l.Files[0].Name, c.name+"/") {
		t.Fatalf("layout: %+v %v", l, err)
	}
}

func TestPauseAndResume(t *testing.T) {
	c := makeContent(t, "Pause.Me.2022", contentOpts{big: 3 << 20})
	s := startSeeder(t, seederOpts{}, c)
	nw := &loopbackNet{}
	e, cfg := openEngine(t, nw, engineOpts{cfg: func(c *Config) { c.DownloadLimitKBs = 600 }})

	// Added stopped: no network use at all.
	hash, err := e.Add(AddRequest{Torrent: c.torrent, Category: cat, Stopped: true})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if st := status(t, e, hash); st.State != StatePaused || isRunning(e, hash) {
		t.Fatalf("added stopped: %+v", st)
	}
	if err := e.Start([]string{hash}); err != nil {
		t.Fatal(err)
	}
	feed(t, e, hash, s)
	waitFor(t, e, hash, "some progress", 20*time.Second, func(s Status) bool { return s.Have > 300<<10 })
	if err := e.Stop([]string{hash}); err != nil {
		t.Fatal(err)
	}
	st := status(t, e, hash)
	if st.State != StatePaused || isRunning(e, hash) || st.Progress >= 1 {
		t.Fatalf("after Stop: %+v", st)
	}
	had := st.Have
	dials := nw.dials.Load()
	time.Sleep(500 * time.Millisecond)
	if nw.dials.Load() != dials {
		t.Error("a paused torrent kept dialling")
	}
	if got := status(t, e, hash).Have; got < had {
		t.Errorf("pausing lost progress: %d -> %d", had, got)
	}
	// Resume: it carries on and finishes.
	if err := e.Start([]string{hash}); err != nil {
		t.Fatal(err)
	}
	feed(t, e, hash, s)
	waitFor(t, e, hash, "finishing", 30*time.Second, func(s Status) bool { return s.Progress >= 1 })
	sameFiles(t, cfg.Folder, c)
	// A finished torrent can be paused too.
	if err := e.Stop([]string{hash}); err != nil {
		t.Fatal(err)
	}
	if st := status(t, e, hash); st.State != StateSeedingPaused {
		t.Errorf("finished and stopped: %s", st.State)
	}
}

func TestRemoveDeletesOnlyTheTorrentsOwnFiles(t *testing.T) {
	cases := []struct {
		name        string
		deleteFiles bool
	}{{"keep the files", false}, {"delete the files", true}}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := makeContent(t, "Remove.Me.2020", contentOpts{})
			e, cfg := openEngine(t, &loopbackNet{}, engineOpts{})
			// The torrent's files are already in the download folder.
			copyTree(t, c.root, filepath.Join(cfg.Folder, c.name))
			// Things that are not the torrent's, around and inside its folder.
			other := filepath.Join(cfg.Folder, "Somebody.Elses.Download")
			mustWrite(t, filepath.Join(other, "keep.mkv"), "precious")
			mustWrite(t, filepath.Join(cfg.Folder, "loose.txt"), "precious")
			mustWrite(t, filepath.Join(cfg.Folder, c.name, "extra-not-in-torrent.txt"), "precious")
			// The same name one folder up must be safe too.
			outside := filepath.Join(filepath.Dir(cfg.Folder), "movie.mkv")
			mustWrite(t, outside, "precious")

			hash, err := e.Add(AddRequest{Torrent: c.torrent, Category: cat, Stopped: true})
			if err != nil {
				t.Fatal(err)
			}
			if err := e.Remove([]string{hash}, tc.deleteFiles); err != nil {
				t.Fatal(err)
			}
			if _, ok := tryStatus(e, hash); ok {
				t.Error("still listed after removing")
			}
			if _, err := os.Stat(e.torrentPath(hash)); err == nil {
				t.Error("the kept .torrent file wasn't removed")
			}
			for _, p := range []string{filepath.Join(other, "keep.mkv"), filepath.Join(cfg.Folder, "loose.txt"), filepath.Join(cfg.Folder, c.name, "extra-not-in-torrent.txt"), outside} {
				if _, err := os.Stat(p); err != nil {
					t.Errorf("%s was deleted: %v", p, err)
				}
			}
			_, err = os.Stat(filepath.Join(cfg.Folder, c.name, "movie.mkv"))
			if tc.deleteFiles && err == nil {
				t.Error("the torrent's file wasn't deleted")
			}
			if !tc.deleteFiles && err != nil {
				t.Error("the torrent's file was deleted")
			}
			// Removing it for good: the engine forgets it on restart too.
			closeEngine(t, e)
			e2, err := Open(cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer closeEngine(t, e2)
			if all := e2.List(); len(all) != 0 {
				t.Errorf("%d torrents came back after being removed", len(all))
			}
		})
	}
}

// Deleting a big torrent's files (and forgetting its pieces) can take seconds
// on a network share. The rest of the engine must not wait for it, and the same
// torrent can't be added back into the folder until the deleting is done.
func TestDeletingFilesDoesNotHoldUpTheEngine(t *testing.T) {
	c := makeContent(t, "Slow.Delete.2020", contentOpts{})
	e, cfg := openEngine(t, &loopbackNet{}, engineOpts{})
	copyTree(t, c.root, filepath.Join(cfg.Folder, c.name))
	hash, err := e.Add(AddRequest{Torrent: c.torrent, Category: cat, Stopped: true})
	if err != nil {
		t.Fatal(err)
	}
	started, release := make(chan struct{}), make(chan struct{})
	e.beforeDelete = func(string) {
		close(started)
		<-release
	}
	removed := make(chan error, 1)
	go func() { removed <- e.Remove([]string{hash}, true) }()
	<-started

	// While the files are being deleted, the engine answers at once.
	listed := make(chan []Status, 1)
	go func() {
		all := e.List()
		listed <- all
	}()
	select {
	case all := <-listed:
		if len(all) != 0 {
			t.Errorf("still listed while its files are deleted: %+v", all)
		}
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("the engine waited for the files to be deleted")
	}
	if _, err := e.Add(AddRequest{Torrent: c.torrent, Category: cat, Stopped: true}); err == nil || !strings.Contains(err.Error(), "still deleting") {
		t.Errorf("adding it back while deleting: %v", err)
	}
	select {
	case err := <-removed:
		t.Fatalf("Remove returned before the files were deleted: %v", err)
	default:
	}

	close(release)
	if err := <-removed; err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(cfg.Folder, c.name, "movie.mkv")); err == nil {
		t.Error("the torrent's file wasn't deleted")
	}
	e.beforeDelete = nil
	if _, err := e.Add(AddRequest{Torrent: c.torrent, Category: cat, Stopped: true}); err != nil {
		t.Errorf("adding it back once deleted: %v", err)
	}
}

// A category and tags are only labels: changing them touches nothing else,
// and every action refuses a hash the engine doesn't have.
func TestCategoriesTagsAndUnknownHashes(t *testing.T) {
	c := makeContent(t, "Category.Test.2020", contentOpts{})
	e, _ := openEngine(t, &loopbackNet{}, engineOpts{})
	hash, err := e.Add(AddRequest{Torrent: c.torrent, Category: cat, Tags: []string{"b"}, Stopped: true})
	if err != nil {
		t.Fatal(err)
	}
	again, err := e.Add(AddRequest{Torrent: c.torrent, Category: "other"})
	if !errors.Is(err, ErrAlreadyAdded) || again != hash {
		t.Errorf("adding it again: %s, %v; want its hash and ErrAlreadyAdded", again, err)
	}

	if err := e.SetCategory([]string{hash}, "tv"); err != nil {
		t.Fatal(err)
	}
	if err := e.SetTags([]string{hash}, []string{"a", "c"}, []string{"b"}); err != nil {
		t.Fatal(err)
	}
	st, _ := tryStatus(e, hash)
	if st.Category != "tv" || strings.Join(st.Tags, ",") != "a,c" {
		t.Errorf("category %q tags %v", st.Category, st.Tags)
	}
	if st.State != StatePaused && st.State != StateSeedingPaused {
		t.Errorf("changing labels changed its state: %s", st.State)
	}

	missing := strings.Repeat("0", 40)
	calls := map[string]error{
		"Remove":      e.Remove([]string{hash, missing}, true),
		"Stop":        e.Stop([]string{missing}),
		"Start":       e.Start([]string{missing}),
		"Top":         e.Top([]string{missing}),
		"SetCategory": e.SetCategory([]string{missing}, "x"),
		"SetTags":     e.SetTags([]string{missing}, []string{"x"}, nil),
		"Recheck":     e.Recheck(missing),
		"SetFolder":   e.SetFolder(missing, "/tmp"),
	}
	for name, err := range calls {
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("%s with an unknown hash: %v", name, err)
		}
	}
	if _, ok := tryStatus(e, hash); !ok {
		t.Error("a call with one unknown hash still removed the known one")
	}
}

func TestAddRejectsBadInput(t *testing.T) {
	e, _ := openEngine(t, &loopbackNet{}, engineOpts{})
	for name, req := range map[string]AddRequest{
		"nothing":        {Category: cat},
		"not a torrent":  {Torrent: []byte("hello"), Category: cat},
		"not a magnet":   {Magnet: "https://example.com", Category: cat},
		"magnet no hash": {Magnet: "magnet:?dn=x", Category: cat},
		"relative path":  {Magnet: "magnet:?xt=urn:btih:" + strings.Repeat("ab", 20), Category: cat, SavePath: "relative/dir"},
	} {
		if _, err := e.Add(req); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestInsideKeepsPathsInTheFolder(t *testing.T) {
	for name, want := range map[string]bool{
		"a/b.mkv":       true,
		"b.mkv":         true,
		"../b.mkv":      false,
		"a/../../b.mkv": false,
		"a/..":          false,
		"..":            false,
		".":             false,
	} {
		if _, ok := inside("/downloads", name); ok != want {
			t.Errorf("inside(%q) = %v, want %v", name, ok, want)
		}
	}
}

func copyTree(t *testing.T, from, to string) {
	t.Helper()
	for rel, b := range readTree(t, from) {
		mustWrite(t, filepath.Join(to, filepath.FromSlash(rel)), string(b))
	}
}

func mustWrite(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestFilesAlreadyOnDiskAreNotDownloadedAgain is what switching from another
// client by hand relies on (README → "Switching from qBittorrent"): a torrent
// added with its folder pointing at files that are already there has them
// checked where they are (not in the incomplete folder), and downloads only
// what's missing. Adding it again after removing it checks the files again.
func TestFilesAlreadyOnDiskAreNotDownloadedAgain(t *testing.T) {
	c := makeContent(t, "Already.Here.2021", contentOpts{})
	inc := t.TempDir()
	e, _ := openEngine(t, &loopbackNet{}, engineOpts{cfg: func(c *Config) { c.IncompleteFolder = inc }})

	// All its files are there: it seeds without a peer in sight.
	hash, err := e.Add(AddRequest{Torrent: c.torrent, SavePath: c.parent})
	if err != nil {
		t.Fatal(err)
	}
	st := waitFor(t, e, hash, "checking the files on disk", 20*time.Second, func(s Status) bool {
		return s.Progress >= 1 && sharing(s.State)
	})
	if st.Downloaded != 0 {
		t.Errorf("downloaded %d bytes of a torrent that was all on disk", st.Downloaded)
	}
	if st.SavePath != c.parent {
		t.Errorf("its folder is %s, want %s, where its files are", st.SavePath, c.parent)
	}
	sameFiles(t, c.parent, c)
	if err := e.Remove([]string{hash}, false); err != nil {
		t.Fatal(err)
	}

	// Added again, this time over a folder where the film is but the subtitles
	// and notes aren't: it isn't taken as complete from the first time, and
	// only the pieces the missing files touch are downloaded.
	part := t.TempDir()
	movie := filepath.Join(part, c.name, "movie.mkv")
	if err := os.MkdirAll(filepath.Dir(movie), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(movie, c.files["movie.mkv"], 0o644); err != nil {
		t.Fatal(err)
	}
	s := startSeeder(t, seederOpts{}, c)
	hash, err = e.Add(AddRequest{Torrent: c.torrent, SavePath: part})
	if err != nil {
		t.Fatal(err)
	}
	feed(t, e, hash, s)
	st = waitFor(t, e, hash, "fetching the missing files", 30*time.Second, func(s Status) bool { return s.Progress >= 1 })
	missing := int64(len(c.files["Subs/en.srt"]) + len(c.files["notes.txt"]))
	pieces := int64(2 * 32 << 10) // makeContent's pieces shared with the film, at either end
	if st.Downloaded == 0 || st.Downloaded > missing+pieces {
		t.Errorf("downloaded %d bytes; only %d were missing (plus at most %d shared with the film)", st.Downloaded, missing, pieces)
	}
	sameFiles(t, part, c)
}

// Torrents added over files already on disk are checked one at a time, not
// all reading the disk at once (switching a whole library over adds
// hundreds); the others wait as Checking.
func TestFilesOnDiskAreCheckedOneTorrentAtATime(t *testing.T) {
	e, _ := openEngine(t, &loopbackNet{}, engineOpts{})
	var mu sync.Mutex
	now, most := 0, 0
	e.whileChecking = func(string) {
		mu.Lock()
		now++
		most = max(most, now)
		mu.Unlock()
		time.Sleep(100 * time.Millisecond) // a slow disk
		mu.Lock()
		now--
		mu.Unlock()
	}
	var hashes []string
	for _, name := range []string{"One.2001", "Two.2002", "Three.2003", "Four.2004"} {
		c := makeContent(t, name, contentOpts{})
		h, err := e.Add(AddRequest{Torrent: c.torrent, SavePath: c.parent})
		if err != nil {
			t.Fatal(err)
		}
		hashes = append(hashes, h)
	}
	for _, h := range hashes {
		waitFor(t, e, h, "its check", 20*time.Second, func(s Status) bool { return s.Progress >= 1 && sharing(s.State) })
	}
	mu.Lock()
	defer mu.Unlock()
	if most != 1 {
		t.Errorf("%d torrents were checked at once", most)
	}
}
