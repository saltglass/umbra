package engine

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/metainfo"
)

func TestTrackersAndPeersTabs(t *testing.T) {
	tr := startTracker(t)
	c := makeContent(t, "Details.2023", contentOpts{announce: tr.url(), big: 4 << 20})
	s := startSeeder(t, seederOpts{}, c)
	tr.set(c.hash, "", s.addr())
	e, _ := openEngine(t, &loopbackNet{}, engineOpts{cfg: func(c *Config) { c.DownloadLimitKBs = 1000 }})

	hash, err := e.Add(AddRequest{Torrent: c.torrent})
	if err != nil {
		t.Fatal(err)
	}
	unstick(t, engineTorrent(e, hash), nil)

	var trs []TrackerStatus
	eventually(t, "the tracker to answer", func() bool {
		trs, _ = e.Trackers(hash)
		return len(trs) == 1 && trs[0].State == TrackerWorking
	})
	if trs[0].URL != tr.url() || trs[0].Seeds != 7 || trs[0].LastAnnounce.IsZero() {
		t.Errorf("tracker = %+v", trs[0])
	}

	var peers []PeerStatus
	eventually(t, "the seeder to show as a peer", func() bool {
		peers, _ = e.Peers(hash)
		return len(peers) == 1 && peers[0].Progress == 1
	})
	if !strings.HasPrefix(peers[0].Addr, "127.0.0.1:") || peers[0].Incoming {
		t.Errorf("peer = %+v", peers[0])
	}
	// The seeder counts as a seed, not also as a peer (qBittorrent's
	// num_leechs is the connected peers that aren't seeds).
	eventually(t, "the seeder counted", func() bool { return status(t, e, hash).Seeds == 1 })
	if st := status(t, e, hash); st.Peers != 0 {
		t.Errorf("one seeder connected shows as %d peers", st.Peers)
	}
	// Speeds are measured between looks, so they stay near the 1000 KB/s
	// limit (anacrolix's own per-connection rates can be far off).
	for range 3 {
		time.Sleep(600 * time.Millisecond)
		if peers, _ = e.Peers(hash); len(peers) == 1 && peers[0].Down > 3*1000<<10 {
			t.Errorf("a peer's download speed of %d B/s, over a 1000 KB/s limit", peers[0].Down)
		}
	}

	// encryptedConn reads anacrolix's description of the connection; if an
	// upgrade changes its format, this fails rather than every peer quietly
	// reading as unencrypted.
	for _, pc := range engineTorrent(e, hash)().PeerConns() {
		if !strings.Contains(pc.String(), "[flags=") {
			t.Errorf("anacrolix's connection description changed: %s", pc.String())
		}
	}

	waitFor(t, e, hash, "finishing", 30*time.Second, func(s Status) bool { return s.Progress >= 1 })
	if st := status(t, e, hash); st.SwarmSeeds != 7 {
		t.Errorf("swarm seeds %d", st.SwarmSeeds)
	}
}

func TestTrackersOfAFailingTracker(t *testing.T) {
	tr := startTracker(t)
	c := makeContent(t, "Gone.2023", contentOpts{announce: tr.url()})
	tr.set(c.hash, "Unregistered torrent")
	e, _ := openEngine(t, &loopbackNet{}, engineOpts{})
	hash, err := e.Add(AddRequest{Torrent: c.torrent})
	if err != nil {
		t.Fatal(err)
	}
	if trs, _ := e.Trackers(hash); len(trs) != 1 || trs[0].State != TrackerNotContacted {
		t.Fatalf("before any announce: %+v", trs)
	}
	var trs []TrackerStatus
	eventually(t, "the failure", func() bool {
		trs, _ = e.Trackers(hash)
		return trs[0].State == TrackerError
	})
	if trs[0].Message != "Unregistered torrent" {
		t.Errorf("message %q", trs[0].Message)
	}
	if peers, err := e.Peers(hash); err != nil || len(peers) != 0 {
		t.Errorf("peers %v %v", peers, err)
	}
}

func TestPrivate(t *testing.T) {
	e, _ := openEngine(t, &loopbackNet{}, engineOpts{})
	for _, private := range []bool{true, false} {
		c := makeContent(t, fmt.Sprintf("Private.%v", private), contentOpts{private: private})
		hash, err := e.Add(AddRequest{Torrent: c.torrent, Stopped: true})
		if err != nil {
			t.Fatal(err)
		}
		if got, err := e.Private(strings.ToUpper(hash)); err != nil || got != private {
			t.Errorf("private %v: got %v, %v", private, got, err)
		}
	}
	if _, err := e.Private(strings.Repeat("0", 40)); !errors.Is(err, ErrNotFound) {
		t.Errorf("an unknown torrent: %v", err)
	}
}

func TestPeerSpeedsAreMeasuredBetweenLooks(t *testing.T) {
	var m peerMeter
	a, b := &torrent.PeerConn{}, &torrent.PeerConn{}
	t0 := time.Now()
	if d, u := m.rates(a, 100, 100, t0); d != 0 || u != 0 {
		t.Errorf("the first look: %d, %d", d, u)
	}
	if d, u := m.rates(a, 100+2<<20, 100+1<<20, t0.Add(2*time.Second)); d != 1<<20 || u != 512<<10 {
		t.Errorf("2 MB down and 1 MB up in 2 s: %d, %d", d, u)
	}
	// A look right after another keeps the last window's speeds.
	if d, u := m.rates(a, 100+3<<20, 100+3<<20, t0.Add(2100*time.Millisecond)); d != 1<<20 || u != 512<<10 {
		t.Errorf("a look 0.1 s later: %d, %d", d, u)
	}
	m.rates(b, 0, 0, t0)
	m.forgetAllBut([]*torrent.PeerConn{b})
	if _, ok := m.last[a]; ok || len(m.last) != 1 {
		t.Errorf("a closed connection is still measured: %d samples", len(m.last))
	}
}

func TestEncryptedFlags(t *testing.T) {
	for desc, want := range map[string]bool{
		`*torrent.PeerConn 0x1 [flags=Tr,E,v1 id="x", exts=, v=""]`:  true,
		`*torrent.PeerConn 0x1 [flags=I,U,e,v1 id="x", exts=, v=""]`: true,
		`*torrent.PeerConn 0x1 [flags=Tr,v1 id="E", exts=, v="e"]`:   false,
		`no flags at all`: false,
	} {
		if got := encryptedFlags(desc); got != want {
			t.Errorf("%s: %v, want %v", desc, got, want)
		}
	}
}

func TestTrackerKeyJoinsUDPForms(t *testing.T) {
	l := newTrackerLog()
	l.record("ab", "udp4://t.example:1337/announce", nil, nil)
	if _, ok := l.get("ab", "udp://t.example:1337/announce"); !ok {
		t.Error("udp4 announce not found under the udp address")
	}
}

func TestTransferTotals(t *testing.T) {
	c := makeContent(t, "Totals.2024", contentOpts{big: 1 << 20})
	s := startSeeder(t, seederOpts{}, c)
	e, _ := openEngine(t, &loopbackNet{}, engineOpts{})
	if tr := e.Transfer(); tr.SessionDown != 0 || tr.Incoming {
		t.Fatalf("fresh: %+v", tr)
	}
	hash, _ := e.Add(AddRequest{Torrent: c.torrent})
	feed(t, e, hash, s)
	waitFor(t, e, hash, "finishing", 30*time.Second, func(s Status) bool { return s.Progress >= 1 })
	if tr := e.Transfer(); tr.SessionDown < c.totalLen || tr.Port == 0 {
		t.Errorf("after a download: %+v", tr)
	}
	// A peer connecting in makes incoming connections count as working.
	leech(t, c, e.Port())
	eventually(t, "an incoming peer to be noticed", func() bool { return e.Transfer().Incoming })
}

func TestMagnet(t *testing.T) {
	e, _ := openEngine(t, &loopbackNet{}, engineOpts{})
	c := makeContent(t, "Magnet.Me.2020", contentOpts{announce: "http://127.0.0.1:1/announce"})
	hash, err := e.Add(AddRequest{Torrent: c.torrent, Stopped: true})
	if err != nil {
		t.Fatal(err)
	}
	link, err := e.Magnet(hash)
	if err != nil {
		t.Fatal(err)
	}
	m, err := metainfo.ParseMagnetUri(link)
	if err != nil {
		t.Fatalf("%q: %v", link, err)
	}
	if m.InfoHash.HexString() != hash || m.DisplayName != "Magnet.Me.2020" || len(m.Trackers) != 1 || m.Trackers[0] != "http://127.0.0.1:1/announce" {
		t.Errorf("magnet %+v", m)
	}
	if size := e.List()[0].TotalSize; size == 0 || m.Params.Get("xl") != strconv.FormatInt(size, 10) {
		t.Errorf("the size (xl) is %q, want %d", m.Params.Get("xl"), size)
	}

	// Added as a magnet and still without its details: the link it came with.
	added := "magnet:?xt=urn:btih:" + strings.Repeat("ab", 20) + "&dn=Waiting"
	h2, err := e.Add(AddRequest{Magnet: added, Stopped: true})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := e.Magnet(h2); err != nil || got != added {
		t.Errorf("a magnet without details: %q, %v", got, err)
	}
}
