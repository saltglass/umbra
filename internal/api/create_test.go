package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/anacrolix/torrent/metainfo"
)

// chunk PUTs one chunk of an upload's file and decodes the answer.
func (e *env) chunk(t *testing.T, id string, index int, offset int64, data []byte) (int, int64) {
	t.Helper()
	req, err := http.NewRequest("PUT", e.srv.URL+"/api/v1/uploads/"+id+"/files/"+strconv.Itoa(index)+"?offset="+strconv.FormatInt(offset, 10), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := e.browser.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var got struct {
		Received int64 `json:"received"`
	}
	b, _ := io.ReadAll(resp.Body)
	_ = json.Unmarshal(b, &got)
	return resp.StatusCode, got.Received
}

type folderListing struct {
	Path    string `json:"path"`
	Parent  string `json:"parent"`
	Entries []struct {
		Name   string `json:"name"`
		Path   string `json:"path"`
		Folder bool   `json:"folder"`
		Size   *int64 `json:"size"`
	} `json:"entries"`
}

type creation struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	State   string `json:"state"`
	Seeding bool   `json:"seeding"`
	Hash    string `json:"hash"`
	Error   string `json:"error"`
	Read    int64  `json:"read"`
	Size    int64  `json:"size"`
}

// An upload sent in chunks becomes a torrent that seeds, through the API.
func TestUploadAndMakeATorrentThroughTheAPI(t *testing.T) {
	e := newEnv(t)
	e.do(t, "POST", "/auth/setup", `{"username":"dan","password":"a-good-password"}`, nil)

	var top folderListing
	if c := e.do(t, "GET", "/folders", "", &top); c != 200 || len(top.Entries) != 1 || top.Entries[0].Name != "Downloads" || top.Path != "" {
		t.Fatalf("top: %d %+v", c, top)
	}
	downloads := top.Entries[0].Path

	a, b := bytes.Repeat([]byte("first "), 3000), []byte("second")
	var up struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		Folder   string `json:"folder"`
		Complete bool   `json:"complete"`
	}
	body := `{"files":[{"path":"Album/a.flac","size":` + strconv.Itoa(len(a)) + `},{"path":"Album/b.txt","size":6}]}`
	if c := e.do(t, "POST", "/uploads", body, &up); c != 201 || up.Name != "Album" || up.Folder != downloads || up.Complete {
		t.Fatalf("start: %d %+v", c, up)
	}
	if c, got := e.chunk(t, up.ID, 0, 0, a[:10_000]); c != 200 || got != 10_000 {
		t.Fatalf("first chunk: %d %d", c, got)
	}
	// The same chunk again (its answer lost): refused, saying where to go on.
	if c, got := e.chunk(t, up.ID, 0, 0, a[:10_000]); c != 409 || got != 10_000 {
		t.Fatalf("again: %d %d", c, got)
	}
	if c, _ := e.chunk(t, up.ID, 0, 10_000, a[10_000:]); c != 200 {
		t.Fatalf("the rest: %d", c)
	}
	// Not made until it's all there.
	var errBody map[string]any
	if c := e.do(t, "POST", "/creations", `{"upload":"`+up.ID+`"}`, &errBody); c != 409 {
		t.Fatalf("made from half an upload: %d %v", c, errBody)
	}
	if c, _ := e.chunk(t, up.ID, 1, 0, b); c != 200 {
		t.Fatalf("second file: %d", c)
	}
	var ups []map[string]any
	if c := e.do(t, "GET", "/uploads", "", &ups); c != 200 || len(ups) != 1 || ups[0]["complete"] != true {
		t.Fatalf("uploads: %d %v", c, ups)
	}

	var made creation
	if c := e.do(t, "POST", "/creations", `{"upload":"`+up.ID+`","seed":true,"private":true,"trackers":[["udp://tracker.example:1/announce"]]}`, &made); c != 201 || made.Name != "Album" {
		t.Fatalf("create: %d %+v", c, made)
	}
	deadline := time.Now().Add(20 * time.Second)
	for made.State != "done" {
		if made.State == "failed" || time.Now().After(deadline) {
			t.Fatalf("made: %+v", made)
		}
		time.Sleep(20 * time.Millisecond)
		var list []creation
		e.do(t, "GET", "/creations", "", &list)
		if len(list) != 1 {
			t.Fatalf("listed %d", len(list))
		}
		made = list[0]
	}
	if !made.Seeding || made.Read != made.Size || made.Error != "" {
		t.Errorf("done: %+v", made)
	}

	// The .torrent, named after it.
	resp, err := e.browser.Get(e.srv.URL + "/api/v1/creations/" + made.ID + "/torrent")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Content-Disposition") != `attachment; filename=Album.torrent` {
		t.Fatalf("download: %d %q", resp.StatusCode, resp.Header.Get("Content-Disposition"))
	}
	mi, err := metainfo.Load(bytes.NewReader(data))
	if err != nil || mi.HashInfoBytes().HexString() != made.Hash || mi.Announce != "udp://tracker.example:1/announce" {
		t.Fatalf("the .torrent: %v", err)
	}
	// In place, and in the list.
	if got, _ := os.ReadFile(filepath.Join(downloads, "Album", "a.flac")); !bytes.Equal(got, a) {
		t.Error("the upload isn't in place")
	}
	l := e.list(t)
	if len(l.Torrents) != 1 || l.Torrents[0]["hash"] != made.Hash {
		t.Errorf("list: %v", l.Torrents)
	}
	// The folder browser shows it, without the staging folder.
	var in folderListing
	if c := e.do(t, "GET", "/folders?path="+url.QueryEscape(downloads), "", &in); c != 200 || len(in.Entries) != 1 || in.Entries[0].Name != "Album" || !in.Entries[0].Folder || in.Parent != "" {
		t.Errorf("downloads: %d %+v", c, in)
	}
	var album folderListing
	if c := e.do(t, "GET", "/folders?path="+url.QueryEscape(filepath.Join(downloads, "Album")), "", &album); c != 200 || len(album.Entries) != 2 || album.Parent != downloads || album.Entries[0].Size == nil {
		t.Errorf("album: %d %+v", c, album)
	}

	if c := e.do(t, "DELETE", "/creations/"+made.ID, "", nil); c != 204 {
		t.Errorf("dismiss: %d", c)
	}
	if c := e.do(t, "DELETE", "/creations/"+made.ID, "", nil); c != 404 {
		t.Errorf("dismiss again: %d", c)
	}
	if c := e.do(t, "GET", "/creations/"+made.ID+"/torrent", "", nil); c != 404 {
		t.Errorf("download once dismissed: %d", c)
	}
	if l := e.list(t); len(l.Torrents) != 1 {
		t.Error("dismissing it removed the seeding torrent")
	}
}

func TestCreateAnswersInWords(t *testing.T) {
	e := newEnv(t)
	e.do(t, "POST", "/auth/setup", `{"username":"dan","password":"a-good-password"}`, nil)
	var top folderListing
	e.do(t, "GET", "/folders", "", &top)
	downloads := top.Entries[0].Path
	if err := os.WriteFile(filepath.Join(downloads, "song.mp3"), bytes.Repeat([]byte("la"), 40_000), 0o600); err != nil {
		t.Fatal(err)
	}

	var p map[string]any
	if c := e.do(t, "POST", "/creations/preview", `{"path":"`+filepath.Join(downloads, "song.mp3")+`"}`, &p); c != 200 || p["files"] != 1.0 || p["size"] != 80_000.0 || p["name"] != "song.mp3" {
		t.Errorf("preview a path: %d %v", c, p)
	}
	if c := e.do(t, "POST", "/creations/preview", `{"size":44400000000}`, &p); c != 200 || p["pieceLength"] != float64(16<<20) || p["pieces"] != 2647.0 {
		t.Errorf("preview a size: %d %v", c, p)
	}
	for what, req := range map[string][2]string{
		"outside the folders": {"POST /creations", `{"path":"/etc"}`},
		"a bad piece size":    {"POST /creations/preview", `{"size":10,"pieceLength":1000}`},
		"a bad folder":        {"GET /folders?path=/etc", ""},
		"a hidden file":       {"POST /uploads", `{"files":[{"path":".x","size":1}]}`},
	} {
		method, path, _ := cut(req[0])
		var body map[string]any
		if c := e.do(t, method, path, req[1], &body); c != 422 || body["fields"] == nil {
			t.Errorf("%s: %d %v", what, c, body)
		}
	}

	var up struct{ ID string }
	e.do(t, "POST", "/uploads", `{"files":[{"path":"x.bin","size":10}]}`, &up)
	if c, _ := e.chunk(t, up.ID, 0, 5, []byte("x")); c != 409 {
		t.Errorf("a gap: %d", c)
	}
	if c, _ := e.chunk(t, up.ID, 0, 0, bytes.Repeat([]byte("x"), 11)); c != 422 {
		t.Errorf("past the end: %d", c)
	}
	if c, _ := e.chunk(t, up.ID, 3, 0, []byte("x")); c != 422 {
		t.Errorf("no such file: %d", c)
	}
	if c, _ := e.chunk(t, up.ID, 0, 0, make([]byte, 8<<20+1)); c != 413 {
		t.Errorf("too big: %d", c)
	}
	if c, _ := e.chunk(t, "nope", 0, 0, []byte("x")); c != 404 {
		t.Errorf("no such upload: %d", c)
	}
	if c := e.do(t, "DELETE", "/uploads/"+up.ID, "", nil); c != 204 {
		t.Errorf("cancel: %d", c)
	}
	if c := e.do(t, "DELETE", "/uploads/"+up.ID, "", nil); c != 404 {
		t.Errorf("cancel again: %d", c)
	}

	// Signed out, none of it.
	e.do(t, "POST", "/auth/logout", "", nil)
	for _, path := range []string{"/folders", "/creations", "/uploads"} {
		if c := e.do(t, "GET", path, "", nil); c != 401 {
			t.Errorf("%s signed out: %d", path, c)
		}
	}
}

func cut(s string) (method, path string, ok bool) {
	for i := range s {
		if s[i] == ' ' {
			return s[:i], s[i+1:], true
		}
	}
	return s, "", false
}
