package torrent

import (
	"encoding/binary"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"sync"
	"testing"
	"time"
	"weak"

	"github.com/go-quicktest/qt"

	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/internal/testutil"
	"github.com/anacrolix/torrent/metainfo"
)

// Tests for a torrent's regular (HTTP/UDP) trackers across dropping and
// re-adding it, replacing its trackers, and announcing on demand.

// announceLog is a stub HTTP tracker that records every announce and
// answers with a fixed peer list and interval, or refuses every announce.
type announceLog struct {
	mu       sync.Mutex
	events   []string // event of each announce, "" for a regular one
	interval int
	peers    []*net.TCPAddr
	refuse   bool
}

func (l *announceLog) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	l.mu.Lock()
	l.events = append(l.events, r.URL.Query().Get("event"))
	interval, peers, refuse := l.interval, l.peers, l.refuse
	l.mu.Unlock()
	if refuse {
		b, _ := bencode.Marshal(map[string]any{"failure reason": "refused by the test"})
		_, _ = w.Write(b)
		return
	}
	var compact []byte
	for _, p := range peers {
		compact = append(compact, p.IP.To4()...)
		compact = binary.BigEndian.AppendUint16(compact, uint16(p.Port))
	}
	b, _ := bencode.Marshal(map[string]any{"interval": interval, "peers": string(compact)})
	_, _ = w.Write(b)
}

func (l *announceLog) snapshot() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.events...)
}

func (l *announceLog) count() int { return len(l.snapshot()) }

func startAnnounceLog(t *testing.T, interval int, peers ...*net.TCPAddr) (*announceLog, string) {
	l := &announceLog{interval: interval, peers: peers}
	s := httptest.NewServer(l)
	t.Cleanup(s.Close)
	return l, s.URL + "/announce"
}

// dialCatcher is a TCP listener that notes every connection the client
// makes to it: proof that the client was given its address as a peer.
type dialCatcher struct {
	l     net.Listener
	mu    sync.Mutex
	dials int
}

func newDialCatcher(t *testing.T) *dialCatcher {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	qt.Assert(t, qt.IsNil(err))
	d := &dialCatcher{l: l}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			d.mu.Lock()
			d.dials++
			d.mu.Unlock()
			_ = c.Close()
		}
	}()
	return d
}

func (d *dialCatcher) addr() *net.TCPAddr { return d.l.Addr().(*net.TCPAddr) }

func (d *dialCatcher) count() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.dials
}

func trackerTestClient(t *testing.T, configure ...func(*ClientConfig)) *Client {
	cfg := TestingConfig(t)
	cfg.DisableTrackers = false
	for _, f := range configure {
		f(cfg)
	}
	cl, err := NewClient(cfg)
	qt.Assert(t, qt.IsNil(err))
	t.Cleanup(func() { cl.Close() })
	return cl
}

// greeting is a torrent the client doesn't have the data for, so it wants
// peers.
func greeting(t *testing.T, trackers ...string) *metainfo.MetaInfo {
	dir, mi := testutil.GreetingTestTorrent()
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	mi.AnnounceList = [][]string{trackers}
	return mi
}

// addWanting adds a torrent and asks for all its data, so it wants peers
// and dials those its trackers give it.
func addWanting(t *testing.T, cl *Client, mi *metainfo.MetaInfo) *Torrent {
	to, err := cl.AddTorrent(mi)
	qt.Assert(t, qt.IsNil(err))
	to.DownloadAll()
	return to
}

// mustNotPanic runs f and fails the test, saying what, if it panics.
func mustNotPanic(t *testing.T, what string, f func()) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("%s: panicked: %v", what, r)
		}
	}()
	f()
}

func eventuallyTrue(t *testing.T, within time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// A torrent dropped and added again to the same client must be given the
// peers its tracker returns. Unfixed, the dispatcher kept handing announce
// results to the first (dropped) torrent object.
func TestTrackerPeersReachTorrentReAddedAfterDrop(t *testing.T) {
	peer := newDialCatcher(t)
	log, trackerURL := startAnnounceLog(t, 1, peer.addr())
	cl := trackerTestClient(t)
	mi := greeting(t, trackerURL)

	first := addWanting(t, cl, mi)
	eventuallyTrue(t, 5*time.Second, "the first torrent to dial the tracker's peer", func() bool { return peer.count() > 0 })
	first.Drop()

	// Wait for the drop's "stopped" announce, so the next dial can only
	// come from the new torrent.
	eventuallyTrue(t, 5*time.Second, "the stopped announce", func() bool {
		ev := log.snapshot()
		return len(ev) > 0 && ev[len(ev)-1] == "stopped"
	})
	// The dispatcher reaches a dropped torrent only through a weak pointer
	// and skips "stopped" if it has been garbage collected (upstream's
	// design). Unused after Drop, the first torrent could be collected
	// before its stopped announce, now and then, under load.
	runtime.KeepAlive(first)
	before := peer.count()
	second := addWanting(t, cl, mi)
	defer second.Drop()
	eventuallyTrue(t, 10*time.Second, "the re-added torrent to dial the tracker's peer", func() bool { return peer.count() > before })
}

// Replacing a torrent's trackers stops the ones removed (one "stopped"
// announce, then nothing), keeps announcing to the ones kept, and starts the
// new ones. Unfixed, removed trackers kept being announced to, and a
// tracker removed and later added back was never announced to again.
func TestModifyTrackersStopsRemovedAndStartsNew(t *testing.T) {
	removed, removedURL := startAnnounceLog(t, 1)
	kept, keptURL := startAnnounceLog(t, 1)
	added, addedURL := startAnnounceLog(t, 1)
	cl := trackerTestClient(t)
	to := addWanting(t, cl, greeting(t, removedURL, keptURL))
	defer to.Drop()
	eventuallyTrue(t, 5*time.Second, "both first trackers to be announced to", func() bool {
		return removed.count() > 0 && kept.count() > 0
	})

	to.ModifyTrackers([][]string{{keptURL, addedURL}})
	eventuallyTrue(t, 5*time.Second, "the new tracker to be announced to", func() bool { return added.count() > 0 })
	qt.Assert(t, qt.Equals(added.snapshot()[0], "started"), qt.Commentf("a new tracker starts with a started event"))
	eventuallyTrue(t, 5*time.Second, "the removed tracker to be told stopped", func() bool {
		ev := removed.snapshot()
		return ev[len(ev)-1] == "stopped"
	})
	settled := removed.count()
	// Ask every tracker again (no tracker is asked more often than once a
	// minute otherwise): the kept one answers, the removed one is left alone.
	keptBefore := kept.count()
	to.Reannounce()
	eventuallyTrue(t, 5*time.Second, "the kept tracker to be announced to again", func() bool { return kept.count() > keptBefore })
	time.Sleep(500 * time.Millisecond)
	qt.Assert(t, qt.Equals(removed.count(), settled), qt.Commentf("the removed tracker was announced to after its stopped event"))
	for _, ev := range kept.snapshot()[1:] {
		qt.Assert(t, qt.Not(qt.Equals(ev, "started")), qt.Commentf("the kept tracker was started again"))
	}

	// Adding the removed tracker back starts it again.
	to.ModifyTrackers([][]string{{keptURL, addedURL, removedURL}})
	eventuallyTrue(t, 5*time.Second, "the re-added tracker to be announced to", func() bool { return removed.count() > settled })
	qt.Assert(t, qt.Equals(removed.snapshot()[settled], "started"))
}

// Reannounce asks every tracker now, whatever interval it asked for, with a
// regular announce (not a second "started").
func TestReannounce(t *testing.T) {
	log, trackerURL := startAnnounceLog(t, 1800)
	cl := trackerTestClient(t)
	to := addWanting(t, cl, greeting(t, trackerURL))
	defer to.Drop()
	eventuallyTrue(t, 5*time.Second, "the first announce", func() bool { return log.count() == 1 })
	time.Sleep(500 * time.Millisecond)
	qt.Assert(t, qt.Equals(log.count(), 1), qt.Commentf("announced again before the half-hour interval"))

	to.Reannounce()
	eventuallyTrue(t, 5*time.Second, "the reannounce", func() bool { return log.count() == 2 })
	qt.Assert(t, qt.Equals(log.snapshot()[1], ""), qt.Commentf("a reannounce is a regular announce"))
	// And it doesn't keep announcing: the interval applies again.
	time.Sleep(time.Second)
	qt.Assert(t, qt.Equals(log.count(), 2))
}

// Reannounce on a dropped torrent, or one without trackers, does nothing.
func TestReannounceWithNothingToDo(t *testing.T) {
	cl := trackerTestClient(t)
	to, err := cl.AddTorrent(greeting(t))
	qt.Assert(t, qt.IsNil(err))
	to.Reannounce()
	to.Drop()
	to.Reannounce()
}

// A torrent dropped and collected before its "stopped" announce is sent
// (the dispatcher holds dropped torrents only by a weak pointer) must not
// hold up the next torrent of that info hash. Unfixed, the skipped
// announce was kept as a tracker error, so the re-added torrent waited out
// the error back-off (a minute) before announcing at all. The collection
// is made certain by pointing the weak pointer at an object nothing holds.
func TestReAddAfterTheDroppedTorrentWasCollected(t *testing.T) {
	log, trackerURL := startAnnounceLog(t, 1800)
	cl := trackerTestClient(t)
	mi := greeting(t, trackerURL)
	first := addWanting(t, cl, mi)
	eventuallyTrue(t, 5*time.Second, "the first announce", func() bool { return log.count() == 1 })

	cl.lock()
	for ih := range cl.regularTrackerAnnounceDispatcher.torrentForAnnounceRequests {
		cl.regularTrackerAnnounceDispatcher.torrentForAnnounceRequests[ih] = weak.Make(&Torrent{})
	}
	cl.unlock()
	runtime.GC()
	runtime.GC()
	first.Drop()
	time.Sleep(200 * time.Millisecond) // the dispatcher skips the stopped announce

	before := log.count()
	second := addWanting(t, cl, mi)
	defer second.Drop()
	eventuallyTrue(t, 5*time.Second, "the re-added torrent's announce", func() bool { return log.count() > before })
	qt.Assert(t, qt.Equals(log.snapshot()[before], "started"), qt.Commentf("the re-added torrent starts afresh"))
}

// Dropping one torrent must not stop the client announcing for the others.
// Unfixed, the dropped torrent's finished entry kept a zero "next announce"
// time, which became the dispatcher timer's deadline, so the timer never
// fired again for an announce due later (one due at once still went out).
// No tracker is asked twice within a minute, so the announces due later
// here are retries: the other torrent's tracker refuses every announce, and
// the client retries it every 200 ms.
func TestDroppingATorrentDoesNotStallOtherAnnounces(t *testing.T) {
	gone, goneURL := startAnnounceLog(t, 1)
	stays, staysURL := startAnnounceLog(t, 1)
	stays.refuse = true
	cl := trackerTestClient(t, func(cfg *ClientConfig) {
		cfg.FailedAnnounceMinInterval = 200 * time.Millisecond
		cfg.FailedAnnounceMaxInterval = 200 * time.Millisecond
	})
	dropped := addWanting(t, cl, greeting(t, goneURL))
	// A second torrent of different content, on another tracker.
	other := otherTorrent(t, "a different greeting, long enough to be its own torrent")
	other.AnnounceList = [][]string{{staysURL}}
	kept := addWanting(t, cl, other)
	defer kept.Drop()
	eventuallyTrue(t, 5*time.Second, "both trackers announced to, the refusing one again", func() bool {
		return gone.count() > 0 && stays.count() > 1
	})

	dropped.Drop()
	eventuallyTrue(t, 5*time.Second, "the dropped torrent's stopped", func() bool {
		ev := gone.snapshot()
		return ev[len(ev)-1] == "stopped"
	})
	runtime.KeepAlive(dropped) // see TestTrackerPeersReachTorrentReAddedAfterDrop
	before := stays.count()
	eventuallyTrue(t, 5*time.Second, "the refusing tracker to be retried after the drop", func() bool {
		return stays.count() > before+2
	})
}

// otherTorrent is a one-file torrent of content, whose data the client
// doesn't have.
func otherTorrent(t *testing.T, content string) *metainfo.MetaInfo {
	dir := t.TempDir()
	p := dir + "/other.txt"
	qt.Assert(t, qt.IsNil(os.WriteFile(p, []byte(content), 0o600)))
	info := metainfo.Info{PieceLength: 16 << 10}
	qt.Assert(t, qt.IsNil(info.BuildFromFilePath(p)))
	mi := &metainfo.MetaInfo{}
	var err error
	mi.InfoBytes, err = bencode.Marshal(info)
	qt.Assert(t, qt.IsNil(err))
	return mi
}

// A piece check that finishes after its torrent was dropped (the client
// closing while a piece is hashed) updates the torrent's announcing once
// more. By then forgetIfIdle may have forgotten its entries (the
// "stopped" announce has gone), and that update must not expect them:
// it panicked, taking down the whole process (found by Umbra's
// TestVPNKillSwitch, one run in about a hundred).
func TestALatePieceCheckOfADroppedTorrentDoesNotPanic(t *testing.T) {
	gone, goneURL := startAnnounceLog(t, 1)
	cl := trackerTestClient(t)
	dropped := addWanting(t, cl, greeting(t, goneURL))
	eventuallyTrue(t, 5*time.Second, "the tracker announced to", func() bool { return gone.count() > 0 })

	dropped.Drop()
	eventuallyTrue(t, 5*time.Second, "the dropped torrent's stopped", func() bool {
		ev := gone.snapshot()
		return ev[len(ev)-1] == "stopped"
	})
	// What the late piece hasher does when it lets go of the client's lock.
	mustNotPanic(t, "a late announce update for the dropped torrent", func() {
		cl.lock()
		dropped.deferUpdateRegularTrackerAnnouncing()
		cl.unlock()
	})
	runtime.KeepAlive(dropped)
}
