package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"

	"github.com/saltglass/umbra/internal/engine"
	"github.com/saltglass/umbra/internal/secrets"
	"github.com/saltglass/umbra/internal/settings"
	"github.com/saltglass/umbra/internal/store"
)

const key = "test-secret-key-0123456789"

// umbra is the parts of an Umbra a backup holds: its database and settings,
// and its engine, all in one data folder.
type umbra struct {
	dir      string
	db       *store.Store
	settings *settings.Service
	eng      *engine.Engine
}

func openUmbra(t *testing.T, dir, downloads string) *umbra {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(dir, "umbra.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Migrate(ctx, ""); err != nil {
		t.Fatal(err)
	}
	box, _ := secrets.New(key)
	st, err := settings.New(ctx, db, box, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	eng, err := engine.Open(engine.Config{
		DataDir: dir, Folder: downloads, ListenHost: "127.0.0.1", Network: engine.LoopbackNetwork{},
		MaxActiveDownloads: 3, MaxActiveSeeds: 5, Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	u := &umbra{dir: dir, db: db, settings: st, eng: eng}
	t.Cleanup(u.close)
	return u
}

func (u *umbra) close() {
	if u.eng != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		_ = u.eng.Close(ctx)
		cancel()
		u.eng = nil
	}
	if u.db != nil {
		_ = u.db.Close()
		u.db = nil
	}
}

// finished makes a torrent's files in folder and returns the .torrent.
func finished(t *testing.T, folder, name string) []byte {
	t.Helper()
	p := filepath.Join(folder, name)
	data := bytes.Repeat([]byte(name), 40_000)
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	info := metainfo.Info{PieceLength: 32 << 10}
	if err := info.BuildFromFilePath(p); err != nil {
		t.Fatal(err)
	}
	mi := metainfo.MetaInfo{InfoBytes: bencode.MustMarshal(info)}
	var b bytes.Buffer
	if err := mi.Write(&b); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func status(t *testing.T, e *engine.Engine, name string) (engine.Status, bool) {
	t.Helper()
	for _, s := range e.List() {
		if s.Name == name {
			return s, true
		}
	}
	return engine.Status{}, false
}

// A backup taken while Umbra runs puts back the same torrents (finished, not
// checked again), categories, settings and app password into an empty data
// folder.
func TestABackupRestoresIntoAnEmptyDataFolder(t *testing.T) {
	ctx := context.Background()
	downloads := t.TempDir()
	old := openUmbra(t, t.TempDir(), downloads)
	d := old.settings.Downloads()
	d.Categories = []settings.Category{{Name: "linux", Folder: downloads}}
	if _, err := old.settings.SaveDownloads(ctx, d); err != nil {
		t.Fatal(err)
	}
	appPassword := old.settings.Security().AppPassword
	hash, err := old.eng.Add(engine.AddRequest{Torrent: finished(t, downloads, "distro.iso"), Category: "linux", Tags: []string{"keep"}, SavePath: downloads})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(20 * time.Second)
	for s, _ := status(t, old.eng, "distro.iso"); s.Progress < 1; s, _ = status(t, old.eng, "distro.iso") {
		if time.Now().After(deadline) {
			t.Fatalf("never checked: %+v", s)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if _, err := old.eng.Add(engine.AddRequest{Magnet: "magnet:?xt=urn:btih:" + strings.Repeat("ab", 20) + "&dn=Waiting", SavePath: downloads, Stopped: true}); err != nil {
		t.Fatal(err)
	}

	var b bytes.Buffer
	if err := Write(ctx, &b, old.db, old.eng, filepath.Join(old.dir, "backups"), "v-test", time.Now()); err != nil {
		t.Fatal(err)
	}
	if left, _ := filepath.Glob(filepath.Join(old.dir, "backups", "*")); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
	old.close()

	dir := t.TempDir()
	res, err := Restore(dir, &b, "test")
	if err != nil {
		t.Fatal(err)
	}
	if res.Torrents != 2 || res.Version != "v-test" {
		t.Errorf("restored %+v", res)
	}
	got := openUmbra(t, dir, downloads)
	s, ok := status(t, got.eng, "distro.iso")
	if !ok || s.Hash != hash || s.Progress < 1 || s.State == engine.StateChecking || s.Category != "linux" || len(s.Tags) != 1 || s.SavePath != downloads {
		t.Errorf("the finished torrent: %+v (listed %v)", s, ok)
	}
	if w, ok := status(t, got.eng, "Waiting"); !ok || w.State != engine.StatePaused {
		t.Errorf("the magnet: %+v (listed %v)", w, ok)
	}
	if got.settings.Security().AppPassword != appPassword || len(got.settings.Downloads().Categories) != 1 {
		t.Errorf("settings: %+v", got.settings.Downloads())
	}
	box, _ := secrets.New(key)
	if ok, err := settings.KeyMatches(ctx, got.db, box); !ok || err != nil {
		t.Errorf("the key: %v %v", ok, err)
	}
	other, _ := secrets.New("another-key-0123456789")
	if ok, _ := settings.KeyMatches(ctx, got.db, other); ok {
		t.Error("another key matched")
	}
}

// Restoring refuses a data folder with an Umbra in it, and something that
// isn't a backup, leaving nothing behind.
func TestRestoreRefusesAndLeavesNothing(t *testing.T) {
	used := openUmbra(t, t.TempDir(), t.TempDir())
	var b bytes.Buffer
	if err := Write(context.Background(), &b, used.db, used.eng, t.TempDir(), "v", time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := Restore(used.dir, bytes.NewReader(b.Bytes()), "test"); err == nil || !strings.Contains(err.Error(), "empty data folder") {
		t.Errorf("a folder in use: %v", err)
	}

	for name, data := range map[string][]byte{
		"not gzip":        []byte("hello"),
		"no database":     tarGz(t, map[string]string{"manifest.json": `{"format":1}`, "engine/records.json": "[]"}),
		"a newer format":  tarGz(t, map[string]string{"manifest.json": `{"format":2}`}),
		"cut short":       b.Bytes()[:len(b.Bytes())/2],
		"no records":      tarGz(t, map[string]string{"manifest.json": `{"format":1}`, "umbra.db": "x"}),
		"damaged records": tarGz(t, map[string]string{"manifest.json": `{"format":1}`, "umbra.db": "x", "engine/records.json": "{"}),
	} {
		dir := t.TempDir()
		if _, err := Restore(dir, bytes.NewReader(data), "test"); err == nil {
			t.Errorf("%s: restored", name)
		}
		if left, _ := os.ReadDir(dir); len(left) != 0 {
			t.Errorf("%s: left %v", name, left)
		}
	}
}

func tarGz(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	tw := tar.NewWriter(gz)
	for name, data := range files {
		_ = tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(data)), Typeflag: tar.TypeReg})
		_, _ = io.WriteString(tw, data)
	}
	_ = tw.Close()
	_ = gz.Close()
	return b.Bytes()
}
