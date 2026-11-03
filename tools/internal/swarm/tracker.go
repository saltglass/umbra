// Package swarm is a small, self-contained BitTorrent swarm for
// development: an HTTP tracker, seeders, and made-up torrents whose
// contents are all zeros. `just demo` runs one on 127.0.0.1; the dev stack
// (`just dev-stack`) runs one on a Docker network with no route out.
//
// Nothing here uses the DHT, peer exchange, local discovery, port mapping
// or any tracker but the one given, so it reaches no one outside.
package swarm

import (
	"encoding/binary"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
)

// Tracker is a small HTTP tracker. It answers each torrent with the
// seeders that have it plus whoever announced it lately (the client under
// test), refuses the ones it is told to, and learns nothing else.
type Tracker struct {
	mu sync.Mutex
	// seeders and refused are set up front; announced is learned.
	seeders   map[metainfo.Hash][]string
	refused   map[metainfo.Hash]string
	announced map[metainfo.Hash]map[string]time.Time
}

// NewTracker returns a tracker that knows no torrents yet.
func NewTracker() *Tracker {
	return &Tracker{
		seeders:   map[metainfo.Hash][]string{},
		refused:   map[metainfo.Hash]string{},
		announced: map[metainfo.Hash]map[string]time.Time{},
	}
}

// Seed tells the tracker that the seeder at addr (host:port) has h.
func (tr *Tracker) Seed(h metainfo.Hash, addr string) {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	tr.seeders[h] = append(tr.seeders[h], addr)
}

// Refuse makes the tracker answer h with a failure: reason, such as
// "Unregistered torrent".
func (tr *Tracker) Refuse(h metainfo.Hash, reason string) {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	tr.refused[h] = reason
}

// ServeHTTP answers an announce, on any path.
func (tr *Tracker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var h metainfo.Hash
	if copy(h[:], q.Get("info_hash")) != len(h) {
		http.Error(w, "bad info_hash", http.StatusBadRequest)
		return
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	self := net.JoinHostPort(host, q.Get("port"))

	tr.mu.Lock()
	reason := tr.refused[h]
	peers := append([]string(nil), tr.seeders[h]...)
	seeds := len(peers)
	if reason == "" && q.Get("event") != "stopped" {
		if tr.announced[h] == nil {
			tr.announced[h] = map[string]time.Time{}
		}
		tr.announced[h][self] = time.Now()
	}
	for addr, at := range tr.announced[h] {
		switch {
		case time.Since(at) > 5*time.Minute:
			delete(tr.announced[h], addr)
		case addr != self:
			peers = append(peers, addr)
		}
	}
	tr.mu.Unlock()

	// Built by hand: a "failure reason" key, even empty, is a failure to
	// libtorrent (qBittorrent), so it's there only when there is one.
	resp := map[string]any{"failure reason": reason}
	if reason == "" {
		var compact []byte
		for _, p := range peers {
			ap, err := netip.ParseAddrPort(p)
			if err != nil || !ap.Addr().Is4() {
				continue
			}
			ip := ap.Addr().As4()
			compact = append(compact, ip[:]...)
			compact = binary.BigEndian.AppendUint16(compact, ap.Port())
		}
		resp = map[string]any{"interval": 60, "complete": seeds, "incomplete": 0, "peers": compact}
	}
	b, err := bencode.Marshal(resp)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	_, _ = w.Write(b)
}
