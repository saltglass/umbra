package api

import (
	"strings"
	"testing"
)

// A torrent's limits: none of its own at first, following its category;
// changing some fields leaves the others; null follows the category again,
// a negative goal is none; nonsense and unknown torrents are refused.
func TestTorrentLimits(t *testing.T) {
	e := newEnv(t)
	e.do(t, "POST", "/auth/setup", `{"username":"dan","password":"a-good-password"}`, nil)
	if c := e.do(t, "PUT", "/settings/downloads", `{"categories":[{"name":"linux","folder":"","ratio":2,"uploadLimitKBs":300}]}`, nil); c != 200 {
		t.Fatalf("categories: %d", c)
	}
	if c := e.do(t, "PUT", "/settings/seeding", `{"ratio":null,"seedingMinutes":1440,"inactiveMinutes":null}`, nil); c != 200 {
		t.Fatalf("seeding: %d", c)
	}
	file, hash := makeFolderTorrent(t)
	if c := e.do(t, "POST", "/torrents", addBody(t, file, `"category":"linux"`), nil); c != 200 {
		t.Fatalf("add: %d", c)
	}
	type limits struct {
		Own      map[string]any `json:"own"`
		InForce  map[string]any `json:"inForce"`
		Category string         `json:"category"`
	}
	get := func() limits {
		t.Helper()
		var l limits
		if c := e.do(t, "GET", "/torrents/"+hash+"/limits", "", &l); c != 200 {
			t.Fatalf("get: %d", c)
		}
		return l
	}
	l := get()
	if l.Own["ratio"] != nil || l.Own["downloadLimitKBs"] != 0.0 || l.Category != "linux" {
		t.Errorf("own at first: %v, category %q", l.Own, l.Category)
	}
	from := l.InForce["from"].(map[string]any)
	if l.InForce["ratio"] != 2.0 || from["ratio"] != "category" || l.InForce["seedingMinutes"] != 1440.0 || from["seedingMinutes"] != "global" ||
		l.InForce["inactiveMinutes"] != nil || from["inactiveMinutes"] != "none" || l.InForce["uploadLimitKBs"] != 300.0 || from["uploadLimitKBs"] != "category" {
		t.Errorf("in force at first: %v", l.InForce)
	}

	put := func(body string) int {
		t.Helper()
		return e.do(t, "PUT", "/torrents/limits", body, nil)
	}
	if c := put(`{"hashes":["` + hash + `"],"ratio":0.5,"downloadLimitKBs":200}`); c != 204 {
		t.Fatalf("set: %d", c)
	}
	if c := put(`{"hashes":["` + hash + `"],"seedingMinutes":-1}`); c != 204 {
		t.Fatalf("set none: %d", c)
	}
	l = get()
	if l.Own["ratio"] != 0.5 || l.Own["seedingMinutes"] != -1.0 || l.Own["downloadLimitKBs"] != 200.0 || l.InForce["seedingMinutes"] != nil {
		t.Errorf("after setting: own %v, in force %v", l.Own, l.InForce)
	}
	if c := put(`{"hashes":["` + hash + `"],"ratio":null}`); c != 204 {
		t.Fatalf("follow: %d", c)
	}
	if l = get(); l.Own["ratio"] != nil || l.InForce["ratio"] != 2.0 || l.Own["downloadLimitKBs"] != 200.0 {
		t.Errorf("after following the category again: own %v, in force %v", l.Own, l.InForce)
	}

	for _, body := range []string{`{"hashes":[]}`, `{"hashes":["` + hash + `"],"ratio":"lots"}`, `{"hashes":["` + hash + `"],"uploadLimitKBs":-5}`} {
		if c := put(body); c != 422 {
			t.Errorf("%s: %d, want 422", body, c)
		}
	}
	if c := put(`{"hashes":["` + strings.Repeat("0", 40) + `"],"ratio":1}`); c != 404 {
		t.Errorf("an unknown torrent: %d, want 404", c)
	}
	if c := e.do(t, "GET", "/torrents/"+strings.Repeat("0", 40)+"/limits", "", nil); c != 404 {
		t.Errorf("limits of an unknown torrent: %d, want 404", c)
	}
}
