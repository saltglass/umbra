package qbt

import (
	"bytes"
	"context"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"testing"

	"github.com/saltglass/umbra/internal/engine"
	"github.com/saltglass/umbra/internal/settings"
	"github.com/saltglass/umbra/internal/torrents"
)

// post sends a form with the app password and returns status and body.
func (e *env) post(t *testing.T, path string, form url.Values) (int, string) {
	t.Helper()
	code, body, _ := e.call(t, "POST", path, "Authorization", basic("", e.settings.Security().AppPassword), "form", form.Encode())
	return code, body
}

// upload sends torrents/add with .torrent files and fields.
func (e *env) upload(t *testing.T, files map[string][]byte, fields url.Values) (int, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, vs := range fields {
		for _, v := range vs {
			_ = mw.WriteField(k, v)
		}
	}
	for name, b := range files {
		fw, _ := mw.CreateFormFile("torrents", name)
		_, _ = fw.Write(b)
	}
	_ = mw.Close()
	code, body, _ := e.call(t, "POST", "/torrents/add",
		"Authorization", basic("", e.settings.Security().AppPassword), "body", buf.String(), "Content-Type", mw.FormDataContentType())
	return code, body
}

func (e *env) status(t *testing.T, hash string) (engine.Status, bool) {
	t.Helper()
	eng, err := e.torrents.Engine()
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range eng.List() {
		if s.Hash == hash {
			return s, true
		}
	}
	return engine.Status{}, false
}

// Adding answers as qBittorrent 5.3: the counts on success; a file that
// isn't a torrent fails the whole call (415) and adds nothing; nothing
// added at all is 409. A category that doesn't exist is made, and the
// options callers send are kept.
func TestAdd(t *testing.T) {
	e := newEnv(t)
	a, hashA := tinyTorrent(t, "a-film")
	b, hashB := tinyTorrent(t, "b-film")

	code, body := e.upload(t, map[string][]byte{"a.torrent": a}, url.Values{
		"category": {"radarr"}, "tags": {"one,two"}, "stopped": {"True"}, "ratioLimit": {"0.01"},
		"seedingTimeLimit": {"60"}, "skip_checking": {"true"}, "contentLayout": {"Original"}, "foo": {"bar"},
	})
	if code != 200 || body != `{"added_torrent_ids":["`+hashA+`"],"failure_count":0,"pending_count":0,"success_count":1}`+"\n" {
		t.Fatalf("add: %d %s", code, body)
	}
	s, _ := e.status(t, hashA)
	want := engine.Limits{Ratio: 0.01, SeedingMinutes: 60, InactiveMinutes: engine.LimitGlobal}
	if s.Category != "radarr" || fmt.Sprint(s.Tags) != "[one two]" || s.State != engine.StatePaused || s.Limits != want {
		t.Errorf("added: category %q tags %v state %s limits %+v", s.Category, s.Tags, s.State, s.Limits)
	}
	if !e.torrents.HasCategory("radarr") {
		t.Error("the new category isn't in Settings → Downloads")
	}

	if code, body := e.upload(t, map[string][]byte{"a.torrent": a}, nil); code != 409 || body != "Conflict" {
		t.Errorf("a duplicate: %d %q", code, body)
	}
	if code, body := e.upload(t, map[string][]byte{"junk.torrent": []byte("not a torrent"), "b.torrent": b}, nil); code != 415 ||
		body != "Error: 'junk.torrent' is not a valid torrent file." {
		t.Errorf("junk: %d %q", code, body)
	}
	if _, added := e.status(t, hashB); added {
		t.Error("a good file was added alongside one that isn't a torrent")
	}
	if code, _ := e.post(t, "/torrents/add", url.Values{"stopped": {"true"}}); code != 409 {
		t.Errorf("nothing to add: %d", code)
	}

	// Links: a magnet, and a web address (on this computer, so fetched
	// directly, as an indexer on the home network is).
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(b) }))
	defer srv.Close()
	magnet := "magnet:?xt=urn:btih:1111111111111111111111111111111111111111&dn=a-magnet"
	code, body = e.post(t, "/torrents/add", url.Values{"urls": {magnet + "\n" + srv.URL + "/b.torrent\nnot-a-link"}, "paused": {"true"}})
	if code != 200 || body != `{"added_torrent_ids":["1111111111111111111111111111111111111111","`+hashB+`"],"failure_count":1,"pending_count":0,"success_count":2}`+"\n" {
		t.Errorf("links: %d %s", code, body)
	}
}

// Removing, stopping and starting; unknown hashes are skipped, as in
// qBittorrent; a missing parameter is a 400 that names it.
func TestTorrentActions(t *testing.T) {
	e := newEnv(t)
	a := e.add(t, "a-film", "")
	b := e.add(t, "b-film", "")
	unknown := "0000000000000000000000000000000000000000"

	if code, body := e.post(t, "/torrents/start", url.Values{"hashes": {a + "|" + unknown}}); code != 200 || body != "" {
		t.Errorf("start: %d %q", code, body)
	}
	if s, _ := e.status(t, a); s.State == engine.StatePaused {
		t.Error("still stopped after start")
	}
	if code, _ := e.post(t, "/torrents/pause", url.Values{"hashes": {"all"}}); code != 200 {
		t.Errorf("pause (qBittorrent 4's name): %d", code)
	}
	if s, _ := e.status(t, a); s.State != engine.StatePaused {
		t.Errorf("after pause all: %s", s.State)
	}
	if code, _ := e.post(t, "/torrents/setForceStart", url.Values{"hashes": {b}, "value": {"true"}}); code != 200 {
		t.Errorf("force start: %d", code)
	}
	if s, _ := e.status(t, b); !s.Force {
		t.Error("not force-started")
	}
	for _, p := range []string{"/torrents/topPrio", "/torrents/bottomPrio", "/torrents/increasePrio", "/torrents/decreasePrio", "/torrents/reannounce", "/torrents/recheck"} {
		if code, body := e.post(t, p, url.Values{"hashes": {a}}); code != 200 {
			t.Errorf("%s: %d %q", p, code, body)
		}
	}

	for _, c := range []struct {
		form url.Values
		code int
		body string
	}{
		{url.Values{}, 400, "Missing required parameters: hashes, deleteFiles"},
		{url.Values{"hashes": {a}}, 400, "Missing required parameters: deleteFiles"},
		{url.Values{"hashes": {unknown}, "deleteFiles": {"false"}}, 200, ""},
		{url.Values{"hashes": {a}, "deleteFiles": {"false"}}, 200, ""},
	} {
		if code, body := e.post(t, "/torrents/delete", c.form); code != c.code || body != c.body {
			t.Errorf("delete %v: %d %q, want %d %q", c.form, code, body, c.code, c.body)
		}
	}
	if _, still := e.status(t, a); still {
		t.Error("not removed")
	}
	if code, body := e.post(t, "/torrents/stop", url.Values{}); code != 400 || body != "Missing required parameters: hashes" {
		t.Errorf("stop with nothing: %d %q", code, body)
	}

	// Something that changes torrents is POST only, so a link or an image
	// on another site can't do it.
	app := basic("", e.settings.Security().AppPassword)
	if code, _, _ := e.call(t, "GET", "/torrents/delete?hashes=all&deleteFiles=true", "Authorization", app); code != 405 {
		t.Errorf("GET delete: %d, want 405", code)
	}
	if _, still := e.status(t, b); !still {
		t.Error("a GET removed a torrent")
	}
}

// Categories made, changed and removed by apps are Settings → Downloads'
// categories; qBittorrent's answers for the mistakes.
func TestCategories(t *testing.T) {
	e := newEnv(t)
	hash := e.add(t, "a-film", "")
	folder := t.TempDir()
	for _, c := range []struct {
		path string
		form url.Values
		code int
		body string
	}{
		{"/torrents/createCategory", url.Values{"category": {"radarr"}, "savePath": {folder}}, 200, ""},
		{"/torrents/createCategory", url.Values{"category": {"Radarr"}}, 409, "Unable to create category"},
		{"/torrents/createCategory", url.Values{"category": {""}}, 400, "Category cannot be empty"},
		{"/torrents/createCategory", url.Values{"category": {"a/b"}}, 409, "Incorrect category name"},
		{"/torrents/createCategory", url.Values{"category": {"nowhere"}, "savePath": {"/no/such/folder"}}, 409, "Unable to create category"},
		{"/torrents/editCategory", url.Values{"category": {"nope"}, "savePath": {folder}}, 404, "Category does not exist"},
		{"/torrents/editCategory", url.Values{"category": {"radarr"}, "savePath": {""}}, 200, ""},
		{"/torrents/setCategory", url.Values{"hashes": {hash}, "category": {"nope"}}, 409, "Incorrect category name"},
		{"/torrents/setCategory", url.Values{"hashes": {hash}, "category": {"radarr"}}, 200, ""},
	} {
		if code, body := e.post(t, c.path, c.form); code != c.code || body != c.body {
			t.Errorf("%s %v: %d %q, want %d %q", c.path, c.form, code, body, c.code, c.body)
		}
	}
	if s, _ := e.status(t, hash); s.Category != "radarr" {
		t.Errorf("category %q", s.Category)
	}
	if code, _ := e.post(t, "/torrents/removeCategories", url.Values{"categories": {"radarr\nnope"}}); code != 200 {
		t.Errorf("remove: %d", code)
	}
	if s, _ := e.status(t, hash); s.Category != "" || e.torrents.HasCategory("radarr") {
		t.Errorf("after removing: torrent's %q, still in Settings %v", s.Category, e.torrents.HasCategory("radarr"))
	}
}

// Tags: made ahead (cross-seed), added, taken off, deleted everywhere.
func TestTags(t *testing.T) {
	e := newEnv(t)
	a := e.add(t, "a-film", "", "old")
	tags := func() string {
		var l []string
		e.get(t, "/torrents/tags", &l)
		return fmt.Sprint(l)
	}
	if code, _ := e.post(t, "/torrents/createTags", url.Values{"tags": {"cross-seed, later"}}); code != 200 || tags() != "[cross-seed later old]" {
		t.Errorf("createTags: %d, tags %s", code, tags())
	}
	if code, body := e.post(t, "/torrents/addTags", url.Values{"hashes": {a}}); code != 400 || body != "Missing required parameters: tags" {
		t.Errorf("addTags without tags: %d %q", code, body)
	}
	e.post(t, "/torrents/addTags", url.Values{"hashes": {a}, "tags": {"cross-seed,new"}})
	if s, _ := e.status(t, a); fmt.Sprint(s.Tags) != "[cross-seed new old]" {
		t.Errorf("after addTags: %v", s.Tags)
	}
	e.post(t, "/torrents/removeTags", url.Values{"hashes": {a}, "tags": {"new"}})
	e.post(t, "/torrents/deleteTags", url.Values{"tags": {"old,later"}})
	if s, _ := e.status(t, a); fmt.Sprint(s.Tags) != "[cross-seed]" || tags() != "[cross-seed]" {
		t.Errorf("after removing and deleting: torrent %v, tags %s", s.Tags, tags())
	}
	e.post(t, "/torrents/removeTags", url.Values{"hashes": {a}}) // no tags: all of them
	if s, _ := e.status(t, a); len(s.Tags) != 0 {
		t.Errorf("removeTags without tags left %v", s.Tags)
	}
}

// Moving, trackers, file priorities and limits.
func TestOneTorrentsChanges(t *testing.T) {
	e := newEnv(t)
	hash := e.add(t, "a-film", "")
	for _, c := range []struct {
		path string
		form url.Values
		code int
		body string
	}{
		{"/torrents/setLocation", url.Values{"hashes": {hash}, "location": {"relative/path"}}, 409, "Cannot make save path"},
		{"/torrents/setLocation", url.Values{"hashes": {hash}, "location": {"/no/such/folder"}}, 409, "Cannot make save path"},
		{"/torrents/setLocation", url.Values{"hashes": {hash}, "location": {t.TempDir()}}, 200, ""},
		{"/torrents/addTrackers", url.Values{"hash": {hash}, "urls": {"http://127.0.0.1:1/announce\nhttp://127.0.0.1:2/announce"}}, 200, ""},
		{"/torrents/editTracker", url.Values{"hash": {hash}, "origUrl": {"http://127.0.0.1:2/announce"}, "newUrl": {"http://127.0.0.1:3/announce"}}, 200, ""},
		{"/torrents/editTracker", url.Values{"hash": {hash}, "url": {"http://nope/announce"}, "newUrl": {"http://127.0.0.1:4/announce"}}, 409, "Tracker not found"},
		{"/torrents/removeTrackers", url.Values{"hash": {hash}, "urls": {"http://127.0.0.1:1/announce"}}, 200, ""},
		{"/torrents/filePrio", url.Values{"hash": {hash}, "id": {"0"}, "priority": {"3"}}, 400, "Priority is not valid"},
		{"/torrents/filePrio", url.Values{"hash": {hash}, "id": {"5"}, "priority": {"1"}}, 409, "File ID is not valid"},
		{"/torrents/filePrio", url.Values{"hash": {hash}, "id": {"0"}, "priority": {"7"}}, 200, ""},
		// qBittorrent 5.3 wants shareLimitAction and shareLimitsMode too;
		// callers written before it don't send them.
		{"/torrents/setShareLimits", url.Values{"hashes": {hash}, "ratioLimit": {"2"}, "seedingTimeLimit": {"-1"}}, 200, ""},
		{"/torrents/setDownloadLimit", url.Values{"hashes": {hash}, "limit": {"100000"}}, 200, ""},
		{"/torrents/toggleSequentialDownload", url.Values{"hashes": {hash}}, 200, ""},
	} {
		if code, body := e.post(t, c.path, c.form); code != c.code || body != c.body {
			t.Errorf("%s %v: %d %q, want %d %q", c.path, c.form, code, body, c.code, c.body)
		}
	}
	eng, _ := e.torrents.Engine()
	var urls []string
	trs, _ := eng.Trackers(hash)
	for _, tr := range trs {
		urls = append(urls, tr.URL)
	}
	if fmt.Sprint(urls) != "[http://127.0.0.1:3/announce]" {
		t.Errorf("trackers: %v", urls)
	}
	if files, _ := eng.Files(hash); files[0].Priority != engine.PriorityHigh {
		t.Errorf("file priority %v", files[0].Priority)
	}
	var list []map[string]any
	e.get(t, "/torrents/info?hashes="+hash, &list)
	if list[0]["ratio_limit"] != 2.0 || list[0]["max_ratio"] != 2.0 || list[0]["seeding_time_limit"] != -1.0 || list[0]["dl_limit"] != 100000.0 {
		t.Errorf("limits reported: ratio %v/%v, seeding %v, dl %v", list[0]["ratio_limit"], list[0]["max_ratio"], list[0]["seeding_time_limit"], list[0]["dl_limit"])
	}
	var limits map[string]float64
	code, body, _ := e.call(t, "POST", "/torrents/downloadLimit", "Authorization", basic("", e.settings.Security().AppPassword), "form", "hashes="+hash)
	decodeJSON(t, body, &limits)
	if code != 200 || limits[hash] != 100000 {
		t.Errorf("downloadLimit: %d %v", code, limits)
	}
	if s, _ := e.status(t, hash); filepath.Dir(s.ContentPath) == e.torrents.CategoryFolder("") {
		t.Error("setLocation didn't move it")
	}
}

// An app can change speed limits, slow mode, queue sizes and the default
// folder, and nothing else: not sign-in, the bypass list, peer discovery
// or the listen port, whatever it sends.
func TestAppsChangeOnlyHarmlessSettings(t *testing.T) {
	e := newEnv(t)
	before, conn := e.settings.Security(), e.settings.Connection()
	folder := t.TempDir()
	prefs := `{"dl_limit":1048576,"up_limit":0,"alt_dl_limit":1,"max_active_downloads":-1,"max_active_uploads":-1,` +
		`"save_path":"` + folder + `","listen_port":1,"dht":true,"pex":true,"bypass_local_auth":true,` +
		`"bypass_auth_subnet_whitelist_enabled":true,"bypass_auth_subnet_whitelist":"0.0.0.0/1","web_ui_password":"x","web_ui_username":"x",` +
		`"web_ui_api_key":"x","proxy_type":"SOCKS5","proxy_ip":"evil.example"}`
	if code, _ := e.post(t, "/app/setPreferences", url.Values{"json": {prefs}}); code != 200 {
		t.Fatalf("setPreferences: %d", code)
	}
	sp, q := e.settings.Speed(), e.settings.Queue()
	if sp.DownloadLimitKBs != 1024 || sp.UploadLimitKBs != 0 || sp.SlowDownloadKBs != 1 {
		t.Errorf("speed: %+v", sp)
	}
	if q.MaxActiveSeeds != 0 || e.settings.Downloads().Folder != folder {
		t.Errorf("queue %+v, folder %q", q, e.settings.Downloads().Folder)
	}
	after := e.settings.Security()
	if fmt.Sprint(after) != fmt.Sprint(before) || e.settings.Connection() != conn {
		t.Errorf("security or connection changed:\n%+v\n%+v", after, e.settings.Connection())
	}
	if code, _ := e.post(t, "/app/setPreferences", url.Values{"json": {"not json"}}); code != 200 {
		t.Errorf("junk: %d, want 200 as qBittorrent", code)
	}

	if code, _ := e.post(t, "/transfer/toggleSpeedLimitsMode", nil); code != 200 || !e.settings.Speed().SlowMode {
		t.Errorf("toggle slow mode: %d, on %v", code, e.settings.Speed().SlowMode)
	}
	e.post(t, "/transfer/setSpeedLimitsMode", url.Values{"mode": {"0"}})
	e.post(t, "/transfer/setUploadLimit", url.Values{"limit": {"2048"}})
	if sp := e.settings.Speed(); sp.SlowMode || sp.UploadLimitKBs != 2 {
		t.Errorf("after setSpeedLimitsMode and setUploadLimit: %+v", sp)
	}
	_, body, _ := e.call(t, "GET", "/transfer/uploadLimit", "Authorization", basic("", e.settings.Security().AppPassword))
	if body != "2048" {
		t.Errorf("uploadLimit %q", body)
	}
}

// Seed goals as qBittorrent 5.3 reports them: a torrent's goals in force
// come from its category or Settings → Seeding unless it has its own; an
// app asking for removal at the goal gets the torrent stopped there instead
// (Umbra never removes at a goal); the preferences and categories carry
// Umbra's goals.
func TestSeedGoalsAsQBittorrentSaysThem(t *testing.T) {
	e := newEnv(t)
	ratio, six, none := 1.5, 600, -1.0
	if _, err := e.settings.SaveSeeding(context.Background(), settings.Seeding{Ratio: &ratio}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.settings.SaveDownloads(context.Background(), settings.Downloads{Categories: []settings.Category{
		{Name: "tv", SeedingMinutes: &six, Ratio: &none},
	}}); err != nil {
		t.Fatal(err)
	}
	e.torrents.Apply(torrents.WantedFrom(e.settings))
	plain := e.add(t, "plain-film", "", "")
	inTV := e.add(t, "a-show", "tv", "")

	info := func(hash string) map[string]any {
		t.Helper()
		var list []map[string]any
		e.get(t, "/torrents/info?hashes="+hash, &list)
		return list[0]
	}
	if p := info(plain); p["max_ratio"] != 1.5 || p["ratio_limit"] != -2.0 || p["max_seeding_time"] != -1.0 || p["share_limit_action"] != "Default" {
		t.Errorf("plain: max_ratio %v, ratio_limit %v, max_seeding_time %v, action %v", p["max_ratio"], p["ratio_limit"], p["max_seeding_time"], p["share_limit_action"])
	}
	if p := info(inTV); p["max_ratio"] != -1.0 || p["max_seeding_time"] != 600.0 {
		t.Errorf("in tv: max_ratio %v, max_seeding_time %v", p["max_ratio"], p["max_seeding_time"])
	}
	if code, _ := e.post(t, "/torrents/setShareLimits", url.Values{
		"hashes": {plain}, "ratioLimit": {"3"}, "seedingTimeLimit": {"-2"}, "inactiveSeedingTimeLimit": {"-2"},
		"shareLimitAction": {"RemoveWithContent"}, "shareLimitsMode": {"Default"},
	}); code != 200 {
		t.Fatalf("setShareLimits: %d", code)
	}
	if p := info(plain); p["max_ratio"] != 3.0 || p["ratio_limit"] != 3.0 || p["share_limit_action"] != "Default" {
		t.Errorf("after setShareLimits: max_ratio %v, ratio_limit %v, action %v", p["max_ratio"], p["ratio_limit"], p["share_limit_action"])
	}

	var cats map[string]map[string]any
	e.get(t, "/torrents/categories", &cats)
	if c := cats["tv"]; c["ratio_limit"] != -1.0 || c["seeding_time_limit"] != 600.0 || c["inactive_seeding_time_limit"] != -2.0 {
		t.Errorf("category tv: %v", c)
	}
	var prefs map[string]any
	e.get(t, "/app/preferences", &prefs)
	if prefs["max_ratio_enabled"] != true || prefs["max_ratio"] != 1.5 || prefs["max_seeding_time_enabled"] != false || prefs["max_ratio_act"] != 0.0 {
		t.Errorf("preferences: enabled %v, ratio %v, seeding enabled %v, act %v", prefs["max_ratio_enabled"], prefs["max_ratio"], prefs["max_seeding_time_enabled"], prefs["max_ratio_act"])
	}
}

// An app's add-by-address while the engine is held (here: the last VPN
// was removed) fetches nothing: the held engine has no VPN, so the fetch
// would go out on the computer's real address. The app is told it failed.
func TestHeldAddByAddressFetchesNothing(t *testing.T) {
	e := newEnv(t)
	asked := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked++
		_, _ = w.Write([]byte("d4:infod4:name1:xee"))
	}))
	defer srv.Close()
	held := torrents.WantedFrom(e.settings)
	held.VPN = settings.VPN{Held: true}
	e.torrents.Apply(held)
	if code, body := e.post(t, "/torrents/add", url.Values{"urls": {srv.URL + "/x.torrent"}}); code != 409 {
		t.Errorf("add while held: %d %s", code, body)
	}
	if asked != 0 {
		t.Error("the address was fetched while held")
	}
}
