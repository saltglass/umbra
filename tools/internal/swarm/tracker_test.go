package swarm

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
)

// libtorrent (qBittorrent) takes any "failure reason" key, even an empty
// one, as a failure, so a working answer must not have one.
func TestTrackerAnswersWithoutAFailureUnlessRefused(t *testing.T) {
	tr := NewTracker()
	ok, refused := metainfo.Hash{1}, metainfo.Hash{2}
	tr.Seed(ok, "10.0.0.5:6881")
	tr.Refuse(refused, "Unregistered torrent")
	announce := func(h metainfo.Hash) map[string]any {
		q := url.Values{"info_hash": {string(h[:])}, "port": {"7000"}}
		r := httptest.NewRequest(http.MethodGet, "/a/announce?"+q.Encode(), nil)
		w := httptest.NewRecorder()
		tr.ServeHTTP(w, r)
		var out map[string]any
		if err := bencode.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	got := announce(ok)
	if _, has := got["failure reason"]; has {
		t.Fatalf("a working answer has a failure reason: %v", got)
	}
	if peers, _ := got["peers"].(string); peers != "\x0a\x00\x00\x05\x1a\xe1" {
		t.Fatalf("peers = %q, want the seeder 10.0.0.5:6881 in compact form", peers)
	}
	if got := announce(refused); got["failure reason"] != "Unregistered torrent" {
		t.Fatalf("a refused torrent got %v", got)
	}
}
