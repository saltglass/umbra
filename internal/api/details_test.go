package api

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"

	"github.com/saltglass/umbra/internal/engine"
)

// makeFolderTorrent builds a private .torrent of two made-up files in a
// folder, announcing to a tracker on loopback that nothing answers (the
// tests add it paused, so it is never asked).
func makeFolderTorrent(t *testing.T) (file []byte, hash string) {
	t.Helper()
	priv := true
	pl := int64(16 << 10)
	files := []metainfo.FileInfo{{Path: []string{"a.bin"}, Length: 3 * pl}, {Path: []string{"sub", "b.bin"}, Length: pl / 2}}
	info := metainfo.Info{Name: "made-up-folder", PieceLength: pl, Private: &priv, Files: files}
	info.Pieces = bytes.Repeat([]byte{1}, 20*4) // 4 pieces; never checked
	mi := metainfo.MetaInfo{InfoBytes: bencode.MustMarshal(info), Announce: "http://127.0.0.1:1/announce"}
	var buf bytes.Buffer
	if err := mi.Write(&buf); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes(), mi.HashInfoBytes().HexString()
}

func TestTorrentDetails(t *testing.T) {
	e := newEnv(t)
	e.do(t, "POST", "/auth/setup", `{"username":"dan","password":"a-good-password"}`, nil)
	file, hash := makeFolderTorrent(t)
	if c := e.do(t, "POST", "/torrents", addBody(t, file, ""), nil); c != 200 {
		t.Fatalf("add: %d", c)
	}

	// The row, by its hash in either case.
	var row map[string]any
	if c := e.do(t, "GET", "/torrents/"+strings.ToUpper(hash), "", &row); c != 200 || row["hash"] != hash || row["name"] != "made-up-folder" {
		t.Errorf("get: %d %v", c, row)
	}

	var files struct {
		Files []struct {
			Index    int    `json:"index"`
			Path     string `json:"path"`
			Size     int64  `json:"size"`
			Done     int64  `json:"done"`
			Priority string `json:"priority"`
		} `json:"files"`
	}
	if c := e.do(t, "GET", "/torrents/"+hash+"/files", "", &files); c != 200 || len(files.Files) != 2 {
		t.Fatalf("files: %d %+v", c, files)
	}
	if f := files.Files[1]; f.Index != 1 || f.Path != "made-up-folder/sub/b.bin" || f.Size != 8<<10 || f.Done != 0 || f.Priority != "normal" {
		t.Errorf("second file = %+v", f)
	}

	var trackers struct {
		Trackers []map[string]any `json:"trackers"`
		DHT      bool             `json:"dht"`
		PEX      bool             `json:"pex"`
	}
	if c := e.do(t, "GET", "/torrents/"+hash+"/trackers", "", &trackers); c != 200 || len(trackers.Trackers) != 1 {
		t.Fatalf("trackers: %d %+v", c, trackers)
	}
	if tr := trackers.Trackers[0]; tr["url"] != "http://127.0.0.1:1/announce" || tr["state"] != "notContacted" || tr["tier"] != 0.0 || tr["seeds"] != nil {
		t.Errorf("tracker = %v", tr)
	}
	if trackers.DHT || trackers.PEX {
		t.Error("a private torrent is said to use the DHT or peer exchange")
	}

	// A paused torrent has no peers: an empty list, not null.
	var peers map[string]any
	if c := e.do(t, "GET", "/torrents/"+hash+"/peers", "", &peers); c != 200 {
		t.Errorf("peers: %d", c)
	}
	if list, ok := peers["peers"].([]any); !ok || len(list) != 0 {
		t.Errorf("peers = %v", peers)
	}

	missing := strings.Repeat("0", 40)
	for _, path := range []string{"", "/trackers", "/peers", "/files"} {
		var er map[string]any
		if c := e.do(t, "GET", "/torrents/"+missing+path, "", &er); c != 404 || !strings.Contains(er["message"].(string), "no torrent with that hash") {
			t.Errorf("unknown torrent %q: %d %v", path, c, er)
		}
	}
}

// Private torrents never use the DHT or peer exchange, whatever the
// settings say; public ones follow them.
func TestOtherSourcesFollowThePrivateFlag(t *testing.T) {
	on := engine.Config{DHT: true, PEX: true}
	if dht, pex := otherSources(on, true); dht || pex {
		t.Error("a private torrent uses the DHT or peer exchange")
	}
	if dht, pex := otherSources(on, false); !dht || !pex {
		t.Error("a public torrent with both on uses neither")
	}
	if dht, pex := otherSources(engine.Config{PEX: true}, false); dht || !pex {
		t.Errorf("DHT off, PEX on: dht %v, pex %v", dht, pex)
	}
}

// "Copy magnet link" and "Export .torrent".
func TestMagnetAndExport(t *testing.T) {
	e := newEnv(t)
	e.do(t, "POST", "/auth/setup", `{"username":"dan","password":"a-good-password"}`, nil)
	file, hash := makeFolderTorrent(t)
	if c := e.do(t, "POST", "/torrents", addBody(t, file, ""), nil); c != 200 {
		t.Fatalf("add: %d", c)
	}
	var m map[string]string
	if c := e.do(t, "GET", "/torrents/"+hash+"/magnet", "", &m); c != 200 || !strings.HasPrefix(m["magnet"], "magnet:?") || !strings.Contains(m["magnet"], hash) || !strings.Contains(m["magnet"], "dn=made-up-folder") {
		t.Errorf("magnet: %d %v", c, m)
	}

	resp, err := e.browser.Get(e.srv.URL + "/api/v1/torrents/" + hash + "/file")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "application/x-bittorrent" || resp.Header.Get("Content-Disposition") != `attachment; filename=made-up-folder.torrent` {
		t.Errorf("export: %d %v", resp.StatusCode, resp.Header)
	}
	if mi, err := metainfo.Load(bytes.NewReader(body)); err != nil || mi.HashInfoBytes().HexString() != hash {
		t.Errorf("the exported file isn't the torrent: %v", err)
	}

	// A magnet link still fetching its details has no .torrent yet.
	waiting := strings.Repeat("cd", 20)
	if c := e.do(t, "POST", "/torrents", `{"magnet":"magnet:?xt=urn:btih:`+waiting+`","paused":true}`, nil); c != 200 {
		t.Fatalf("add a magnet: %d", c)
	}
	var er map[string]any
	if c := e.do(t, "GET", "/torrents/"+waiting+"/file", "", &er); c != 409 || !strings.Contains(er["message"].(string), "Copy its magnet link") {
		t.Errorf("export without details: %d %v", c, er)
	}
	if c := e.do(t, "GET", "/torrents/"+waiting+"/magnet", "", &m); c != 200 || !strings.Contains(m["magnet"], waiting) {
		t.Errorf("magnet without details: %d %v", c, m)
	}
}
