package api

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
)

// makeTorrent builds a small .torrent file of made-up data, with no tracker.
func makeTorrent(t *testing.T, name string) (file []byte, hash string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, name), bytes.Repeat([]byte(name), 5000), 0o600); err != nil {
		t.Fatal(err)
	}
	info := metainfo.Info{PieceLength: 16 << 10}
	if err := info.BuildFromFilePath(filepath.Join(dir, name)); err != nil {
		t.Fatal(err)
	}
	var mi metainfo.MetaInfo
	var err error
	if mi.InfoBytes, err = bencode.Marshal(info); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := mi.Write(&buf); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes(), mi.HashInfoBytes().HexString()
}

func addBody(t *testing.T, file []byte, extra string) string {
	t.Helper()
	b := `{"torrentFile":"` + base64.StdEncoding.EncodeToString(file) + `","paused":true`
	if extra != "" {
		b += "," + extra
	}
	return b + "}"
}

type listed struct {
	Rev      int64            `json:"rev"`
	Torrents []map[string]any `json:"torrents"`
}

func (e *env) list(t *testing.T) listed {
	t.Helper()
	var l listed
	if c := e.do(t, "GET", "/torrents", "", &l); c != 200 {
		t.Fatalf("list: %d", c)
	}
	return l
}

func TestTorrentEndpoints(t *testing.T) {
	e := newEnv(t)
	e.do(t, "POST", "/auth/setup", `{"username":"dan","password":"a-good-password"}`, nil)
	file, hash := makeTorrent(t, "made-up-data.bin")

	var er map[string]any
	if c := e.do(t, "POST", "/torrents", `{"paused":true}`, &er); c != 422 {
		t.Errorf("nothing to add: %d %v", c, er)
	}
	if c := e.do(t, "POST", "/torrents", addBody(t, file, `"category":"nope"`), &er); c != 422 || !strings.Contains(er["fields"].(map[string]any)["category"].(string), "no category") {
		t.Errorf("unknown category: %d %v", c, er)
	}
	var res map[string]any
	if c := e.do(t, "POST", "/torrents", addBody(t, file, `"tags":["b","a","b"]`), &res); c != 200 || res["hash"] != hash || res["alreadyAdded"] != false {
		t.Fatalf("add: %d %v", c, res)
	}
	if c := e.do(t, "POST", "/torrents", addBody(t, file, ""), &res); c != 200 || res["alreadyAdded"] != true {
		t.Errorf("adding it again: %d %v", c, res)
	}

	l := e.list(t)
	if len(l.Torrents) != 1 {
		t.Fatalf("list = %+v", l)
	}
	row := l.Torrents[0]
	if row["name"] != "made-up-data.bin" || row["state"] != "paused" || row["size"].(float64) != 5000*16 {
		t.Errorf("row = %v", row)
	}
	if tags := row["tags"].([]any); len(tags) != 2 {
		t.Errorf("tags = %v", tags)
	}
	// Added the ordinary way: not marked as made from the person's files.
	if v, ok := row["madeFromOwnFiles"]; ok {
		t.Errorf("an added torrent has madeFromOwnFiles = %v", v)
	}

	if c := e.do(t, "POST", "/torrents/actions", `{"action":"resume","hashes":["`+hash+`"]}`, nil); c != 204 {
		t.Errorf("resume: %d", c)
	}
	if st := e.list(t).Torrents[0]["state"]; st == "paused" {
		t.Error("still paused after resume")
	}
	missing := strings.Repeat("0", 40)
	if c := e.do(t, "POST", "/torrents/actions", `{"action":"pause","hashes":["`+hash+`","`+missing+`"]}`, &er); c != 404 {
		t.Errorf("an unknown hash: %d %v", c, er)
	}
	for _, a := range []string{"queueTop", "queueUp", "queueDown", "queueBottom"} {
		if c := e.do(t, "POST", "/torrents/actions", `{"action":"`+a+`","hashes":["`+hash+`"]}`, nil); c != 204 {
			t.Errorf("%s: %d", a, c)
		}
	}
	if c := e.do(t, "POST", "/torrents/actions", `{"action":"explode","hashes":["`+hash+`"]}`, nil); c != 400 {
		t.Errorf("an unknown action: %d", c)
	}
	if c := e.do(t, "POST", "/torrents/remove", `{"hashes":["`+hash+`"],"deleteFiles":true}`, nil); c != 204 {
		t.Errorf("remove: %d", c)
	}
	if n := len(e.list(t).Torrents); n != 0 {
		t.Errorf("%d torrents after removing", n)
	}

	var tr map[string]any
	if c := e.do(t, "GET", "/transfer", "", &tr); c != 200 || tr["vpn"] != "none" || tr["freeSpace"].(float64) <= 0 {
		t.Errorf("transfer: %d %v", c, tr)
	}
}

// The stream starts with the whole list, then sends what changes.
func TestEventsStreamStartsWithTheList(t *testing.T) {
	e := newEnv(t)
	e.do(t, "POST", "/auth/setup", `{"username":"dan","password":"a-good-password"}`, nil)
	file, hash := makeTorrent(t, "streamed.bin")
	e.do(t, "POST", "/torrents", addBody(t, file, ""), nil)

	req, _ := http.NewRequest("GET", e.srv.URL+"/api/v1/events", nil)
	resp, err := e.browser.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	next := func() (string, string) {
		t.Helper()
		var typ string
		deadline := time.Now().Add(10 * time.Second)
		for sc.Scan() && time.Now().Before(deadline) {
			line := sc.Text()
			if v, ok := strings.CutPrefix(line, "event: "); ok {
				typ = v
			}
			if v, ok := strings.CutPrefix(line, "data: "); ok {
				return typ, v
			}
		}
		t.Fatal("the stream ended")
		return "", ""
	}
	typ, data := next()
	var snap listed
	if typ != "torrents.snapshot" || json.Unmarshal([]byte(data), &snap) != nil || len(snap.Torrents) != 1 || snap.Torrents[0]["hash"] != hash {
		t.Fatalf("first event %s %s", typ, data)
	}
	if typ, _ := next(); typ != "transfer" {
		t.Fatalf("second event %s", typ)
	}

	// Resuming it changes its row: a delta follows the snapshot's rev.
	e.do(t, "POST", "/torrents/actions", `{"action":"resume","hashes":["`+hash+`"]}`, nil)
	for {
		typ, data := next()
		if typ != "torrents.delta" {
			continue
		}
		var d struct {
			From    int64            `json:"from"`
			Rev     int64            `json:"rev"`
			Changed []map[string]any `json:"changed"`
		}
		if err := json.Unmarshal([]byte(data), &d); err != nil {
			t.Fatal(err)
		}
		if d.Rev <= snap.Rev {
			// Already in the snapshot: the change it took, sent to every
			// stream, this one too (the browser skips it).
			continue
		}
		if d.From != snap.Rev || d.Rev != snap.Rev+1 || len(d.Changed) != 1 || d.Changed[0]["hash"] != hash {
			t.Errorf("delta %s after snapshot rev %d", data, snap.Rev)
		}
		return
	}
}

// With more space to keep free than the disk has, a new download waits,
// and the list says how much it needs; with the level off it doesn't.
func TestDownloadsWaitingForSpaceAreListed(t *testing.T) {
	e := newEnv(t)
	e.do(t, "POST", "/auth/setup", `{"username":"dan","password":"a-good-password"}`, nil)
	const keepGB = 100_000 // more than any disk running the tests has
	if c := e.do(t, "PUT", "/settings/downloads", `{"lowSpaceWarningGB":100000}`, nil); c != 200 {
		t.Fatalf("level: %d", c)
	}
	file, hash := makeTorrent(t, "made-up-data.bin")
	if c := e.do(t, "POST", "/torrents", addBody(t, file, ""), nil); c != 200 {
		t.Fatalf("add: %d", c)
	}
	if c := e.do(t, "POST", "/torrents/actions", `{"action":"resume","hashes":["`+hash+`"]}`, nil); c != 204 {
		t.Fatalf("resume: %d", c)
	}
	row := func() map[string]any {
		t.Helper()
		l := e.list(t)
		if len(l.Torrents) != 1 {
			t.Fatalf("listed %d torrents", len(l.Torrents))
		}
		return l.Torrents[0]
	}
	deadline := time.Now().Add(10 * time.Second)
	for row()["state"] != "waitingForSpace" {
		if time.Now().After(deadline) {
			t.Fatalf("never waited for space: %v", row())
		}
		time.Sleep(50 * time.Millisecond)
	}
	w, _ := row()["spaceWait"].(map[string]any)
	if w["keep"] != float64(int64(keepGB)<<30) || w["need"].(float64) <= 0 || w["free"].(float64) < 0 {
		t.Errorf("spaceWait = %v", w)
	}

	if c := e.do(t, "PUT", "/settings/downloads", `{"lowSpaceWarningGB":0}`, nil); c != 200 {
		t.Fatalf("level off: %d", c)
	}
	deadline = time.Now().Add(10 * time.Second)
	for r := row(); r["state"] == "waitingForSpace" || r["spaceWait"] != nil; r = row() {
		if time.Now().After(deadline) {
			t.Fatalf("still waits with the level off: %v", r)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
