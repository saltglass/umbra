package engine

import (
	"os"
	"path/filepath"
	"testing"
	"time"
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
