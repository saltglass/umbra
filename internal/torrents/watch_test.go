package torrents

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"

	"github.com/saltglass/umbra/internal/engine"
	"github.com/saltglass/umbra/internal/secrets"
	"github.com/saltglass/umbra/internal/settings"
	"github.com/saltglass/umbra/internal/store/storetest"
)

// watchService is a Service on loopback with a watch folder, a download
// folder and a category "movies".
func watchService(t *testing.T) (*Service, string) {
	t.Helper()
	ctx := context.Background()
	box, _ := secrets.New("test-secret-key-0123456789")
	st, err := settings.New(ctx, storetest.New(t), box, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	watch := t.TempDir()
	d := st.Downloads()
	d.Folder, d.WatchFolder = t.TempDir(), watch
	d.Categories = []settings.Category{{Name: "movies", Folder: t.TempDir()}}
	if _, err := st.SaveDownloads(ctx, d); err != nil {
		t.Fatal(err)
	}
	s := NewService(t.TempDir(), st, slog.New(slog.DiscardHandler))
	s.network = &testNet{}
	s.tune = func(c *engine.Config) {
		c.ListenPort, c.ListenHost = 0, "127.0.0.1"
		c.DHT, c.PEX = false, false
	}
	s.Apply(WantedFrom(st))
	t.Cleanup(s.Close)
	return s, watch
}

// torrentNamed is a small .torrent file; each name is another torrent.
func torrentNamed(t *testing.T, name string) []byte {
	t.Helper()
	info := metainfo.Info{Name: name, PieceLength: 16 << 10, Length: 100, Pieces: make([]byte, 20)}
	mi := metainfo.MetaInfo{InfoBytes: bencode.MustMarshal(info)}
	var buf bytes.Buffer
	if err := mi.Write(&buf); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func write(t *testing.T, path string, b []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// listed finds a torrent by name in the engine.
func listed(t *testing.T, s *Service, name string) (engine.Status, bool) {
	t.Helper()
	for _, st := range mustEngine(t, s.Host).List() {
		if st.Name == name {
			return st, true
		}
	}
	return engine.Status{}, false
}

func TestTheWatchFolderAddsTorrentsAndMagnets(t *testing.T) {
	s, watch := watchService(t)
	st := &watchState{}
	film := filepath.Join(watch, "movies", "Film.2020.torrent")
	show := filepath.Join(watch, "Show.S01.magnet")
	write(t, film, torrentNamed(t, "Film.2020"))
	write(t, show, []byte("  magnet:?xt=urn:btih:"+hashOf(7)+"&dn=Show.S01\n"))

	// Seen once: maybe still being written, so left.
	s.watchOnce(st)
	if _, ok := listed(t, s, "Film.2020"); ok {
		t.Fatal("added on first sight")
	}
	// The same a moment later: added, started, renamed.
	s.watchOnce(st)
	f, ok := listed(t, s, "Film.2020")
	if !ok || f.Category != "movies" || f.SavePath != s.CategoryFolder("movies") || f.State == engine.StatePaused {
		t.Errorf("the .torrent: %+v (listed %v)", f, ok)
	}
	m, ok := listed(t, s, "Show.S01")
	if !ok || m.Category != "" || m.Hash != hashOf(7) {
		t.Errorf("the .magnet: %+v (listed %v)", m, ok)
	}
	for _, p := range []string{film, show} {
		if exists(p) || !exists(p+".added") {
			t.Errorf("%s wasn't renamed .added", p)
		}
	}
	// Nothing more happens to them.
	s.watchOnce(st)
	if n := len(mustEngine(t, s.Host).List()); n != 2 {
		t.Errorf("%d torrents", n)
	}
}

func TestTheWatchFolderWaitsForAFileToBeWhole(t *testing.T) {
	s, watch := watchService(t)
	st := &watchState{}
	p := filepath.Join(watch, "Big.torrent")
	b := torrentNamed(t, "Big")
	write(t, p, b[:len(b)/2])
	s.watchOnce(st)
	write(t, p, b) // still arriving
	s.watchOnce(st)
	if _, ok := listed(t, s, "Big"); ok || exists(p+".failed") {
		t.Fatal("a file still being written was read")
	}
	s.watchOnce(st)
	if _, ok := listed(t, s, "Big"); !ok {
		t.Error("the whole file wasn't added")
	}
}

func TestTheWatchFolderMarksWhatItCannotAdd(t *testing.T) {
	s, watch := watchService(t)
	st := &watchState{}
	junk := filepath.Join(watch, "junk.torrent")
	notMagnet := filepath.Join(watch, "note.magnet")
	again := filepath.Join(watch, "movies", "Twice.torrent")
	write(t, junk, []byte("not a torrent"))
	write(t, notMagnet, []byte("http://example.com/x"))
	if _, _, err := s.Add(AddRequest{Torrent: torrentNamed(t, "Twice")}); err != nil {
		t.Fatal(err)
	}
	write(t, again, torrentNamed(t, "Twice"))
	s.watchOnce(st)
	s.watchOnce(st)
	for _, p := range []string{junk, notMagnet, again} {
		if exists(p) || !exists(p+".failed") {
			t.Errorf("%s wasn't renamed .failed", p)
		}
	}
	if tw, _ := listed(t, s, "Twice"); tw.Category != "" {
		t.Error("the torrent Umbra had was changed")
	}
}

func TestTheWatchFolderLeavesOtherFilesAlone(t *testing.T) {
	s, watch := watchService(t)
	st := &watchState{}
	others := []string{
		filepath.Join(watch, "not-a-category", "x.torrent"),
		filepath.Join(watch, ".hidden.torrent"),
		filepath.Join(watch, "readme.txt"),
		filepath.Join(watch, "done.torrent.added"),
	}
	for _, p := range others {
		write(t, p, torrentNamed(t, filepath.Base(p)))
	}
	s.watchOnce(st)
	s.watchOnce(st)
	if n := len(mustEngine(t, s.Host).List()); n != 0 {
		t.Errorf("%d torrents added", n)
	}
	for _, p := range others {
		if !exists(p) {
			t.Errorf("%s was touched", p)
		}
	}

	// Turned off: nothing is looked at.
	ctx := context.Background()
	d := s.settings.Downloads()
	d.WatchFolder = ""
	if _, err := s.settings.SaveDownloads(ctx, d); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(watch, "Later.torrent")
	write(t, p, torrentNamed(t, "Later"))
	s.watchOnce(st)
	s.watchOnce(st)
	if !exists(p) {
		t.Error("a file was added with the watch folder off")
	}
}

// The service looks at the folder by itself while it runs, and stops when
// it stops.
func TestTheServiceWatchesTheFolder(t *testing.T) {
	s, watch := watchService(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.Run(ctx)
	}()
	p := filepath.Join(watch, "Run.torrent")
	write(t, p, torrentNamed(t, "Run"))
	deadline := time.Now().Add(3 * watchEvery)
	for !exists(p+".added") && time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
	}
	if !exists(p + ".added") {
		t.Error("not added while the service ran")
	}
	cancel()
	<-done
}
