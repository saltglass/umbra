package api

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/saltglass/umbra/internal/logs"
)

// fetch GETs a path under /api/v1 as the browser, with headers in pairs.
func (e *env) fetch(t *testing.T, path string, headers ...string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest("GET", e.srv.URL+"/api/v1"+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	resp, err := e.browser.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, b
}

// seed makes a torrent of a path in the download folder and seeds it, as
// Create torrent does, and returns its hash.
func (e *env) seed(t *testing.T, path string) string {
	t.Helper()
	b, _ := json.Marshal(map[string]any{"path": path, "seed": true})
	var made creation
	if c := e.do(t, "POST", "/creations", string(b), &made); c != 201 {
		t.Fatalf("create: %d %+v", c, made)
	}
	deadline := time.Now().Add(20 * time.Second)
	for made.State != "done" || !made.Seeding {
		if made.State == "failed" || time.Now().After(deadline) {
			t.Fatalf("made: %+v", made)
		}
		time.Sleep(20 * time.Millisecond)
		var list []creation
		e.do(t, "GET", "/creations", "", &list)
		for _, c := range list {
			if c.ID == made.ID {
				made = c
			}
		}
	}
	return made.Hash
}

// A finished torrent's files download whole, by range, and as a zip; never
// as a page; only signed in; and not once turned off.
func TestDownloadingFilesThroughTheAPI(t *testing.T) {
	e := newEnv(t)
	e.do(t, "POST", "/auth/setup", `{"username":"dan","password":"a-good-password"}`, nil)
	var top folderListing
	e.do(t, "GET", "/folders", "", &top)
	downloads := top.Entries[0].Path

	album := map[string][]byte{
		"01 Intro.flac":    bytes.Repeat([]byte("la"), 40_000),
		"Scans/Côté A.jpg": []byte("a picture"),
		"index.html":       []byte("<script>alert(1)</script>"),
		"empty.nfo":        nil,
	}
	for name, data := range album {
		p := filepath.Join(downloads, "Album", filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	hash := e.seed(t, filepath.Join(downloads, "Album"))

	var files struct {
		Files []struct {
			Index int    `json:"index"`
			Path  string `json:"path"`
		} `json:"files"`
	}
	e.do(t, "GET", "/torrents/"+hash+"/files", "", &files)
	index := map[string]int{}
	for _, f := range files.Files {
		index[strings.TrimPrefix(f.Path, "Album/")] = f.Index
	}

	// One file, whole: saved, never shown.
	resp, body := e.fetch(t, "/torrents/"+hash+"/files/"+strconv.Itoa(index["01 Intro.flac"])+"/data")
	if resp.StatusCode != 200 || !bytes.Equal(body, album["01 Intro.flac"]) {
		t.Fatalf("a file: %d, %d bytes", resp.StatusCode, len(body))
	}
	for k, want := range map[string]string{
		"Content-Disposition":     `attachment; filename="01 Intro.flac"`,
		"Content-Type":            "application/octet-stream",
		"X-Content-Type-Options":  "nosniff",
		"Content-Security-Policy": "sandbox",
		"Accept-Ranges":           "bytes",
	} {
		if got := resp.Header.Get(k); got != want {
			t.Errorf("%s: %q", k, got)
		}
	}
	// A page in a torrent is a file to save too.
	resp, _ = e.fetch(t, "/torrents/"+hash+"/files/"+strconv.Itoa(index["index.html"])+"/data")
	if resp.Header.Get("Content-Type") != "application/octet-stream" || !strings.HasPrefix(resp.Header.Get("Content-Disposition"), "attachment") || resp.Header.Get("Content-Security-Policy") != "sandbox" {
		t.Errorf("an .html file: %v", resp.Header)
	}
	// A unicode name.
	resp, _ = e.fetch(t, "/torrents/"+hash+"/files/"+strconv.Itoa(index["Scans/Côté A.jpg"])+"/data")
	if got := resp.Header.Get("Content-Disposition"); got != `attachment; filename*=utf-8''C%C3%B4t%C3%A9%20A.jpg` {
		t.Errorf("a unicode name: %q", got)
	}
	// Carrying on after a drop: the rest, from a byte.
	resp, body = e.fetch(t, "/torrents/"+hash+"/files/"+strconv.Itoa(index["01 Intro.flac"])+"/data", "Range", "bytes=79990-")
	if resp.StatusCode != 206 || string(body) != "lalalalala" {
		t.Errorf("a range: %d %q", resp.StatusCode, body)
	}

	// The whole torrent: a zip of the size it says, with the folder inside.
	resp, body = e.fetch(t, "/torrents/"+hash+"/data")
	body2 := body
	if resp.StatusCode != 200 || resp.Header.Get("Content-Disposition") != `attachment; filename=Album.zip` || resp.Header.Get("Accept-Ranges") != "none" {
		t.Fatalf("the zip: %d %v", resp.StatusCode, resp.Header)
	}
	if resp.Header.Get("Content-Length") != strconv.Itoa(len(body)) {
		t.Errorf("said %s bytes, sent %d", resp.Header.Get("Content-Length"), len(body))
	}
	zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatal(err)
	}
	if len(zr.File) != len(album) {
		t.Errorf("%d files in the zip", len(zr.File))
	}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		got, _ := io.ReadAll(rc)
		rc.Close()
		if want, ok := album[strings.TrimPrefix(f.Name, "Album/")]; !ok || !bytes.Equal(got, want) {
			t.Errorf("%s in the zip: %d bytes", f.Name, len(got))
		}
	}

	// A torrent of one file is that file.
	if err := os.WriteFile(filepath.Join(downloads, "talk.mp3"), []byte("one file"), 0o644); err != nil {
		t.Fatal(err)
	}
	single := e.seed(t, filepath.Join(downloads, "talk.mp3"))
	resp, body = e.fetch(t, "/torrents/"+single+"/data")
	if resp.StatusCode != 200 || string(body) != "one file" || resp.Header.Get("Content-Disposition") != `attachment; filename=talk.mp3` {
		t.Errorf("one file: %d %q %v", resp.StatusCode, body, resp.Header)
	}

	// Asking first: what would come, without it (and not logged).
	var c struct {
		Name string `json:"name"`
		Size int64  `json:"size"`
		Zip  bool   `json:"zip"`
	}
	if code := e.do(t, "GET", "/torrents/"+hash+"/data?check=true", "", &c); code != 200 || c.Name != "Album.zip" || !c.Zip || c.Size != int64(len(body2)) {
		t.Errorf("check the zip: %d %+v", code, c)
	}
	c.Zip = true
	if code := e.do(t, "GET", "/torrents/"+single+"/data?check=true", "", &c); code != 200 || c.Name != "talk.mp3" || c.Zip || c.Size != 8 {
		t.Errorf("check one file: %d %+v", code, c)
	}
	if code := e.do(t, "GET", "/torrents/"+hash+"/files/"+strconv.Itoa(index["Scans/Côté A.jpg"])+"/data?check=true", "", &c); code != 200 || c.Name != "Côté A.jpg" || c.Size != 9 {
		t.Errorf("check a file: %d %+v", code, c)
	}
	var er map[string]any
	if code := e.do(t, "GET", "/torrents/"+hash+"/files/99/data?check=true", "", &er); code != 404 || er["message"] == nil {
		t.Errorf("check no such file: %d %v", code, er)
	}

	// No such file, no such torrent.
	if resp, _ := e.fetch(t, "/torrents/"+hash+"/files/99/data"); resp.StatusCode != 404 {
		t.Errorf("file 99: %d", resp.StatusCode)
	}
	if resp, _ := e.fetch(t, "/torrents/"+strings.Repeat("ab", 20)+"/data"); resp.StatusCode != 404 {
		t.Errorf("another torrent: %d", resp.StatusCode)
	}

	// Turned off: refused, and a save that doesn't mention it leaves it off.
	var sec map[string]any
	e.do(t, "GET", "/settings/security", "", &sec)
	if sec["fileDownloads"] != true {
		t.Errorf("not on to start with: %v", sec["fileDownloads"])
	}
	put := func(extra string) {
		t.Helper()
		body := `{"localLoginEnabled":true,"bypassNetworks":[],"trustedProxies":[],"sessionDays":30` + extra + `}`
		if c := e.do(t, "PUT", "/settings/security", body, &sec); c != 200 {
			t.Fatalf("save: %d %v", c, sec)
		}
	}
	put(`,"fileDownloads":false`)
	put(``)
	if sec["fileDownloads"] != false {
		t.Errorf("a save without it turned it back on")
	}
	for _, p := range []string{"/torrents/" + hash + "/data", "/torrents/" + hash + "/files/0/data"} {
		if c := e.do(t, "GET", p, "", &er); c != 403 || er["code"] != "downloads_off" {
			t.Errorf("%s turned off: %d %v", p, c, er)
		}
	}
	put(`,"fileDownloads":true`)

	// Only signed in: the API key works; the app password and nobody don't.
	appPassword, _ := sec["appPassword"].(string)
	e.browser = &http.Client{}
	if resp, _ := e.fetch(t, "/torrents/"+single+"/data"); resp.StatusCode != 401 {
		t.Errorf("signed out: %d", resp.StatusCode)
	}
	if resp, _ := e.fetch(t, "/torrents/"+single+"/data", "Authorization", "Bearer "+appPassword); resp.StatusCode != 401 {
		t.Errorf("the app password: %d", resp.StatusCode)
	}
	if resp, body := e.fetch(t, "/torrents/"+single+"/data", "X-Api-Key", e.settings.Security().APIKey); resp.StatusCode != 200 || string(body) != "one file" {
		t.Errorf("the API key: %d", resp.StatusCode)
	}

	// The log says who took what, once per download.
	// (Six: three files, the zip, the single file twice; not the range,
	// not the refusals.)
	got := e.logs.Find(logs.Query{Text: "files downloaded through the web page", Limit: 100}).Entries
	if len(got) != 6 || got[0].Torrent != "Album" {
		t.Errorf("logged %d downloads: %+v", len(got), got)
	}
}

// Where a torrent is on disk, for the desktop apps' "Show in folder".
func TestWhereATorrentIs(t *testing.T) {
	e := newEnv(t)
	e.do(t, "POST", "/auth/setup", `{"username":"dan","password":"a-good-password"}`, nil)
	var top folderListing
	e.do(t, "GET", "/folders", "", &top)
	album := filepath.Join(top.Entries[0].Path, "Album")
	if err := os.MkdirAll(album, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"01.flac", "02.flac"} {
		if err := os.WriteFile(filepath.Join(album, name), []byte("music "+name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	hash := e.seed(t, album)
	// Downloads turned off don't matter: nothing is sent.
	var got struct{ Path, Code, Message string }
	ask := func(query string, status int) string {
		t.Helper()
		got.Path, got.Code, got.Message = "", "", ""
		if c := e.do(t, "GET", "/torrents/"+hash+"/location"+query, "", &got); c != status {
			t.Fatalf("location%s: %d %+v", query, c, got)
		}
		return got.Path
	}
	if p := ask("", 200); p != album {
		t.Errorf("the torrent: %q", p)
	}
	if p := ask("?file=1", 200); p != filepath.Join(album, "02.flac") {
		t.Errorf("a file: %q", p)
	}
	ask("?file=2", 404)
	if err := os.Remove(filepath.Join(album, "02.flac")); err != nil {
		t.Fatal(err)
	}
	ask("?file=1", 409)
	if !strings.Contains(got.Message, "missing from the disk") {
		t.Errorf("a missing file: %q", got.Message)
	}
	if c := e.do(t, "GET", "/torrents/"+strings.Repeat("a", 40)+"/location", "", nil); c != 404 {
		t.Errorf("no such torrent: %d", c)
	}
	// Only signed in.
	resp, err := http.Get(e.srv.URL + "/api/v1/torrents/" + hash + "/location")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 401 {
		t.Errorf("signed out: %d", resp.StatusCode)
	}
}
