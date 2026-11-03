package api

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// Category, tags, moving and file priorities, from the list's menus and the
// Files tab.
func TestEditingTorrents(t *testing.T) {
	e := newEnv(t)
	e.do(t, "POST", "/auth/setup", `{"username":"dan","password":"a-good-password"}`, nil)
	file, hash := makeFolderTorrent(t)
	if c := e.do(t, "POST", "/torrents", addBody(t, file, ""), nil); c != 200 {
		t.Fatalf("add: %d", c)
	}
	if c := e.do(t, "PUT", "/settings/downloads", `{"folder":"","incompleteFolder":"","categories":[{"name":"linux","folder":""}]}`, nil); c != 200 {
		t.Fatalf("categories: %d", c)
	}
	row := func() map[string]any {
		t.Helper()
		var r map[string]any
		if c := e.do(t, "GET", "/torrents/"+hash, "", &r); c != 200 {
			t.Fatalf("get: %d", c)
		}
		return r
	}
	missing := strings.Repeat("0", 40)
	var er map[string]any

	// Category.
	if c := e.do(t, "PUT", "/torrents/category", `{"hashes":["`+hash+`"],"category":"nope"}`, &er); c != 422 || !strings.Contains(er["fields"].(map[string]any)["category"].(string), "no category") {
		t.Errorf("an unknown category: %d %v", c, er)
	}
	if c := e.do(t, "PUT", "/torrents/category", `{"hashes":["`+hash+`"],"category":"linux"}`, nil); c != 204 || row()["category"] != "linux" {
		t.Errorf("set category: %d %v", c, row()["category"])
	}
	if c := e.do(t, "PUT", "/torrents/category", `{"hashes":["`+hash+`"],"category":""}`, nil); c != 204 || row()["category"] != "" {
		t.Errorf("clear category: %d %v", c, row()["category"])
	}
	if c := e.do(t, "PUT", "/torrents/category", `{"hashes":["`+missing+`"],"category":"linux"}`, nil); c != 404 {
		t.Errorf("category of an unknown torrent: %d", c)
	}

	// Tags.
	tags := func() string {
		var out []string
		for _, x := range row()["tags"].([]any) {
			out = append(out, x.(string))
		}
		return strings.Join(out, ",")
	}
	if c := e.do(t, "PUT", "/torrents/tags", `{"hashes":["`+hash+`"],"add":[" b ","a",""]}`, nil); c != 204 || tags() != "a,b" {
		t.Errorf("add tags: %d %q", c, tags())
	}
	if c := e.do(t, "PUT", "/torrents/tags", `{"hashes":["`+hash+`"],"remove":["a"]}`, nil); c != 204 || tags() != "b" {
		t.Errorf("remove a tag: %d %q", c, tags())
	}
	if c := e.do(t, "PUT", "/torrents/tags", `{"hashes":["`+hash+`"],"add":[" "]}`, nil); c != 422 {
		t.Errorf("no tags: %d", c)
	}

	// Moving: the folder is checked like Settings' folders.
	if c := e.do(t, "POST", "/torrents/move", `{"hashes":["`+hash+`"],"folder":"relative/path"}`, &er); c != 422 {
		t.Errorf("a relative folder: %d %v", c, er)
	}
	gone := t.TempDir() + "/not-there"
	if c := e.do(t, "POST", "/torrents/move", `{"hashes":["`+hash+`"],"folder":"`+gone+`"}`, &er); c != 422 || !strings.Contains(er["fields"].(map[string]any)["folder"].(string), "doesn't exist") {
		t.Errorf("a missing folder: %d %v", c, er)
	}
	to := t.TempDir()
	if c := e.do(t, "POST", "/torrents/move", `{"hashes":["`+hash+`","`+missing+`"],"folder":"`+to+`"}`, nil); c != 404 || row()["savePath"] == to {
		t.Errorf("moving with an unknown torrent among them: %d, now in %v", c, row()["savePath"])
	}
	if c := e.do(t, "POST", "/torrents/move", `{"hashes":["`+hash+`"],"folder":"`+to+`"}`, nil); c != 204 {
		t.Errorf("move: %d", c)
	}
	deadline := time.Now().Add(10 * time.Second)
	for row()["savePath"] != to {
		if time.Now().After(deadline) {
			t.Fatalf("never moved: %v", row())
		}
		time.Sleep(50 * time.Millisecond)
	}

	// File priorities.
	if c := e.do(t, "PUT", "/torrents/"+hash+"/files", `{"files":[{"index":1,"priority":"skip"}]}`, nil); c != 204 {
		t.Errorf("skip a file: %d", c)
	}
	var files struct {
		Files []struct {
			Priority string `json:"priority"`
		} `json:"files"`
	}
	e.do(t, "GET", "/torrents/"+hash+"/files", "", &files)
	if len(files.Files) != 2 || files.Files[0].Priority != "normal" || files.Files[1].Priority != "skip" {
		t.Errorf("files = %+v", files)
	}
	if c := e.do(t, "PUT", "/torrents/"+hash+"/files", `{"files":[{"index":0,"priority":"urgent"}]}`, nil); c != 422 {
		t.Errorf("an unknown priority: %d", c)
	}
	if c := e.do(t, "PUT", "/torrents/"+hash+"/files", `{"files":[{"index":9,"priority":"high"}]}`, &er); c != 409 || !strings.Contains(er["message"].(string), "no file number 9") {
		t.Errorf("an unknown file: %d %v", c, er)
	}
	if c := e.do(t, "PUT", "/torrents/"+missing+"/files", `{"files":[{"index":0,"priority":"high"}]}`, nil); c != 404 {
		t.Errorf("files of an unknown torrent: %d", c)
	}
}

// The Trackers tab's Add, Edit, Remove and Reannounce.
func TestEditingTrackers(t *testing.T) {
	e := newEnv(t)
	e.do(t, "POST", "/auth/setup", `{"username":"dan","password":"a-good-password"}`, nil)
	file, hash := makeFolderTorrent(t)
	if c := e.do(t, "POST", "/torrents", addBody(t, file, ""), nil); c != 200 {
		t.Fatalf("add: %d", c)
	}
	urls := func() string {
		var l struct {
			Trackers []struct {
				URL  string `json:"url"`
				Tier int    `json:"tier"`
			} `json:"trackers"`
		}
		e.do(t, "GET", "/torrents/"+hash+"/trackers", "", &l)
		var out []string
		for _, tr := range l.Trackers {
			out = append(out, fmt.Sprintf("%d:%s", tr.Tier, tr.URL))
		}
		return strings.Join(out, " ")
	}
	if c := e.do(t, "POST", "/torrents/"+hash+"/trackers", `{"urls":["udp://127.0.0.1:2/announce"]}`, nil); c != 204 {
		t.Errorf("add: %d", c)
	}
	if got := urls(); got != "0:http://127.0.0.1:1/announce 1:udp://127.0.0.1:2/announce" {
		t.Errorf("after adding: %s", got)
	}
	var er map[string]any
	if c := e.do(t, "PUT", "/torrents/"+hash+"/trackers", `{"tiers":[["wss://127.0.0.1:3/announce"]]}`, &er); c != 422 || !strings.Contains(er["fields"].(map[string]any)["trackers"].(string), "wss://") {
		t.Errorf("a bad address: %d %v", c, er)
	}
	if c := e.do(t, "PUT", "/torrents/"+hash+"/trackers", `{"tiers":[[],["udp://127.0.0.1:2/announce"]]}`, nil); c != 204 || urls() != "0:udp://127.0.0.1:2/announce" {
		t.Errorf("replace: %d %s", c, urls())
	}
	if c := e.do(t, "POST", "/torrents/"+hash+"/trackers", `{"urls":[]}`, nil); c != 422 {
		t.Errorf("adding nothing: %d", c)
	}
	if c := e.do(t, "POST", "/torrents/actions", `{"action":"reannounce","hashes":["`+hash+`"]}`, nil); c != 204 {
		t.Errorf("reannounce: %d", c)
	}
	if c := e.do(t, "PUT", "/torrents/"+strings.Repeat("0", 40)+"/trackers", `{"tiers":[]}`, nil); c != 404 {
		t.Errorf("an unknown torrent: %d", c)
	}
}

// The disk banner's level: 5 GB unless set, kept when a caller leaves it
// out, 0 for no warning; the live totals carry it.
func TestLowSpaceWarning(t *testing.T) {
	e := newEnv(t)
	e.do(t, "POST", "/auth/setup", `{"username":"dan","password":"a-good-password"}`, nil)
	var d, tr map[string]any
	if e.do(t, "GET", "/settings/downloads", "", &d); d["lowSpaceWarningGB"] != 5.0 {
		t.Errorf("default = %v", d["lowSpaceWarningGB"])
	}
	if e.do(t, "GET", "/transfer", "", &tr); tr["lowSpace"] != float64(5<<30) {
		t.Errorf("transfer lowSpace = %v", tr["lowSpace"])
	}
	if c := e.do(t, "PUT", "/settings/downloads", `{"folder":"","incompleteFolder":"","categories":[],"lowSpaceWarningGB":20}`, &d); c != 200 || d["lowSpaceWarningGB"] != 20.0 {
		t.Errorf("set 20: %d %v", c, d)
	}
	if c := e.do(t, "PUT", "/settings/downloads", `{"folder":"","incompleteFolder":"","categories":[]}`, &d); c != 200 || d["lowSpaceWarningGB"] != 20.0 {
		t.Errorf("left out: %d %v", c, d["lowSpaceWarningGB"])
	}
	if c := e.do(t, "PUT", "/settings/downloads", `{"lowSpaceWarningGB":0}`, &d); c != 200 || d["lowSpaceWarningGB"] != 0.0 {
		t.Errorf("off: %d %v", c, d)
	}
	if c := e.do(t, "PUT", "/settings/downloads", `{"lowSpaceWarningGB":-1}`, nil); c != 422 {
		t.Errorf("negative: %d", c)
	}
}
