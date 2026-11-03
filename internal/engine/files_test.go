package engine

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anacrolix/torrent/metainfo"
)

// fileIndex finds a file's place in a .torrent's file order.
func fileIndex(t *testing.T, torrentFile []byte, suffix string) (int, int) {
	t.Helper()
	mi, err := metainfo.Load(bytes.NewReader(torrentFile))
	if err != nil {
		t.Fatal(err)
	}
	info, err := mi.UnmarshalInfo()
	if err != nil {
		t.Fatal(err)
	}
	files := info.UpvertedFiles()
	for i, f := range files {
		if strings.HasSuffix(strings.Join(f.Path, "/"), suffix) {
			return i, len(files)
		}
	}
	t.Fatalf("no file ending in %s", suffix)
	return 0, 0
}

// A torrent with a file skipped finishes when the other files are done, and
// only counts their size. Wanting the file later sends it back to download.
func TestSkippedFilesAreLeftOut(t *testing.T) {
	c := makeContent(t, "Some.Files.2023", contentOpts{big: 2 << 20})
	s := startSeeder(t, seederOpts{}, c)
	e, cfg := openEngine(t, &loopbackNet{}, engineOpts{})

	movie, n := fileIndex(t, c.torrent, "movie.mkv")
	prios := make([]Priority, n)
	prios[movie] = PrioritySkip
	hash, err := e.Add(AddRequest{Torrent: c.torrent, Category: cat, Priorities: prios})
	if err != nil {
		t.Fatal(err)
	}
	st := status(t, e, hash)
	movieSize := int64(len(c.files["movie.mkv"]))
	if st.Size != c.totalLen-movieSize || st.TotalSize != c.totalLen {
		t.Fatalf("size %d (total %d); want %d without the movie", st.Size, st.TotalSize, c.totalLen-movieSize)
	}
	feed(t, e, hash, s)
	st = waitFor(t, e, hash, "the wanted files to finish", 30*time.Second, func(s Status) bool { return sharing(s.State) })
	if st.Progress != 1 || st.Completed == nil {
		t.Errorf("finished without the movie: %+v", st)
	}
	files, err := e.Files(hash)
	if err != nil {
		t.Fatal(err)
	}
	if f := files[movie]; f.Priority != PrioritySkip || f.Have >= f.Size {
		t.Errorf("the skipped movie: %+v", f)
	}
	for i, f := range files {
		if i != movie && f.Have != f.Size {
			t.Errorf("wanted file %s: %d of %d", f.Path, f.Have, f.Size)
		}
	}

	// The choice survives a restart.
	closeEngine(t, e)
	e2, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeEngine(t, e2) })
	if st := status(t, e2, hash); st.Size != c.totalLen-movieSize || st.Progress != 1 {
		t.Errorf("after a restart: size %d progress %v", st.Size, st.Progress)
	}

	// Wanting the movie after all: unfinished again, then whole.
	if err := e2.SetFilePriorities(hash, map[int]Priority{movie: PriorityHigh}); err != nil {
		t.Fatal(err)
	}
	if st := status(t, e2, hash); st.Progress >= 1 || st.Size != c.totalLen {
		t.Errorf("after wanting the movie: %+v", st)
	}
	feed(t, e2, hash, s)
	waitFor(t, e2, hash, "the movie to arrive", 30*time.Second, func(s Status) bool { return s.Progress >= 1 })
	sameFiles(t, cfg.Folder, c)
	if b, err := os.ReadFile(filepath.Join(cfg.Folder, c.name, "movie.mkv")); err != nil || !bytes.Equal(b, c.files["movie.mkv"]) {
		t.Error("the movie isn't whole")
	}
}

func TestFilePrioritiesRefuseNonsense(t *testing.T) {
	c := makeContent(t, "Bad.Prios.2023", contentOpts{})
	e, _ := openEngine(t, &loopbackNet{}, engineOpts{})
	if _, err := e.Add(AddRequest{Torrent: c.torrent, Priorities: []Priority{PrioritySkip}}); err == nil {
		t.Error("priorities for the wrong number of files accepted")
	}
	hash, err := e.Add(AddRequest{Torrent: c.torrent, Stopped: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.SetFilePriorities(hash, map[int]Priority{99: PrioritySkip}); err == nil {
		t.Error("a file number that doesn't exist was accepted")
	}
	if err := e.SetFilePriorities(hash, map[int]Priority{0: 7}); err == nil {
		t.Error("an unknown priority was accepted")
	}
	m, err := e.Add(AddRequest{Magnet: makeContent(t, "No.Details.Yet", contentOpts{}).magnet(), Stopped: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.SetFilePriorities(m, map[int]Priority{0: PrioritySkip}); !errors.Is(err, ErrNoDetails) {
		t.Errorf("a magnet without details: %v", err)
	}
}

// Force start runs a torrent even when every download slot is taken.
func TestForceStartIgnoresTheQueue(t *testing.T) {
	e, _ := openEngine(t, &loopbackNet{}, engineOpts{cfg: func(c *Config) { c.MaxActiveDownloads = 1 }})
	var hashes []string
	for _, name := range []string{"Force.A.2023", "Force.B.2023"} {
		h, err := e.Add(AddRequest{Torrent: makeContent(t, name, contentOpts{}).torrent})
		if err != nil {
			t.Fatal(err)
		}
		hashes = append(hashes, h)
	}
	eventually(t, "one to run", func() bool { return running(e) == 1 })
	if isRunning(e, hashes[1]) {
		t.Fatal("the second should wait its turn")
	}
	if err := e.ForceStart(hashes[1:], true); err != nil {
		t.Fatal(err)
	}
	eventually(t, "both to run", func() bool { return running(e) == 2 })
	if st := status(t, e, hashes[1]); !st.Force {
		t.Error("status doesn't say it is force-started")
	}
	if err := e.ForceStart(hashes[1:], false); err != nil {
		t.Fatal(err)
	}
	eventually(t, "back to one", func() bool { return running(e) == 1 && !isRunning(e, hashes[1]) })
}
