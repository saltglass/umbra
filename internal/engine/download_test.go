package engine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
)

// A finished torrent's files can be handed out, by number, each with its
// path on disk; the whole torrent is its wanted files.
func TestAFinishedTorrentsFilesCanBeDownloaded(t *testing.T) {
	c := makeContent(t, "Fetch.2022", contentOpts{})
	e, _ := openEngine(t, &loopbackNet{}, engineOpts{})
	hash, err := e.Add(AddRequest{Torrent: c.torrent, Category: cat, SavePath: c.parent})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, e, hash, "checked", 20*time.Second, func(s Status) bool { return s.Progress >= 1 })

	files, err := e.Files(hash)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		d, err := e.FileForDownload(hash, f.Index)
		if err != nil {
			t.Fatalf("%s: %v", f.Path, err)
		}
		rel := strings.TrimPrefix(f.Path, "Fetch.2022/")
		got, _ := os.ReadFile(d.Path)
		if d.Name != f.Path || d.Size != f.Size || string(got) != string(c.files[rel]) || d.ModTime.IsZero() {
			t.Errorf("%s: %+v", f.Path, d)
		}
	}
	if _, err := e.FileForDownload(hash, 3); !errors.Is(err, ErrNoSuchFile) {
		t.Errorf("file 3: %v", err)
	}
	if _, err := e.FileForDownload("ab"+hash[2:], 0); !errors.Is(err, ErrNotFound) {
		t.Errorf("another torrent: %v", err)
	}

	all, err := e.TorrentForDownload(hash)
	if err != nil || all.Name != "Fetch.2022" || all.Single || len(all.Files) != 3 {
		t.Fatalf("whole: %+v %v", all, err)
	}
	// A skipped file is left out of the whole.
	skip := -1
	for _, f := range files {
		if strings.HasSuffix(f.Path, "notes.txt") {
			skip = f.Index
		}
	}
	if err := e.SetFilePriorities(hash, map[int]Priority{skip: PrioritySkip}); err != nil {
		t.Fatal(err)
	}
	all, err = e.TorrentForDownload(hash)
	if err != nil || len(all.Files) != 2 {
		t.Fatalf("with one skipped: %+v %v", all, err)
	}
	for _, f := range all.Files {
		if f.Index == skip {
			t.Error("the skipped file is in it")
		}
	}

	// Gone from the disk: said so, not handed out.
	if err := os.Remove(filepath.Join(c.root, "movie.mkv")); err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if strings.HasSuffix(f.Path, "movie.mkv") {
			if _, err := e.FileForDownload(hash, f.Index); err == nil || !strings.Contains(err.Error(), "missing") {
				t.Errorf("a deleted file: %v", err)
			}
		}
	}
}

// A torrent still downloading hands out nothing that isn't complete.
func TestAnUnfinishedTorrentHandsOutNothing(t *testing.T) {
	c := makeContent(t, "NotYet.2023", contentOpts{})
	e, _ := openEngine(t, &loopbackNet{}, engineOpts{})
	empty := t.TempDir() // no files, no peers: it never gets anything
	hash, err := e.Add(AddRequest{Torrent: c.torrent, Category: cat, SavePath: empty})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.FileForDownload(hash, 0); !errors.Is(err, ErrNotComplete) && !strings.Contains(fmt.Sprint(err), "checked") {
		t.Errorf("one file: %v", err)
	}
	waitFor(t, e, hash, "checked", 20*time.Second, func(s Status) bool { return s.State != StateChecking })
	if _, err := e.FileForDownload(hash, 0); !errors.Is(err, ErrNotComplete) {
		t.Errorf("one file: %v", err)
	}
	if _, err := e.TorrentForDownload(hash); !errors.Is(err, ErrNotComplete) {
		t.Errorf("the whole: %v", err)
	}
}

// A torrent of one file is handed out as that file.
func TestATorrentOfOneFileIsItself(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "single.iso")
	if err := os.WriteFile(p, someData("single", 100_000), 0o644); err != nil {
		t.Fatal(err)
	}
	info := metainfo.Info{PieceLength: 32 << 10}
	if err := info.BuildFromFilePath(p); err != nil {
		t.Fatal(err)
	}
	b := bencode.MustMarshal(&metainfo.MetaInfo{InfoBytes: bencode.MustMarshal(info)})
	e, _ := openEngine(t, &loopbackNet{}, engineOpts{})
	hash, err := e.Add(AddRequest{Torrent: b, Category: cat, SavePath: dir})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, e, hash, "checked", 20*time.Second, func(s Status) bool { return s.Progress >= 1 })
	d, err := e.TorrentForDownload(hash)
	if err != nil || !d.Single || d.Name != "single.iso" || len(d.Files) != 1 || d.Files[0].Path != mustReal(t, p) {
		t.Errorf("%+v %v", d, err)
	}
}

// Nothing outside a torrent's folder is ever handed out: not by a name
// with "..", not through a link to a file or a folder elsewhere, and not
// a folder or anything but a plain file of the right size.
func TestOnlyPlainFilesInsideTheFolderAreHandedOut(t *testing.T) {
	folder := t.TempDir()
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.txt")
	write := func(p string, n int) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, make([]byte, n), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(secret, 10)
	write(filepath.Join(folder, "T", "ok.bin"), 10)
	write(filepath.Join(outside, "Elsewhere", "a.bin"), 10)
	link := func(to, at string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(at), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(to, at); err != nil {
			t.Fatal(err)
		}
	}
	link(secret, filepath.Join(folder, "T", "link.bin"))
	link(filepath.Join(outside, "Elsewhere"), filepath.Join(folder, "T", "Sub"))
	link(filepath.Join(folder, "T", "ok.bin"), filepath.Join(folder, "T", "inner.bin"))
	if err := os.MkdirAll(filepath.Join(folder, "T", "dir.bin"), 0o755); err != nil {
		t.Fatal(err)
	}

	if d, err := downloadFile(folder, 0, fileInfo{Name: "T/ok.bin", Size: 10}); err != nil || d.Path != mustReal(t, filepath.Join(folder, "T", "ok.bin")) {
		t.Errorf("a plain file: %+v %v", d, err)
	}
	// A link that stays inside is fine: it's still the torrent's own data.
	if _, err := downloadFile(folder, 0, fileInfo{Name: "T/inner.bin", Size: 10}); err != nil {
		t.Errorf("a link inside: %v", err)
	}
	for name, size := range map[string]int64{
		"../" + filepath.Base(outside) + "/secret.txt":      10,
		"T/../../" + filepath.Base(outside) + "/secret.txt": 10,
		"T/link.bin":  10, // a link to a file outside
		"T/Sub/a.bin": 10, // inside a linked folder outside
		"T/dir.bin":   0,  // a folder
		"T":           0,
	} {
		if d, err := downloadFile(folder, 0, fileInfo{Name: name, Size: size}); err == nil {
			t.Errorf("%s handed out: %+v", name, d)
		}
	}
	if _, err := downloadFile(folder, 0, fileInfo{Name: "T/ok.bin", Size: 11}); err == nil || !strings.Contains(err.Error(), "size") {
		t.Errorf("the wrong size: %v", err)
	}
	if _, err := downloadFile(folder, 0, fileInfo{Name: "T/none.bin", Size: 1}); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Errorf("not there: %v", err)
	}
}

func mustReal(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// Nothing is handed out while the engine is moving or checking a
// torrent's files, or once they're missing, and it says why.
func TestNothingIsHandedOutWhileItsFilesAreBusy(t *testing.T) {
	c := makeContent(t, "Busy.2024", contentOpts{})
	e, _ := openEngine(t, &loopbackNet{}, engineOpts{})
	hash, err := e.Add(AddRequest{Torrent: c.torrent, Category: cat, SavePath: c.parent})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, e, hash, "checked", 20*time.Second, func(s Status) bool { return s.Progress >= 1 })
	for what, set := range map[string]func(en *entry, on bool){
		"moving":  func(en *entry, on bool) { en.busy = map[bool]string{true: "moving"}[on] },
		"checked": func(en *entry, on bool) { en.verifying = on },
		"missing": func(en *entry, on bool) { en.missing = on },
	} {
		e.mu.Lock()
		set(e.ents[hash], true)
		e.mu.Unlock()
		_, err1 := e.FileForDownload(hash, 0)
		_, err2 := e.TorrentForDownload(hash)
		e.mu.Lock()
		set(e.ents[hash], false)
		e.mu.Unlock()
		for _, err := range []error{err1, err2} {
			if err == nil || !strings.Contains(err.Error(), what) {
				t.Errorf("while %s: %v", what, err)
			}
		}
	}
	if _, err := e.TorrentForDownload(hash); err != nil {
		t.Errorf("afterwards: %v", err)
	}
}
