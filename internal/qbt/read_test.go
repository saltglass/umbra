package qbt

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"

	"github.com/saltglass/umbra/internal/engine"
	"github.com/saltglass/umbra/internal/settings"
	"github.com/saltglass/umbra/internal/torrents"
)

// tinyTorrent is a made-up one-file torrent called name.
func tinyTorrent(t *testing.T, name string) ([]byte, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, bytes.Repeat([]byte(name), 100), 0o600); err != nil {
		t.Fatal(err)
	}
	info := metainfo.Info{PieceLength: 16 << 10}
	if err := info.BuildFromFilePath(path); err != nil {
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

// add adds a stopped made-up torrent, in a category and with tags.
func (e *env) add(t *testing.T, name, category string, tags ...string) string {
	t.Helper()
	if category != "" && !e.torrents.HasCategory(category) {
		d := e.settings.Downloads()
		d.Categories = append(d.Categories, settings.Category{Name: category})
		if _, err := e.settings.SaveDownloads(context.Background(), d); err != nil {
			t.Fatal(err)
		}
	}
	file, hash := tinyTorrent(t, name)
	if _, _, err := e.torrents.Add(torrents.AddRequest{Torrent: file, Category: category, Tags: tags, Stopped: true}); err != nil {
		t.Fatal(err)
	}
	return hash
}

// get asks with the app password and decodes the JSON answer.
func (e *env) get(t *testing.T, path string, out any) {
	t.Helper()
	code, body, _ := e.call(t, "GET", path, "Authorization", basic("", e.settings.Security().AppPassword))
	if code != 200 {
		t.Fatalf("%s: %d %s", path, code, body)
	}
	decodeJSON(t, body, out)
}

func names(list []map[string]any) []string {
	out := []string{}
	for _, t := range list {
		out = append(out, t["name"].(string))
	}
	return out
}

// torrents/info's filters work as qBittorrent's: a category of "" is
// "no category", a missing one is "any"; the same for tags; hashes are
// "|"-separated; sort, reverse, limit and offset page the list.
func TestInfoFilters(t *testing.T) {
	e := newEnv(t)
	a := e.add(t, "b-film", "radarr")
	e.add(t, "a-show", "sonarr", "cross-seed")
	c := e.add(t, "c-loose", "")
	for path, want := range map[string]string{
		"/torrents/info":                                    "[b-film a-show c-loose]",
		"/torrents/info?category=radarr":                    "[b-film]",
		"/torrents/info?category=":                          "[c-loose]",
		"/torrents/info?tag=cross-seed":                     "[a-show]",
		"/torrents/info?tag=":                               "[b-film c-loose]",
		"/torrents/info?hashes=" + a + "%7C" + c:            "[b-film c-loose]",
		"/torrents/info?hashes=all":                         "[b-film a-show c-loose]",
		"/torrents/info?filter=stopped":                     "[b-film a-show c-loose]",
		"/torrents/info?filter=paused":                      "[b-film a-show c-loose]",
		"/torrents/info?filter=seeding":                     "[]",
		"/torrents/info?filter=downloading":                 "[b-film a-show c-loose]",
		"/torrents/info?sort=name":                          "[a-show b-film c-loose]",
		"/torrents/info?sort=name&reverse=true":             "[c-loose b-film a-show]",
		"/torrents/info?sort=name&limit=2&offset=1":         "[b-film c-loose]",
		"/torrents/info?sort=name&offset=-1":                "[c-loose]",
		"/torrents/info?sort=no_such_field":                 "[b-film a-show c-loose]",
		"/torrents/info?category=radarr&filter=downloading": "[b-film]",
	} {
		var list []map[string]any
		e.get(t, path, &list)
		if got := fmt.Sprint(names(list)); got != want {
			t.Errorf("%s: %s, want %s", path, got, want)
		}
	}
	var list []map[string]any
	e.get(t, "/torrents/info?hashes="+a, &list)
	if len(list) != 1 || list[0]["state"] != "stoppedDL" || list[0]["tags"] != "" || list[0]["category"] != "radarr" {
		t.Errorf("one torrent: %v", list)
	}
}

// sync/maindata: everything first, then only what changed since the rid
// the caller had, then everything again for a rid Umbra doesn't know.
func TestMaindataSendsOnlyWhatChanged(t *testing.T) {
	e := newEnv(t)
	a := e.add(t, "a-film", "radarr")
	b := e.add(t, "b-film", "radarr")

	var full map[string]any
	e.get(t, "/sync/maindata?rid=0", &full)
	if full["full_update"] != true || len(full["torrents"].(map[string]any)) != 2 || full["server_state"] == nil {
		t.Fatalf("full update: %v", full)
	}
	rid := full["rid"].(float64)

	var same map[string]any
	e.get(t, fmt.Sprintf("/sync/maindata?rid=%.0f", rid), &same)
	// The disk's free space may change meanwhile (other tests write files),
	// and sending that is right; nothing else may come.
	if ss, ok := same["server_state"].(map[string]any); ok && len(ss) == 1 && ss["free_space_on_disk"] != nil {
		delete(same, "server_state")
		rid, _ = same["rid"].(float64)
	}
	if len(same) != 1 || same["rid"] != rid {
		t.Errorf("nothing changed: %v, want only the same rid", same)
	}

	eng, _ := e.torrents.Engine()
	if err := eng.SetTags([]string{a}, []string{"cross-seed"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := eng.Remove([]string{b}, false); err != nil {
		t.Fatal(err)
	}
	var d map[string]any
	e.get(t, fmt.Sprintf("/sync/maindata?rid=%.0f", rid), &d)
	ts, _ := d["torrents"].(map[string]any)
	if d["full_update"] != nil || d["rid"].(float64) <= rid {
		t.Errorf("delta: %v", d)
	}
	if fields, _ := ts[a].(map[string]any); len(fields) != 1 || fields["tags"] != "cross-seed" {
		t.Errorf("changed torrent: %v, want only its tags", ts[a])
	}
	if fmt.Sprint(d["torrents_removed"]) != "["+b+"]" || fmt.Sprint(d["tags"]) != "[cross-seed]" {
		t.Errorf("removed %v, tags %v", d["torrents_removed"], d["tags"])
	}

	var again map[string]any
	e.get(t, "/sync/maindata?rid=987654", &again)
	if again["full_update"] != true || len(again["torrents"].(map[string]any)) != 1 {
		t.Errorf("unknown rid: %v, want everything", again["full_update"])
	}
}

// The other reads: a missing hash is qBittorrent's 400, an unknown one
// its 404; preferences carry Umbra's settings over qBittorrent's defaults.
func TestOtherReads(t *testing.T) {
	e := newEnv(t)
	hash := e.add(t, "a-film", "radarr", "x")
	app := basic("", e.settings.Security().AppPassword)
	for path, want := range map[string]int{
		"/torrents/properties": 400,
		"/torrents/properties?hash=0000000000000000000000000000000000000000": 404,
		"/torrents/trackers?hash=0000000000000000000000000000000000000000":   404,
		"/torrents/files?hash=nope":                                          404,
		"/torrents/properties?hash=" + hash:                                  200,
		"/torrents/properties?hash=" + string(bytes.ToUpper([]byte(hash))):   200,
	} {
		if code, body, _ := e.call(t, "GET", path, "Authorization", app); code != want {
			t.Errorf("%s: %d %q, want %d", path, code, body, want)
		}
	}

	var files []map[string]any
	e.get(t, "/torrents/files?hash="+hash, &files)
	if len(files) != 1 || files[0]["name"] != "a-film" || files[0]["priority"] != 1.0 {
		t.Errorf("files: %v", files)
	}
	// The first file always says whether the torrent is seeding, false too,
	// as qBittorrent 5.3 does (asked by hand in the dev stack, 2026-11-25).
	if seed, ok := files[0]["is_seed"]; !ok || seed != false {
		t.Errorf("first file's is_seed: %v (given %v), want false", seed, ok)
	}
	var tags []string
	e.get(t, "/torrents/tags", &tags)
	var cats map[string]map[string]any
	e.get(t, "/torrents/categories", &cats)
	if fmt.Sprint(tags) != "[x]" || cats["radarr"]["name"] != "radarr" {
		t.Errorf("tags %v, categories %v", tags, cats)
	}

	sp := e.settings.Speed()
	sp.DownloadLimitKBs = 500
	if _, err := e.settings.SaveSpeed(context.Background(), sp); err != nil {
		t.Fatal(err)
	}
	var prefs map[string]any
	e.get(t, "/app/preferences", &prefs)
	var defaults map[string]any
	_ = json.Unmarshal(defaultPreferences, &defaults)
	if len(prefs) != len(defaults) || len(prefs) != 241 {
		t.Errorf("%d preferences, want qBittorrent's 241", len(prefs))
	}
	if prefs["dl_limit"] != float64(500<<10) || prefs["save_path"] != e.torrents.CategoryFolder("") || prefs["web_ui_api_key"] != "" {
		t.Errorf("dl_limit %v, save_path %v, api key %q", prefs["dl_limit"], prefs["save_path"], prefs["web_ui_api_key"])
	}
}

// Umbra's states in qBittorrent's words, finished or not.
func TestStates(t *testing.T) {
	for _, c := range []struct {
		state  torrents.State
		engine engine.State
		left   int64
		force  bool
		want   string
	}{
		{torrents.StateError, engine.StateError, 1, false, "error"},
		{torrents.StateMissingFiles, engine.StateMissingFiles, 0, false, "missingFiles"},
		{torrents.StateChecking, engine.StateChecking, 1, false, "checkingDL"},
		{torrents.StateChecking, engine.StateChecking, 0, false, "checkingUP"},
		{torrents.StateMoving, engine.StateMoving, 0, false, "moving"},
		{torrents.StatePaused, engine.StatePaused, 1, false, "stoppedDL"},
		{torrents.StatePaused, engine.StateSeedingPaused, 0, false, "stoppedUP"},
		{torrents.StateWaitingForVPN, engine.StateDownloading, 1, false, "stalledDL"},
		{torrents.StateWaitingForVPN, engine.StateSeeding, 0, false, "stalledUP"},
		{torrents.StateFetchingDetails, engine.StateMetadata, 0, false, "metaDL"},
		{torrents.StateFetchingDetails, engine.StateMetadata, 0, true, "forcedMetaDL"},
		{torrents.StateQueued, engine.StateQueued, 1, false, "queuedDL"},
		// Waiting for disk space is queued, force-started or not.
		{torrents.StateWaitingForSpace, engine.StateQueued, 1, false, "queuedDL"},
		{torrents.StateWaitingForSpace, engine.StateQueued, 1, true, "queuedDL"},
		{torrents.StateSeeding, engine.StateSeeding, 0, false, "uploading"},
		{torrents.StateSeeding, engine.StateSeedingStalled, 0, false, "stalledUP"},
		{torrents.StateSeeding, engine.StateSeeding, 0, true, "forcedUP"},
		{torrents.StateDownloading, engine.StateDownloading, 1, false, "downloading"},
		{torrents.StateDownloading, engine.StateStalled, 1, false, "stalledDL"},
		{torrents.StateDownloading, engine.StateDownloading, 1, true, "forcedDL"},
		// A torrent its trackers dropped keeps its state, as in qBittorrent.
		{torrents.StateUnregistered, engine.StateStalled, 1, false, "stalledDL"},
	} {
		row := torrents.Row{Status: engine.Status{State: c.engine, Left: c.left, Force: c.force}, State: c.state}
		if got := stateOf(row); got != c.want {
			t.Errorf("%s/%s left %d force %v: %s, want %s", c.state, c.engine, c.left, c.force, got, c.want)
		}
	}
}

// sync/maindata compares every torrent's fields each time a caller asks,
// and callers ask every second or two. With 2,000 torrents, telling what
// changed must stay quick: this guards against it growing quadratic.
// (Measured with 2,000 real torrents in an engine: the whole answer in
// about 70 ms, only what changed in about 10 ms.)
func TestMaindataWith2000Torrents(t *testing.T) {
	before, now := &view{torrents: map[string]torrent{}}, &view{torrents: map[string]torrent{}}
	for i := range 2000 {
		hash := fmt.Sprintf("%040x", i)
		tr := torrent{Hash: hash, Name: fmt.Sprintf("Made.Up.%04d", i), State: "uploading", Tags: "a, b", Size: int64(i) << 20}
		before.torrents[hash] = tr
		if i%10 == 0 {
			tr.Upspeed = 1000 // a tenth of them changed
		}
		now.torrents[hash] = tr
	}
	start := time.Now()
	for range 10 {
		if sameView(before, now) {
			t.Fatal("views differ, sameView says not")
		}
		d := delta(before, now)
		if n := len(d["torrents"].(map[string]map[string]any)); n != 200 {
			t.Fatalf("%d torrents in the delta, want 200", n)
		}
		_ = fullUpdate(now)
	}
	if per := time.Since(start) / 10; per > 250*time.Millisecond {
		t.Errorf("comparing 2,000 torrents took %v a time, want well under a second", per)
	}
}

// A finished torrent has every piece, the shorter last one included.
func TestPiecesHave(t *testing.T) {
	const piece = 256 << 10
	for _, c := range []struct {
		have   int64
		pieces int
		want   int64
	}{
		{0, 24, 0},
		{piece, 24, 1},               // the first piece
		{23 * piece, 24, 23},         // all but the last
		{23*piece + 113_890, 24, 24}, // and the last, shorter one: finished
		{24 * piece, 24, 24},         // a last piece of full size
		{30 * piece, 24, 24},         // never more than there are
	} {
		if got := piecesHave(c.have, piece, c.pieces); got != c.want {
			t.Errorf("piecesHave(%d bytes, %d pieces) = %d, want %d", c.have, c.pieces, got, c.want)
		}
	}
	if got := piecesHave(100, 0, 0); got != 0 {
		t.Errorf("with no piece size: %d", got)
	}
}

// Behind a VPN, apps are told the port the VPN forwards as listen_port
// (0 with none): the peer port in Settings → Connection isn't used there.
func TestListenPortBehindAVPNIsTheForwardedOne(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	var prefs map[string]any
	e.get(t, "/app/preferences", &prefs)
	if prefs["listen_port"] != float64(e.settings.Connection().ListenPort) {
		t.Errorf("without a VPN: %v", prefs["listen_port"])
	}
	// A made-up config whose server is a closed port on this machine:
	// WireGuard's handshakes go nowhere else.
	conf := "[Interface]\nPrivateKey = yAnz5TF+lXXJte14tji3zlMNq+hd2rYUIgJBgB3fBmk=\nAddress = 10.2.0.2/32\n\n" +
		"[Peer]\nPublicKey = xTIBA5rboUvnH4htodjb6e697QjLERt1NAB4mZqp8Dg=\nEndpoint = 127.0.0.1:1\nAllowedIPs = 0.0.0.0/0\n"
	vpn, err := e.settings.AddVPN(ctx, "", conf, 0)
	if err != nil {
		t.Fatal(err)
	}
	e.get(t, "/app/preferences", &prefs)
	if prefs["listen_port"] != float64(0) {
		t.Errorf("behind a VPN with no forwarded port: %v", prefs["listen_port"])
	}
	if err := e.settings.EditVPN(ctx, vpn.ID, settings.VPNChange{ForwardedPort: new(41234)}); err != nil {
		t.Fatal(err)
	}
	e.get(t, "/app/preferences", &prefs)
	if prefs["listen_port"] != float64(41234) {
		t.Errorf("behind a VPN forwarding 41234: %v", prefs["listen_port"])
	}
	// Another saved VPN put in use: its own port (M9).
	other, err := e.settings.AddVPN(ctx, "Other", conf, 50000)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.settings.UseVPN(ctx, other.ID); err != nil {
		t.Fatal(err)
	}
	e.get(t, "/app/preferences", &prefs)
	if prefs["listen_port"] != float64(50000) {
		t.Errorf("behind the other VPN, forwarding 50000: %v", prefs["listen_port"])
	}
}
