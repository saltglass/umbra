package settings

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/saltglass/umbra/internal/validation"
)

func TestTorrentGroupDefaults(t *testing.T) {
	s, db := open(t, filepath.Join(t.TempDir(), "umbra.db"), key)
	defer db.Close()
	if q := s.Queue(); q.MaxActiveDownloads != 3 || q.MaxActiveSeeds != 25 {
		t.Errorf("queue = %+v", q)
	}
	if c := s.Connection(); c.ListenPort != 6881 || !c.DHT || !c.PEX {
		t.Errorf("connection = %+v", c)
	}
	sp := s.Speed()
	if sp.DownloadLimitKBs != 0 || sp.SlowDownloadKBs != 5120 || sp.SlowModeSchedule.From != "08:00" {
		t.Errorf("speed = %+v", sp)
	}
	if d := s.Downloads(); d.Folder != "" || d.Categories == nil {
		t.Errorf("downloads = %+v", d)
	}
}

func TestSaveDownloads(t *testing.T) {
	s, db := open(t, filepath.Join(t.TempDir(), "umbra.db"), key)
	defer db.Close()
	ctx := context.Background()
	dir := t.TempDir()

	_, err := s.SaveDownloads(ctx, Downloads{
		Folder:           "relative/path",
		IncompleteFolder: filepath.Join(dir, "missing"),
		Categories:       []Category{{Name: "tv"}, {Name: "TV"}, {Name: "a/b"}, {Name: " "}},
	})
	errs, ok := validation.As(err)
	if !ok {
		t.Fatalf("want validation errors, got %v", err)
	}
	for _, f := range []string{"folder", "incompleteFolder", "categories.1.name", "categories.2.name", "categories.3.name"} {
		if errs[f] == "" {
			t.Errorf("no error for %s: %v", f, errs)
		}
	}
	if !strings.Contains(errs["incompleteFolder"], "doesn't exist") {
		t.Errorf("message should say why: %q", errs["incompleteFolder"])
	}

	got, err := s.SaveDownloads(ctx, Downloads{Folder: dir + "/", Categories: []Category{{Name: " movies ", Folder: dir}}})
	if err != nil {
		t.Fatal(err)
	}
	if got.Folder != dir || got.Categories[0].Name != "movies" {
		t.Errorf("saved %+v", got)
	}
	if f := got.CategoryFolder("movies", "/x"); f != dir {
		t.Errorf("category folder %s", f)
	}
	if f := got.CategoryFolder("other", "/x"); f != "/x" {
		t.Errorf("unknown category falls back: %s", f)
	}

	// A caller changing its copy doesn't change the stored settings.
	got.Categories[0].Name = "changed"
	if s.Downloads().Categories[0].Name != "movies" {
		t.Error("settings share memory with a caller's copy")
	}

	// The watch folder is a folder of its own: never one torrents download
	// into (some torrents hold .torrent files).
	watch, movies := t.TempDir(), t.TempDir()
	d := Downloads{Folder: dir, Categories: []Category{{Name: "movies", Folder: movies}}}
	for name, folder := range map[string]string{"relative": "watch", "the download folder": dir, "a category's": movies + "/", "missing": filepath.Join(dir, "missing")} {
		d.WatchFolder = folder
		_, err := s.SaveDownloads(ctx, d)
		if errs, ok := validation.As(err); !ok || errs["watchFolder"] == "" {
			t.Errorf("%s: %v", name, err)
		}
	}
	d.WatchFolder = watch + "/"
	if got, err := s.SaveDownloads(ctx, d); err != nil || got.WatchFolder != watch {
		t.Errorf("saved %+v, %v", got, err)
	}
}

func TestSaveSpeedAndQueue(t *testing.T) {
	s, db := open(t, filepath.Join(t.TempDir(), "umbra.db"), key)
	defer db.Close()
	ctx := context.Background()

	bad := s.Speed()
	bad.UploadLimitKBs = -1
	bad.SlowModeSchedule = SlowSchedule{Enabled: true, Days: []int{}, From: "8am", To: "24:00"}
	_, err := s.SaveSpeed(ctx, bad)
	errs, _ := validation.As(err)
	for _, f := range []string{"uploadLimitKBs", "slowModeSchedule.days", "slowModeSchedule.from", "slowModeSchedule.to"} {
		if errs[f] == "" {
			t.Errorf("no error for %s: %v", f, err)
		}
	}
	good := s.Speed()
	good.SlowModeSchedule.Days = []int{5, 1, 1}
	if got, err := s.SaveSpeed(ctx, good); err != nil || len(got.SlowModeSchedule.Days) != 2 || got.SlowModeSchedule.Days[0] != 1 {
		t.Errorf("days sorted and de-duplicated: %+v %v", got.SlowModeSchedule, err)
	}

	if _, err := s.SaveQueue(ctx, Queue{MaxActiveDownloads: 0}); err == nil {
		t.Error("0 active downloads accepted")
	}
	var heard string
	s.OnChange(func(g string) { heard = g })
	if _, err := s.SaveQueue(ctx, Queue{MaxActiveDownloads: 5, MaxActiveSeeds: 0}); err != nil || heard != GroupQueue {
		t.Errorf("save queue: %v, heard %q", err, heard)
	}
}

const wgConfig = `[Interface]
PrivateKey = yAnz5TF+lXXJte14tji3zlMNq+hd2rYUIgJBgB3fBmk=
Address = 10.2.0.2/32

[Peer]
PublicKey = xTIBA5rboUvnH4htodjb6e697QjLERt1NAB4mZqp8Dg=
Endpoint = 203.0.113.1:51820
AllowedIPs = 0.0.0.0/0
`
