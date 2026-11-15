package api

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/saltglass/umbra/internal/auth"
	"github.com/saltglass/umbra/internal/torrents"
)

// UMBRA_SHARE_ANYWHERE through the API: with it on, the app that started
// Umbra (its launch token) may make a torrent from a folder anywhere; a
// signed-in account on the same server is still held to the download
// folders.
func TestShareAnywhereIsForTheLaunchAppOnly(t *testing.T) {
	e := newEnvWith(t, func(s *torrents.Service) { s.ShareAnywhere() })
	e.auth.SetLaunchToken(launchToken)
	launch := []string{auth.LaunchTokenHeader, launchToken}
	if c := e.do(t, "POST", "/auth/setup", `{"username":"dan","password":"a-good-password"}`, nil); c != 204 {
		t.Fatalf("setup: %d", c)
	}

	root := filepath.Join(t.TempDir(), "Elsewhere")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a.bin"), bytes.Repeat([]byte("a"), 50_000), 0o644); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"path": root, "seed": true})

	// The signed-in account (the browser's session cookie) is refused.
	var er struct {
		Fields map[string]string `json:"fields"`
	}
	if c := e.do(t, "POST", "/creations/preview", string(body), &er); c != 422 || er.Fields["path"] == "" {
		t.Errorf("account preview: %d %+v", c, er)
	}
	if c := e.do(t, "POST", "/creations", string(body), nil); c != 422 {
		t.Errorf("account create: %d", c)
	}
	// A wrong launch token lets nothing in at all.
	if c := e.do(t, "POST", "/creations", string(body), nil, auth.LaunchTokenHeader, "wrong"); c != 401 {
		t.Errorf("wrong token: %d", c)
	}

	// The launch app may.
	var p struct {
		Files int   `json:"files"`
		Size  int64 `json:"size"`
	}
	if c := e.do(t, "POST", "/creations/preview", string(body), &p, launch...); c != 200 || p.Files != 1 || p.Size != 50_000 {
		t.Fatalf("launch preview: %d %+v", c, p)
	}
	var made creation
	if c := e.do(t, "POST", "/creations", string(body), &made, launch...); c != 201 {
		t.Fatalf("launch create: %d", c)
	}
	deadline := time.Now().Add(20 * time.Second)
	for made.State != "done" && made.State != "failed" {
		if time.Now().After(deadline) {
			t.Fatalf("never finished: %+v", made)
		}
		time.Sleep(20 * time.Millisecond)
		var list []creation
		e.do(t, "GET", "/creations", "", &list, launch...)
		for _, c := range list {
			if c.ID == made.ID {
				made = c
			}
		}
	}
	if made.State != "done" || !made.Seeding {
		t.Fatalf("made: %+v", made)
	}

	// Listed, seeding from the folder it was in.
	type row struct {
		Hash     string  `json:"hash"`
		SavePath string  `json:"savePath"`
		Progress float64 `json:"progress"`
		// Made here from the person's own files: deleting them deletes
		// their originals.
		MadeFromOwnFiles *bool `json:"madeFromOwnFiles"`
	}
	var got struct {
		Torrents []row `json:"torrents"`
	}
	if c := e.do(t, "GET", "/torrents", "", &got, launch...); c != 200 || len(got.Torrents) != 1 ||
		got.Torrents[0].Hash != made.Hash || got.Torrents[0].SavePath != filepath.Dir(root) || got.Torrents[0].Progress < 1 {
		t.Errorf("torrents: %d %+v", c, got)
	}
	if len(got.Torrents) == 1 && (got.Torrents[0].MadeFromOwnFiles == nil || !*got.Torrents[0].MadeFromOwnFiles) {
		t.Error("the list doesn't say it was made from the person's own files")
	}
	var one row
	if c := e.do(t, "GET", "/torrents/"+made.Hash, "", &one, launch...); c != 200 || one.MadeFromOwnFiles == nil || !*one.MadeFromOwnFiles {
		t.Errorf("one torrent: %d %+v", c, one)
	}
}
