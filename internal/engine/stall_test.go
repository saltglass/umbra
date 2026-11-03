package engine

import (
	"testing"
	"time"

	"github.com/anacrolix/torrent"
	"golang.org/x/time/rate"
)

func lastNudge(e *Engine, hash string) time.Time {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.ents[hash].lastNudge
}

// A peer that has every piece and, after at most one chunk, sends nothing
// (what a lost request looks like): the engine closes the connection after
// the wait, and the download finishes once a working seeder is around.
func TestStalledDownloadIsReconnected(t *testing.T) {
	c := makeContent(t, "Stuck.2024", contentOpts{big: 1 << 20})
	mcfg := newSeederConfig(false)
	// Connects and says it has everything, but its upload allowance is one
	// chunk, then effectively nothing.
	mcfg.UploadRateLimiter = rate.NewLimiter(rate.Limit(1e-9), 16<<10)
	mute := newSeederFrom(t, mcfg)
	mute.add(t, c)
	e, cfg := openEngine(t, &loopbackNet{}, engineOpts{cfg: func(c *Config) { c.ReconnectStalledAfter = time.Second }})
	hash, err := e.Add(AddRequest{Torrent: c.torrent})
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "the torrent to run", func() bool { return engineTorrent(e, hash)() != nil })
	tt := engineTorrent(e, hash)()
	tt.AddPeers([]torrent.PeerInfo{mute.peerInfo()})
	eventually(t, "a connection to the mute peer", func() bool { return len(tt.PeerConns()) == 1 })

	eventually(t, "the stall to be noticed", func() bool { return !lastNudge(e, hash).IsZero() })
	if st := status(t, e, hash); st.Have > 64<<10 {
		t.Fatalf("the mute peer sent more than a chunk: %+v", st)
	}
	if !isRunning(e, hash) || isStale(e, hash) {
		t.Error("the torrent was dropped instead of reconnected")
	}

	// A working seeder turns up; the download finishes.
	s := startSeeder(t, seederOpts{}, c)
	tt.AddPeers([]torrent.PeerInfo{s.peerInfo()})
	waitFor(t, e, hash, "finishing from the working seeder", 30*time.Second, func(s Status) bool { return s.Progress >= 1 })
	sameFiles(t, cfg.Folder, c)
}

// Slow but steady is not stalled, and a torrent that has no peers with
// pieces is waiting for peers, not stalled: neither is touched.
func TestSlowOrPeerlessDownloadsAreLeftAlone(t *testing.T) {
	c := makeContent(t, "Slow.2024", contentOpts{big: 4 << 20})
	s := startSeeder(t, seederOpts{}, c)
	lonely := makeContent(t, "Lonely.2024", contentOpts{})
	e, _ := openEngine(t, &loopbackNet{}, engineOpts{cfg: func(c *Config) {
		c.ReconnectStalledAfter = 2 * time.Second
		c.DownloadLimitKBs = 64
	}})
	hash, _ := e.Add(AddRequest{Torrent: c.torrent})
	alone, _ := e.Add(AddRequest{Torrent: lonely.torrent})
	feed(t, e, hash, s)
	waitFor(t, e, hash, "data arriving", 15*time.Second, func(s Status) bool { return s.Have > 0 })
	time.Sleep(5 * time.Second)
	if !lastNudge(e, hash).IsZero() {
		t.Error("a slow but steady download was reconnected")
	}
	if !lastNudge(e, alone).IsZero() {
		t.Error("a download with no peers was treated as stalled")
	}
}
