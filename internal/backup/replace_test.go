package backup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/saltglass/umbra/internal/engine"
	"github.com/saltglass/umbra/internal/store"
)

// A made-up WireGuard config, for a VPN saved in the settings; nothing
// connects to it.
const testVPN = `[Interface]
PrivateKey = yAnz5TF+lXXJte14tji3zlMNq+hd2rYUIgJBgB3fBmk=
Address = 10.2.0.2/32

[Peer]
PublicKey = xTIBA5rboUvnH4htodjb6e697QjLERt1NAB4mZqp8Dg=
Endpoint = 203.0.113.1:51820
AllowedIPs = 0.0.0.0/0
`

// snapshot is every file under dir with a hash of its contents, to show
// that a refused restore changed nothing.
func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		out[rel] = fmt.Sprintf("%x", sha256.Sum256(b))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// backupOf makes a backup of u, made by Umbra version.
func backupOf(t *testing.T, u *umbra, version string) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := Write(context.Background(), &b, u.db, u.eng, t.TempDir(), version, time.Now()); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// Restoring over an Umbra brings back the backup's settings, torrents and
// saved VPNs; keeps the data from before in a dated folder inside the data
// folder; and leaves the downloaded files and other files alone.
func TestReplaceRestoresOverAnUmbra(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	downloads := filepath.Join(dir, "downloads") // inside the data folder, as by default
	if err := os.MkdirAll(downloads, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "secret.key"), []byte(key), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "helper.log"), []byte("the app's own file"), 0o600); err != nil {
		t.Fatal(err)
	}

	u := openUmbra(t, dir, downloads)
	if _, err := u.settings.AddVPN(ctx, "Home VPN", testVPN, 0); err != nil {
		t.Fatal(err)
	}
	d := u.settings.Downloads()
	d.LowSpaceWarningGB = 7
	if _, err := u.settings.SaveDownloads(ctx, d); err != nil {
		t.Fatal(err)
	}
	hash, err := u.eng.Add(engine.AddRequest{Torrent: finished(t, downloads, "distro.iso"), SavePath: downloads, Stopped: true})
	if err != nil {
		t.Fatal(err)
	}
	saved := backupOf(t, u, "v0.3.0")

	// Afterwards: another setting, the VPN removed, the torrent removed
	// (its file stays), another torrent added.
	d.LowSpaceWarningGB = 2
	if _, err := u.settings.SaveDownloads(ctx, d); err != nil {
		t.Fatal(err)
	}
	for _, p := range u.settings.VPN().Saved {
		if err := u.settings.RemoveVPN(ctx, p.ID); err != nil {
			t.Fatal(err)
		}
	}
	if err := u.eng.Remove([]string{hash}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := u.eng.Add(engine.AddRequest{Torrent: finished(t, downloads, "later.iso"), SavePath: downloads, Stopped: true}); err != nil {
		t.Fatal(err)
	}
	u.close()

	now := time.Date(2026, 11, 14, 15, 30, 0, 0, time.Local)
	res, err := Replace(dir, bytes.NewReader(saved), "v0.3.0-28-g9866b79", now, nil)
	if err != nil {
		t.Fatal(err)
	}
	wantKept := filepath.Join(dir, "before-restore-2026-11-14-153000")
	if res.KeptIn != wantKept || res.Torrents != 1 || res.Version != "v0.3.0" {
		t.Errorf("got %+v", res)
	}
	for _, name := range []string{"umbra.db", "engine/state.db"} {
		if _, err := os.Stat(filepath.Join(wantKept, name)); err != nil {
			t.Errorf("not kept: %v", err)
		}
	}
	// Nothing else moved or left over.
	for _, name := range []string{"secret.key", "helper.log", "downloads/distro.iso", "downloads/later.iso"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			t.Errorf("left behind: %s", e.Name())
		}
	}

	got := openUmbra(t, dir, downloads)
	if n := got.settings.Downloads().LowSpaceWarningGB; n != 7 {
		t.Errorf("setting: %d, want the backup's 7", n)
	}
	v := got.settings.VPN()
	if len(v.Saved) != 1 || v.Saved[0].Name != "Home VPN" || v.Saved[0].Config != testVPN {
		t.Errorf("VPNs: %+v", v.Saved)
	}
	if _, ok := status(t, got.eng, "distro.iso"); !ok {
		t.Error("the backup's torrent isn't back")
	}
	if _, ok := status(t, got.eng, "later.iso"); ok {
		t.Error("the torrent added after the backup is still listed")
	}
	got.close()

	// The data from before can be put back by hand: it's a whole Umbra.
	before := openUmbra(t, wantKept, downloads)
	if n := before.settings.Downloads().LowSpaceWarningGB; n != 2 {
		t.Errorf("kept setting: %d", n)
	}
	if _, ok := status(t, before.eng, "later.iso"); !ok {
		t.Error("the kept torrent list is missing a torrent")
	}
}

// Restoring into a folder with no Umbra yet works too, and keeps nothing.
func TestReplaceIntoAnEmptyFolder(t *testing.T) {
	u := openUmbra(t, t.TempDir(), t.TempDir())
	saved := backupOf(t, u, "dev")
	dir := t.TempDir()
	res, err := Replace(dir, bytes.NewReader(saved), "dev", time.Now(), nil)
	if err != nil || res.KeptIn != "" {
		t.Fatalf("%+v %v", res, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "umbra.db")); err != nil {
		t.Error(err)
	}
}

// newerSchema is a backup whose settings database says it was upgraded
// by a newer Umbra (a schema version this one doesn't know).
func newerSchema(t *testing.T, good []byte) []byte {
	t.Helper()
	dir := t.TempDir()
	if _, err := Restore(dir, bytes.NewReader(good), "test"); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(dir, "umbra.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.ExecContext(ctx, "INSERT INTO goose_db_version (version_id, is_applied) VALUES (99999, 1)"); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	dbBytes, err := os.ReadFile(filepath.Join(dir, "umbra.db"))
	if err != nil {
		t.Fatal(err)
	}
	return tarGz(t, map[string]string{
		"manifest.json":       `{"format":1,"version":"dev"}`,
		"umbra.db":            string(dbBytes),
		"engine/records.json": "[]",
	})
}

// Every refused restore leaves the data folder exactly as it was: a
// damaged, cut-short or wrong file, one from a newer Umbra, one the
// caller refuses (a secret key that doesn't match), and any restore while
// an Umbra is running on the folder.
func TestReplaceRefusesAndChangesNothing(t *testing.T) {
	dir := t.TempDir()
	u := openUmbra(t, dir, t.TempDir())
	good := backupOf(t, u, "v0.3.0")
	newerRelease := backupOf(t, u, "v0.4.0")

	// While it runs.
	if _, err := Replace(dir, bytes.NewReader(good), "v0.3.0", time.Now(), nil); !errors.Is(err, engine.ErrInUse) {
		t.Errorf("while running: %v", err)
	}
	u.close()
	before := snapshot(t, dir)

	refuse := errors.New("the key doesn't match")
	cases := []struct {
		name   string
		data   []byte
		accept func(string) error
		want   string
	}{
		{"not a backup", []byte("hello, this is a text file"), nil, "isn't one of Umbra's backups"},
		{"cut short", good[:len(good)/2], nil, "cut short"},
		{"cut very short", good[:40], nil, ""},
		{"a damaged database", tarGz(t, map[string]string{"manifest.json": `{"format":1}`, "umbra.db": "not a database", "engine/records.json": "[]"}), nil, "damaged"},
		{"a newer format", tarGz(t, map[string]string{"manifest.json": `{"format":2}`}), nil, "newer Umbra"},
		{"a newer schema", newerSchema(t, good), nil, "newer Umbra"},
		{"a newer release", newerRelease, nil, "newer Umbra (v0.4.0)"},
		{"the caller says no", good, func(string) error { return refuse }, refuse.Error()},
	}
	for _, c := range cases {
		_, err := Replace(dir, bytes.NewReader(c.data), "v0.3.0-28-g9866b79", time.Now(), c.accept)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", c.name, err)
		}
		if after := snapshot(t, dir); fmt.Sprint(after) != fmt.Sprint(before) {
			t.Errorf("%s: the data folder changed:\nbefore %v\nafter  %v", c.name, before, after)
		}
		if entries, _ := os.ReadDir(dir); len(entries) != countTop(before) {
			names := []string{}
			for _, e := range entries {
				names = append(names, e.Name())
			}
			t.Errorf("%s: left %v", c.name, names)
		}
	}
}

// countTop is how many files and folders sit at the top of a snapshot.
func countTop(s map[string]string) int {
	top := map[string]bool{}
	for p := range s {
		top[strings.SplitN(p, string(filepath.Separator), 2)[0]] = true
	}
	return len(top)
}

func TestNewerRelease(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"v0.4.0", "v0.3.0", true},
		{"v0.3.1", "v0.3.0-28-g9866b79-dirty", true},
		{"v0.3.0", "v0.3.0-28-g9866b79", false},
		{"v0.3.0-5-gabc", "v0.3.0", false},
		{"v1.0.0", "v0.9.9", true},
		{"v0.2.0", "v0.3.0", false},
		{"dev", "v0.3.0", false},
		{"v9.0.0", "dev", false},
		{"9866b79", "v0.3.0", false},
	} {
		if got := newerRelease(c.a, c.b); got != c.want {
			t.Errorf("newerRelease(%q, %q) = %v", c.a, c.b, got)
		}
	}
}
