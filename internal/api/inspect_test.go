package api

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The Add dialog's look at a torrent before adding it.
func TestInspectTorrent(t *testing.T) {
	e := newEnv(t)
	e.do(t, "POST", "/auth/setup", `{"username":"dan","password":"a-good-password"}`, nil)
	file, hash := makeFolderTorrent(t)
	b64 := base64.StdEncoding.EncodeToString(file)

	type preview struct {
		Hash         string `json:"hash"`
		Name         string `json:"name"`
		DetailsKnown bool   `json:"detailsKnown"`
		Size         int64  `json:"size"`
		Private      bool   `json:"private"`
		Files        []struct {
			Path string `json:"path"`
			Size int64  `json:"size"`
		} `json:"files"`
		Trackers    []string `json:"trackers"`
		TorrentFile string   `json:"torrentFile"`
		Existing    *struct {
			Hash        string   `json:"hash"`
			State       string   `json:"state"`
			NewTrackers []string `json:"newTrackers"`
		} `json:"existing"`
	}

	// A .torrent file: everything is known.
	var p preview
	if c := e.do(t, "POST", "/torrents/inspect", `{"torrentFile":"`+b64+`"}`, &p); c != 200 {
		t.Fatalf("inspect a file: %d", c)
	}
	if p.Hash != hash || p.Name != "made-up-folder" || !p.DetailsKnown || !p.Private || p.Size != 3*16<<10+8<<10 || p.Existing != nil {
		t.Errorf("preview = %+v", p)
	}
	if len(p.Files) != 2 || p.Files[1].Path != "made-up-folder/sub/b.bin" || p.Files[1].Size != 8<<10 {
		t.Errorf("files = %+v", p.Files)
	}
	if len(p.Trackers) != 1 || p.Trackers[0] != "http://127.0.0.1:1/announce" {
		t.Errorf("trackers = %q", p.Trackers)
	}
	if n := len(e.list(t).Torrents); n != 0 {
		t.Errorf("inspecting added %d torrents", n)
	}

	// Once added, a magnet link for it is a duplicate with one new tracker.
	if c := e.do(t, "POST", "/torrents", addBody(t, file, ""), nil); c != 200 {
		t.Fatalf("add: %d", c)
	}
	magnet := "magnet:?xt=urn:btih:" + hash + "&dn=Same&tr=http%3A%2F%2F127.0.0.1%3A1%2Fannounce&tr=udp%3A%2F%2F127.0.0.1%3A2%2Fannounce"
	p = preview{}
	if c := e.do(t, "POST", "/torrents/inspect", `{"magnet":"`+magnet+`"}`, &p); c != 200 {
		t.Fatalf("inspect a magnet: %d", c)
	}
	if p.DetailsKnown || p.Name != "Same" || p.Existing == nil || p.Existing.Hash != hash || p.Existing.State != "paused" {
		t.Errorf("duplicate magnet = %+v", p)
	} else if len(p.Existing.NewTrackers) != 1 || p.Existing.NewTrackers[0] != "udp://127.0.0.1:2/announce" {
		t.Errorf("new trackers = %q", p.Existing.NewTrackers)
	}

	// A web address: fetched, and the file handed back for the add.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/get" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(file)
	}))
	defer srv.Close()
	p = preview{}
	if c := e.do(t, "POST", "/torrents/inspect", `{"url":"`+srv.URL+`/get?apikey=k"}`, &p); c != 200 {
		t.Fatalf("inspect an address: %d", c)
	}
	if p.Hash != hash || p.TorrentFile != b64 || !p.DetailsKnown {
		t.Errorf("from an address: hash %s, file given back %v", p.Hash, p.TorrentFile == b64)
	}

	var er map[string]any
	for body, field := range map[string]string{
		`{}`: "magnet",
		`{"magnet":"magnet:?xt=urn:btih:` + hash + `","url":"http://127.0.0.1:1/"}`: "magnet",
		`{"torrentFile":"bm90IGEgdG9ycmVudA=="}`:                                    "torrentFile",
		`{"magnet":"magnet:?dn=no-hash"}`:                                           "magnet",
		`{"url":"` + srv.URL + `/missing?apikey=k"}`:                                "url",
		`{"url":"ftp://127.0.0.1/x.torrent"}`:                                       "url",
	} {
		er = nil
		c := e.do(t, "POST", "/torrents/inspect", body, &er)
		fields, _ := er["fields"].(map[string]any)
		if c != 422 || fields[field] == nil {
			t.Errorf("%s: %d %v", body, c, er)
		}
		if msg, _ := fields[field].(string); strings.Contains(msg, "apikey") {
			t.Errorf("%s: the message repeats the address: %s", body, msg)
		}
	}
}

// A magnet waiting in the Add dialog: not listed, asked about until it is
// added (here before its details come, as "Add now") or the dialog closes.
func TestWaitingMagnets(t *testing.T) {
	e := newEnv(t)
	e.do(t, "POST", "/auth/setup", `{"username":"dan","password":"a-good-password"}`, nil)
	hash := strings.Repeat("ab", 20)
	magnet := "magnet:?xt=urn:btih:" + hash + "&dn=Waiting.Here"
	var p map[string]any
	if c := e.do(t, "POST", "/torrents/inspect", `{"magnet":"`+magnet+`","fetchDetails":true}`, &p); c != 200 || p["waiting"] != true || p["detailsKnown"] != false || p["name"] != "Waiting.Here" {
		t.Fatalf("start waiting: %d %v", c, p)
	}
	if c := e.do(t, "GET", "/torrents/inspect/"+hash, "", &p); c != 200 || p["waiting"] != true || p["peers"] != 0.0 {
		t.Errorf("ask while waiting: %d %v", c, p)
	}
	if n := len(e.list(t).Torrents); n != 0 {
		t.Errorf("%d torrents listed while one waits", n)
	}
	var res map[string]any
	if c := e.do(t, "POST", "/torrents", `{"magnet":"`+magnet+`","tags":["now"]}`, &res); c != 200 || res["alreadyAdded"] != false {
		t.Fatalf("add now: %d %v", c, res)
	}
	if l := e.list(t); len(l.Torrents) != 1 || l.Torrents[0]["hash"] != hash || len(l.Torrents[0]["tags"].([]any)) != 1 {
		t.Errorf("after adding: %+v", l)
	}
	var er map[string]any
	if c := e.do(t, "GET", "/torrents/inspect/"+hash, "", &er); c != 404 {
		t.Errorf("still waiting once added: %d %v", c, er)
	}
	// Closing the dialog never removes a torrent that was added.
	if c := e.do(t, "DELETE", "/torrents/inspect/"+hash, "", nil); c != 404 || len(e.list(t).Torrents) != 1 {
		t.Errorf("cancelling an added torrent: %d", c)
	}

	other := strings.Repeat("cd", 20)
	e.do(t, "POST", "/torrents/inspect", `{"magnet":"magnet:?xt=urn:btih:`+other+`","fetchDetails":true}`, nil)
	if c := e.do(t, "DELETE", "/torrents/inspect/"+other, "", nil); c != 204 {
		t.Errorf("cancel: %d", c)
	}
	if c := e.do(t, "GET", "/torrents/inspect/"+other, "", nil); c != 404 {
		t.Errorf("asking after cancelling: %d", c)
	}
	// Without fetchDetails, inspecting starts nothing.
	third := strings.Repeat("ef", 20)
	e.do(t, "POST", "/torrents/inspect", `{"magnet":"magnet:?xt=urn:btih:`+third+`"}`, nil)
	if c := e.do(t, "GET", "/torrents/inspect/"+third, "", nil); c != 404 {
		t.Errorf("waiting without being asked to: %d", c)
	}
}
