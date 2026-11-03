package engine

import (
	"math"
	"slices"
	"testing"
	"time"
)

var inf = math.Inf(1)

// How a limit is shared out, one beat at a time (share.go).
func TestShareOut(t *testing.T) {
	for _, c := range []struct {
		name   string
		global float64
		claims []claim // en is unused here
		want   []float64
	}{
		{"no global limit: each its own cap", inf,
			[]claim{{own: inf}, {own: 300}}, []float64{inf, 300}},
		{"new torrents: even parts", 900,
			[]claim{{own: inf, had: inf}, {own: inf, had: inf}, {own: inf, had: inf}}, []float64{300, 300, 300}},
		{"one using little: it gets a bit more than it used, the other the rest", 1000,
			[]claim{{own: inf, used: 100, had: 500, spare: true}, {own: inf, used: 500, had: 500}}, []float64{150, 850}},
		{"never less than a quarter of an even part", 1000,
			[]claim{{own: inf, used: 0, had: 500, spare: true}, {own: inf, used: 500, had: 500}}, []float64{125, 875}},
		{"an own cap below its part: the other gets the rest", 1000,
			[]claim{{own: 100, used: 100, had: 100}, {own: inf, used: 900, had: 900}}, []float64{100, 900}},
		{"everyone using little: what's left is spread out", 1000,
			[]claim{{own: inf, used: 100, had: 500, spare: true}, {own: inf, used: 100, had: 500, spare: true}}, []float64{500, 500}},
		{"used little but in debt: still wants more", 1000,
			[]claim{{own: inf, used: 0, had: 500}, {own: inf, used: 500, had: 500}}, []float64{500, 500}},
		{"spread out, within own caps", 1000,
			[]claim{{own: 200, used: 10, had: 200, spare: true}, {own: inf, used: 10, had: 800, spare: true}}, []float64{200, 800}},
	} {
		got := shareOut(c.global, c.claims)
		for i, w := range c.want {
			if math.Abs(got[i].had-w) > 0.01 && !(math.IsInf(w, 1) && math.IsInf(got[i].had, 1)) {
				t.Errorf("%s: claim %d gets %v, want %v", c.name, i, got[i].had, w)
			}
		}
		if !math.IsInf(c.global, 1) {
			sum := 0.0
			for _, g := range got {
				sum += g.had
			}
			if sum > c.global+0.01 {
				t.Errorf("%s: %v shared out of %v", c.name, sum, c.global)
			}
		}
	}
}

// Under one download limit, three torrents downloading at once each get a
// fair part: none is left crawling while another takes the limit (the
// bug inherited from Reelkeeper's engine, found in M1).
//
// Judged over windows of a second and a half in which all three are
// connected and receiving: now and then a loopback connection stalls for
// seconds whatever the limits, open with nothing arriving (see unstick).
// Getting nothing at all can't be the sharing's doing (a torrent always
// keeps a quarter of an even part, and is never in debt for more than a
// quarter of a second), so such windows don't count. Most of the others
// must be fair.
func TestTorrentsShareTheDownloadLimit(t *testing.T) {
	var cs []*content
	for _, name := range []string{"Share.A.2020", "Share.B.2020", "Share.C.2020"} {
		cs = append(cs, makeContent(t, name, contentOpts{big: 5 << 20}))
	}
	s := startSeeder(t, seederOpts{}, cs...)
	e, _ := openEngine(t, &loopbackNet{}, engineOpts{cfg: func(c *Config) {
		c.DownloadLimitKBs = 900
		c.MaxActiveDownloads = 3
	}})
	var hashes []string
	for _, c := range cs {
		hash, err := e.Add(AddRequest{Torrent: c.torrent, Category: cat})
		if err != nil {
			t.Fatal(err)
		}
		hashes = append(hashes, hash)
		feed(t, e, hash, s)
	}
	// About 15 MB at 900 KB/s: some seventeen seconds.
	// The bytes each has received (exact, where Have grows a piece at a
	// time), and whether all three are connected and unfinished.
	look := func() (got []int64, connected bool) {
		connected = true
		for _, h := range hashes {
			tt := engineTorrent(e, h)()
			if tt == nil {
				return nil, false
			}
			st := tt.Stats()
			got = append(got, st.BytesReadUsefulData.Int64())
			connected = connected && len(tt.PeerConns()) > 0 && tt.BytesMissing() > 0
		}
		return got, connected
	}
	fair, unfair := 0, 0
	before, ok := look()
	for deadline := time.Now().Add(40 * time.Second); time.Now().Before(deadline); {
		time.Sleep(1500 * time.Millisecond)
		after, okNow := look()
		if ok && okNow {
			var got []int64
			for i := range after {
				got = append(got, after[i]-before[i])
			}
			if slices.Min(got) == 0 {
				t.Logf("a stalled window: %v bytes", got)
			} else if float64(slices.Min(got)) >= 0.5*float64(slices.Max(got)) {
				fair++
			} else {
				unfair++
				t.Logf("an unfair window: %v bytes", got)
			}
		}
		before, ok = after, okNow
		if !slices.ContainsFunc(hashes, func(h string) bool { return status(t, e, h).Progress < 1 }) {
			break
		}
	}
	if fair+unfair < 2 {
		t.Fatalf("only %d windows with all three connected", fair+unfair)
	}
	if unfair > fair/2 {
		t.Errorf("%d of %d windows were unfair", unfair, fair+unfair)
	}
	t.Logf("%d fair windows, %d unfair", fair, unfair)
}

// A torrent's own limit holds it back with no global limit. (That a torrent
// without one isn't slowed is the anacrolix patch's own test,
// TestTorrentDownloadRateLimiter.)
func TestATorrentsOwnDownloadLimit(t *testing.T) {
	c := makeContent(t, "Own.Slow.2020", contentOpts{big: 2 << 20})
	s := startSeeder(t, seederOpts{}, c)
	e, _ := openEngine(t, &loopbackNet{}, engineOpts{})
	hash, _ := e.Add(AddRequest{Torrent: c.torrent, Category: cat, Limits: &Limits{
		Ratio: LimitGlobal, SeedingMinutes: LimitGlobal, InactiveMinutes: LimitGlobal, Down: 400 << 10,
	}})
	start := time.Now()
	feed(t, e, hash, s)
	waitFor(t, e, hash, "the limited one", 40*time.Second, func(s Status) bool { return s.Progress >= 1 })
	// 2 MB at 400 KB/s is about five seconds, less the first burst.
	if took := time.Since(start); took < 3*time.Second {
		t.Errorf("the limited torrent took %v at 400 KB/s", took)
	}
}

// A torrent's own upload limit holds what it sends to its limit.
func TestATorrentsOwnUploadLimit(t *testing.T) {
	c := makeContent(t, "Own.Up.2020", contentOpts{big: 2 << 20})
	e, _ := openEngine(t, &loopbackNet{}, engineOpts{})
	hash, _ := e.Add(AddRequest{Torrent: c.torrent, Category: cat, SavePath: c.parent})
	waitFor(t, e, hash, "being finished", 20*time.Second, func(s Status) bool { return s.Progress >= 1 })
	if err := e.ChangeLimits([]string{hash}, func(l *Limits) { l.Up = 400 << 10 }); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	lt := leech(t, c, e.Port())
	select {
	case <-lt.Complete().On():
	case <-time.After(30 * time.Second):
		t.Fatal("the leecher never finished")
	}
	if took := time.Since(start); took < 2*time.Second {
		t.Errorf("2 MB went out in %v despite the torrent's 400 KB/s limit", took)
	}
}
