package torrents

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/saltglass/umbra/internal/engine"
)

// UMBRA_SHARE_ANYWHERE (the Mac app): the app that started Umbra may make
// a torrent from a file or folder anywhere on the computer, and seed it
// from where it is, without copying or moving it.

// inode is a file's number on its disk: the same file has the same one,
// so a file copied or moved to another disk would not.
func inode(t *testing.T, p string) uint64 {
	t.Helper()
	st, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		t.Skip("this system doesn't give file numbers")
	}
	return sys.Ino
}

// entries lists what is in a folder, by name.
func entries(t *testing.T, dir string) []string {
	t.Helper()
	des, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, d := range des {
		names = append(names, d.Name())
	}
	return names
}

// Off (Docker), nothing changes: even a request marked as coming from the
// app that started Umbra is held to the download folders.
func TestSharingAnywhereIsOffByDefault(t *testing.T) {
	s, _ := watchService(t)
	outside := filepath.Join(t.TempDir(), "Elsewhere")
	write(t, filepath.Join(outside, "a.txt"), []byte("a"))
	_, err := s.Create(CreateRequest{Path: outside, Anywhere: true})
	if msg := fieldProblem(t, err, "path"); !strings.Contains(msg, "inside the download folder") {
		t.Errorf("refused with %q", msg)
	}
	if _, err := s.PreviewFrom(outside, 0, true); err == nil {
		t.Error("previewed")
	}
}

// On, a caller that isn't the app that started Umbra is still held to the
// download folders.
func TestSharingAnywhereIsOnlyForTheApp(t *testing.T) {
	s, _ := watchService(t)
	s.ShareAnywhere()
	outside := filepath.Join(t.TempDir(), "Elsewhere")
	write(t, filepath.Join(outside, "a.txt"), []byte("a"))
	_, err := s.Create(CreateRequest{Path: outside})
	if msg := fieldProblem(t, err, "path"); !strings.Contains(msg, "inside the download folder") {
		t.Errorf("refused with %q", msg)
	}
	if _, err := s.Preview(outside, 0); err == nil {
		t.Error("previewed")
	}
}

func TestSharingAnywhereSeedsAFolderInPlace(t *testing.T) {
	s, _ := watchService(t)
	s.ShareAnywhere()
	def := s.DefaultFolder(s.settings.Downloads())
	before := entries(t, def)

	root := filepath.Join(t.TempDir(), "Holiday Photos")
	write(t, filepath.Join(root, "beach.jpg"), bytes.Repeat([]byte("sand"), 20_000))
	write(t, filepath.Join(root, "Day 2", "hills.jpg"), bytes.Repeat([]byte("hill"), 5_000))
	write(t, filepath.Join(root, ".DS_Store"), []byte("mac"))
	if err := os.Symlink(filepath.Join(root, "beach.jpg"), filepath.Join(root, "link.jpg")); err != nil {
		t.Fatal(err)
	}
	beach := filepath.Join(root, "beach.jpg")
	ino := inode(t, beach)

	p, err := s.PreviewFrom(root, 0, true)
	if err != nil || p.Name != "Holiday Photos" || p.Files != 2 || p.Size != 100_000 {
		t.Fatalf("preview %+v: %v", p, err)
	}
	c, err := s.Create(CreateRequest{Path: root, Anywhere: true, Seed: true})
	if err != nil {
		t.Fatal(err)
	}
	done := waitCreation(t, s, c.ID)
	if done.State != CreationDone || !done.Seeding || done.Error != "" {
		t.Fatalf("finished: %+v", done)
	}

	// Listed, complete, and seeding from the folder it's in.
	st, ok := listed(t, s, "Holiday Photos")
	if !ok || st.Hash != done.Hash || st.Progress < 1 || st.SavePath != filepath.Dir(root) {
		t.Fatalf("listed: %+v", st)
	}
	if !st.OwnFiles {
		t.Error("a torrent made from a folder outside the download folders isn't marked as the person's own files")
	}
	// The files stayed where they were: the same file, not a copy, and
	// nothing new in the download folder.
	if inode(t, beach) != ino {
		t.Error("beach.jpg is another file now")
	}
	if got := entries(t, def); strings.Join(got, ",") != strings.Join(before, ",") {
		t.Errorf("the download folder changed: %v, was %v", got, before)
	}
	// A recheck finds every piece good.
	e := mustEngine(t, s.Host)
	if err := e.Recheck(done.Hash); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		st, _ := listed(t, s, "Holiday Photos")
		if st.State != engine.StateChecking && st.Progress >= 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("after a recheck: %s at %.2f", st.State, st.Progress)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestSharingAnywhereSeedsAFileInPlace(t *testing.T) {
	s, _ := watchService(t)
	s.ShareAnywhere()
	p := filepath.Join(t.TempDir(), "talk.mp4")
	write(t, p, bytes.Repeat([]byte("v"), 40_000))
	ino := inode(t, p)
	c, err := s.Create(CreateRequest{Path: p, Anywhere: true, Seed: true})
	if err != nil {
		t.Fatal(err)
	}
	if done := waitCreation(t, s, c.ID); done.State != CreationDone || !done.Seeding {
		t.Fatalf("finished: %+v", done)
	}
	st, ok := listed(t, s, "talk.mp4")
	if !ok || st.Progress < 1 || st.SavePath != filepath.Dir(p) {
		t.Fatalf("listed: %+v", st)
	}
	if inode(t, p) != ino {
		t.Error("talk.mp4 is another file now")
	}
}

// Every other rule still holds with it on, and Umbra's own data folder is
// never shared.
func TestSharingAnywhereStillRefuses(t *testing.T) {
	s, _ := watchService(t)
	s.ShareAnywhere()
	data := s.dataDir
	write(t, filepath.Join(data, "umbra.db"), []byte("database"))
	write(t, filepath.Join(data, "engine", "records.db"), []byte("records"))

	outside := t.TempDir()
	write(t, filepath.Join(outside, "Real", "a.txt"), []byte("a"))
	if err := os.Symlink(filepath.Join(outside, "Real"), filepath.Join(outside, "Link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "Real", "a.txt"), filepath.Join(outside, "file-link.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(outside, "Empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(outside, "Zero", "z.txt"), nil)
	write(t, filepath.Join(outside, ".hidden", "a.txt"), []byte("a"))

	cases := map[string]string{
		"the data folder":                  data,
		"the database":                     filepath.Join(data, "umbra.db"),
		"the engine's records":             filepath.Join(data, "engine"),
		"a folder holding the data folder": filepath.Dir(data),
		"the top of the disk":              "/",
		"a way round into the data folder": filepath.Join(outside, "..", filepath.Base(data), "umbra.db"),
		"a link to a folder":               filepath.Join(outside, "Link"),
		"a link to a file":                 filepath.Join(outside, "file-link.txt"),
		"an empty folder":                  filepath.Join(outside, "Empty"),
		"only empty files":                 filepath.Join(outside, "Zero"),
		"a hidden folder":                  filepath.Join(outside, ".hidden"),
		"a relative path":                  "Real",
		"nothing there":                    filepath.Join(outside, "Gone"),
	}
	// On a disk that ignores capital letters (a Mac's, usually), another
	// spelling of the data folder is the same folder, and still refused.
	if upper := strings.ToUpper(data); upper != data {
		if a, err1 := os.Stat(upper); err1 == nil {
			if b, err2 := os.Stat(data); err2 == nil && os.SameFile(a, b) {
				cases["the data folder spelt in capitals"] = filepath.Join(upper, "umbra.db")
			}
		}
	}
	for what, path := range cases {
		_, err := s.Create(CreateRequest{Path: path, Anywhere: true})
		msg := fieldProblem(t, err, "path")
		t.Logf("%s: %s", what, msg)
		if _, err := s.PreviewFrom(path, 0, true); err == nil {
			t.Errorf("%s: previewed", what)
		}
	}
	// A plain folder beside them is still fine.
	if _, err := s.PreviewFrom(filepath.Join(outside, "Real"), 0, true); err != nil {
		t.Errorf("a plain folder elsewhere: %v", err)
	}
}

// When the download folder is inside the data folder (the default when
// none is set), what's in it can still be shared with the setting on.
func TestSharingAnywhereKeepsTheDownloadFolderInsideTheDataFolder(t *testing.T) {
	s, _ := watchService(t)
	s.ShareAnywhere()
	d := s.settings.Downloads()
	d.Folder = filepath.Join(s.dataDir, "downloads")
	write(t, filepath.Join(d.Folder, "Film", "f.mkv"), []byte("film"))
	if _, err := s.settings.SaveDownloads(t.Context(), d); err != nil {
		t.Fatal(err)
	}
	for _, anywhere := range []bool{false, true} {
		if _, err := s.PreviewFrom(filepath.Join(d.Folder, "Film"), 0, anywhere); err != nil {
			t.Errorf("anywhere %v: %v", anywhere, err)
		}
	}
}
