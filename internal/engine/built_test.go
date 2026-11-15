package engine

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"go.etcd.io/bbolt"
)

// stampsOf are a torrent's files as they are now, as torrents/create.go
// notes them before reading.
func stampsOf(t *testing.T, c *content) []FileStamp {
	t.Helper()
	info, err := c.mi.UnmarshalInfo()
	if err != nil {
		t.Fatal(err)
	}
	var out []FileStamp
	for _, f := range fileList(&info) {
		st, err := os.Stat(filepath.Join(c.parent, filepath.FromSlash(f.Name)))
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, FileStamp{Name: f.Name, Size: st.Size(), ModTime: st.ModTime()})
	}
	return out
}

// A torrent Umbra has just made seeds at once when its files are as they
// were when read: no second read. With an incomplete folder set it still
// stays where its files are (only downloads wait there).
func TestATorrentJustMadeSeedsWithoutBeingChecked(t *testing.T) {
	c := makeContent(t, "Made.2020", contentOpts{})
	inc := t.TempDir()
	e, _ := openEngine(t, &loopbackNet{}, engineOpts{cfg: func(cfg *Config) { cfg.IncompleteFolder = inc }})
	// Damage a file without changing its size or modified time: a check
	// would find it, so a whole torrent proves nothing read it again.
	file := filepath.Join(c.root, "movie.mkv")
	stamps := stampsOf(t, c)
	damage(t, file, stamps)
	hash, err := e.Add(AddRequest{Torrent: c.torrent, Category: cat, SavePath: c.parent, Built: stamps})
	if err != nil {
		t.Fatal(err)
	}
	st := status(t, e, hash)
	if st.State == StateChecking || st.Progress < 1 || st.SavePath != c.parent {
		t.Fatalf("just added: %s at %.2f in %s", st.State, st.Progress, st.SavePath)
	}
	time.Sleep(300 * time.Millisecond) // a few beats: nothing moves it
	if st := status(t, e, hash); !sharing(st.State) || st.SavePath != c.parent {
		t.Errorf("then: %s in %s", st.State, st.SavePath)
	}
}

// A file changed since it was read (another modified time) means the
// torrent is checked the usual way, which finds the change.
func TestATorrentMadeFromFilesThatChangedIsChecked(t *testing.T) {
	c := makeContent(t, "Changed.2020", contentOpts{})
	e, _ := openEngine(t, &loopbackNet{}, engineOpts{})
	file := filepath.Join(c.root, "movie.mkv")
	stamps := stampsOf(t, c)
	damage(t, file, stamps)
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(file, later, later); err != nil {
		t.Fatal(err)
	}
	hash, err := e.Add(AddRequest{Torrent: c.torrent, Category: cat, SavePath: c.parent, Stopped: true, Built: stamps})
	if err != nil {
		t.Fatal(err)
	}
	st := waitFor(t, e, hash, "being checked", 20*time.Second, func(s Status) bool { return s.State != StateChecking })
	if st.Progress >= 1 {
		t.Errorf("the damaged file wasn't found: %s at %.2f", st.State, st.Progress)
	}
}

// damage changes a byte of a file, keeping its size and modified time.
func damage(t *testing.T, file string, stamps []FileStamp) {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	b[len(b)/2] ^= 0xff
	if err := os.WriteFile(file, b, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, s := range stamps {
		if filepath.Base(s.Name) == filepath.Base(file) {
			if err := os.Chtimes(file, s.ModTime, s.ModTime); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// A torrent Umbra made from the person's own files is marked so
// (OwnFiles): deleting its files would delete their originals. The mark
// stays through a move, a restart, and a backup restored into a new data
// folder. A torrent added the ordinary way never has it.
func TestATorrentMadeFromOwnFilesKeepsSayingSo(t *testing.T) {
	made := makeContent(t, "Own.Files.2020", contentOpts{})
	other := makeContent(t, "A.Download.2020", contentOpts{})
	dataDir := t.TempDir()
	e, _ := openEngine(t, &loopbackNet{}, engineOpts{dir: dataDir})
	hMade, err := e.Add(AddRequest{Torrent: made.torrent, Category: cat, SavePath: made.parent, Built: stampsOf(t, made)})
	if err != nil {
		t.Fatal(err)
	}
	hOther, err := e.Add(AddRequest{Torrent: other.torrent, Category: cat, SavePath: other.parent})
	if err != nil {
		t.Fatal(err)
	}
	if !status(t, e, hMade).OwnFiles {
		t.Fatal("a torrent just made from the person's files isn't marked as their own")
	}
	waitFor(t, e, hOther, "being checked", 20*time.Second, func(s Status) bool { return s.Progress >= 1 })
	if status(t, e, hOther).OwnFiles {
		t.Fatal("a torrent added the ordinary way is marked as the person's own files")
	}

	// "Move Data To…": still the person's files, wherever they are.
	to := filepath.Join(t.TempDir(), "moved")
	if err := e.SetFolder(hMade, to); err != nil {
		t.Fatal(err)
	}
	st := waitFor(t, e, hMade, "the move", 20*time.Second, func(s Status) bool { return s.SavePath == to && s.State != StateMoving })
	if !st.OwnFiles {
		t.Error("the mark was lost in the move")
	}

	// A backup, taken before the restart.
	files := map[string][]byte{}
	if err := e.Backup(func(name string, data []byte) error { files[name] = data; return nil }); err != nil {
		t.Fatal(err)
	}

	closeEngine(t, e)
	e2, err := Open(testConfig(t, &loopbackNet{}, engineOpts{dir: dataDir}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeEngine(t, e2) })
	if !status(t, e2, hMade).OwnFiles {
		t.Error("the mark was lost in a restart")
	}
	if status(t, e2, hOther).OwnFiles {
		t.Error("after a restart, the ordinary torrent is marked as the person's own files")
	}

	restored := t.TempDir()
	r, err := NewRestore(restored)
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range files {
		r.Add(name, data)
	}
	if _, err := r.Finish(); err != nil {
		t.Fatal(err)
	}
	e3, err := Open(testConfig(t, &loopbackNet{}, engineOpts{dir: restored}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeEngine(t, e3) })
	if !status(t, e3, hMade).OwnFiles {
		t.Error("the mark was lost in a backup and restore")
	}
	if status(t, e3, hOther).OwnFiles {
		t.Error("after a restore, the ordinary torrent is marked as the person's own files")
	}
}

// A record saved before the mark existed (no "ownFiles" in it) loads as
// not made from the person's files.
func TestAnOldRecordIsNotMarkedAsOwnFiles(t *testing.T) {
	dataDir := t.TempDir()
	dir := filepath.Join(dataDir, "engine")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	st, err := openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	const hash = "0123456789abcdef0123456789abcdef01234567"
	old := `{"hash":"` + hash + `","category":"","name":"Old.One","savePath":"` + filepath.ToSlash(t.TempDir()) +
		`","magnet":"magnet:?xt=urn:btih:` + hash + `","added":"2026-11-01T10:00:00Z","position":1,"stopped":true}`
	if err := st.db.Update(func(tx *bbolt.Tx) error { return tx.Bucket(torrentsBucket).Put([]byte(hash), []byte(old)) }); err != nil {
		t.Fatal(err)
	}
	if err := st.close(); err != nil {
		t.Fatal(err)
	}
	e, _ := openEngine(t, &loopbackNet{}, engineOpts{dir: dataDir})
	if s := status(t, e, hash); s.Name != "Old.One" || s.OwnFiles {
		t.Errorf("the old record loaded as %q, own files %v", s.Name, s.OwnFiles)
	}
}
