package torrents

// UMBRA_HOLD_UNTIL_VPN (the Mac app): a new install with no VPN touches no
// network until a VPN is set up or the person chooses to start without
// one. "The computer's own network" here is testNet, which counts every
// socket and lookup it is asked for and reaches nothing beyond 127.0.0.1;
// the VPN server is the made-up one inside the test process (vpntest).

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/saltglass/umbra/internal/engine"
	"github.com/saltglass/umbra/internal/settings"
)

// usedNetwork says what the computer's network was asked for, if anything.
func usedNetwork(nw *testNet) string {
	if nw.listens.Load() == 0 && nw.packets.Load() == 0 && nw.dials.Load() == 0 && nw.look.Load() == 0 {
		return ""
	}
	return fmt.Sprintf("listens %d, UDP %d, dials %d, lookups %d", nw.listens.Load(), nw.packets.Load(), nw.dials.Load(), nw.look.Load())
}

// withDHT is the test host's engine setup with the DHT and peer exchange
// ON (still on 127.0.0.1), so a held engine is shown not to start them.
func withDHT(h *Host) {
	tune := h.tune
	h.tune = func(c *engine.Config) {
		tune(c)
		c.DHT, c.PEX = true, true
	}
}

// A new install is held from its very first start: no peer port, no DHT,
// no tracker, nothing on the computer's network at all, while the engine
// itself is there to take torrents. "Start without VPN" releases it, and
// the recorded choice keeps the next start from holding again.
func TestHoldUntilVPNKeepsANewInstallOffTheNetwork(t *testing.T) {
	data, folder := t.TempDir(), t.TempDir()
	nw := &testNet{}
	h := newHost(t, data, nw)
	withDHT(h)
	h.HoldUntilVPN()
	fresh := wanted(folder) // no VPN saved, no choice recorded
	h.Apply(fresh)

	if got := h.State(); got != VPNHeld {
		t.Fatalf("state of a new install = %q, want held", got)
	}
	c := mustEngine(t, h)
	// A magnet link would go straight to trackers and the DHT if anything ran.
	if _, err := c.Add(engine.AddRequest{Magnet: magnetOf(hashOf(21)) + "&tr=http%3A%2F%2F127.0.0.1%3A1%2Fannounce"}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	if n := len(runningTorrents(c)); n != 0 {
		t.Errorf("%d torrents run while held", n)
	}
	if used := usedNetwork(nw); used != "" {
		t.Errorf("the computer's network was used while held: %s", used)
	}
	if p := c.Port(); p != 0 {
		t.Errorf("listening on peer port %d while held", p)
	}
	if tr := c.Transfer(); tr.DHTNodes != 0 {
		t.Errorf("the DHT knows %d nodes while held", tr.DHTNodes)
	}
	st := status(t, h, false)
	if st.State != VPNHeld || st.HeldReason != HeldNoVPNYet || !strings.Contains(st.Message, "No VPN is set up yet") || st.PublicIP != nil {
		t.Errorf("held status = %+v", st)
	}
	if cached := h.Cached(); cached.HeldReason != HeldNoVPNYet {
		t.Errorf("the top bar's reason = %q", cached.HeldReason)
	}
	// Applying the same settings again (any other settings change) keeps it held.
	h.Apply(fresh)
	if got := h.State(); got != VPNHeld || len(runningTorrents(mustEngine(t, h))) != 0 || usedNetwork(nw) != "" {
		t.Errorf("after applying again: %q, %s", got, usedNetwork(nw))
	}

	// "Start without VPN" (settings.StartWithoutVPN records the choice).
	chosen := fresh
	chosen.VPN.ChoseNoVPN = true
	h.Apply(chosen)
	if got := h.State(); got != VPNNone {
		t.Fatalf("state after starting without a VPN = %q", got)
	}
	c = mustEngine(t, h)
	deadline := time.Now().Add(5 * time.Second)
	for len(runningTorrents(c)) != 1 && time.Now().Before(deadline) {
		time.Sleep(25 * time.Millisecond)
	}
	if n := len(runningTorrents(c)); n != 1 {
		t.Errorf("%d torrents run after starting without a VPN", n)
	}
	if c.Port() == 0 || nw.listens.Load() == 0 {
		t.Errorf("not listening after starting without a VPN (port %d, %d listens)", c.Port(), nw.listens.Load())
	}
	if st := status(t, h, false); st.HeldReason != "" {
		t.Errorf("a reason when not held: %+v", st)
	}

	// A restart with the choice recorded runs straight away.
	h.Close()
	h2 := newHost(t, data, &testNet{})
	h2.HoldUntilVPN()
	h2.Apply(chosen)
	if got := h2.State(); got != VPNNone {
		t.Errorf("state after a restart = %q, want none", got)
	}
}

// Adding a VPN releases the hold the way it does after a removal: the
// torrents then run, through the VPN only.
func TestHoldUntilVPNEndsWhenAVPNIsAdded(t *testing.T) {
	w := newVPNWorld(t)
	nw := &testNet{}
	folder := t.TempDir()
	h := w.host(t, t.TempDir(), nw)
	h.HoldUntilVPN()
	h.Apply(wanted(folder))
	if got := h.State(); got != VPNHeld {
		t.Fatalf("state of a new install = %q", got)
	}
	c := mustEngine(t, h)
	if _, err := c.Add(engine.AddRequest{Magnet: magnetOf(hashOf(22))}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if used := usedNetwork(nw); used != "" || len(runningTorrents(c)) != 0 {
		t.Fatalf("held, yet %d run and the network was used: %s", len(runningTorrents(c)), used)
	}

	// What the settings say once the VPN is added (settings.AddVPN).
	h.Apply(vpnSettings(folder, w.config()))
	waitHostState(t, h, VPNConnected, 15*time.Second)
	c = mustEngine(t, h)
	deadline := time.Now().Add(5 * time.Second)
	for len(runningTorrents(c)) != 1 && time.Now().Before(deadline) {
		time.Sleep(25 * time.Millisecond)
	}
	if n := len(runningTorrents(c)); n != 1 {
		t.Errorf("%d torrents run behind the VPN", n)
	}
	// The engine's sockets are the tunnel's; the computer's network was
	// never listened on or dialled for torrents.
	if nw.listens.Load() != 0 || nw.packets.Load() != 0 || nw.dials.Load() != 0 {
		t.Errorf("the computer's network was used: %s", usedNetwork(nw))
	}
	if st := status(t, h, false); st.HeldReason != "" {
		t.Errorf("a reason when connected: %+v", st)
	}
}

// Every combination of the setting and the saved state. With the setting
// off, or a VPN saved, or the choice made, the plan is what it always was.
func TestPlanForHoldUntilVPN(t *testing.T) {
	unusable := settings.VPN{Saved: []settings.VPNProfile{{ID: "a", Unreadable: true}}, Active: "a"}
	for _, c := range []struct {
		name     string
		vpn      settings.VPN
		untilVPN bool
		mode     engineMode
		hold     bool
		reason   string
	}{
		{"off: new install runs on its own network", settings.VPN{}, false, modeOwn, false, ""},
		{"off: chose to run without", settings.VPN{ChoseNoVPN: true}, false, modeOwn, false, ""},
		{"off: VPN removed holds", settings.VPN{Held: true}, false, modeOwn, true, HeldVPNRemoved},
		{"off: unusable VPN holds", unusable, false, modeBlocked, true, HeldVPNUnusable},
		{"on: new install holds", settings.VPN{}, true, modeOwn, true, HeldNoVPNYet},
		{"on: chose to run without", settings.VPN{ChoseNoVPN: true}, true, modeOwn, false, ""},
		{"on: VPN removed still says removed", settings.VPN{Held: true}, true, modeOwn, true, HeldVPNRemoved},
		{"on: removed after choosing once still holds", settings.VPN{Held: true, ChoseNoVPN: true}, true, modeOwn, true, HeldVPNRemoved},
		{"on: unusable VPN holds", unusable, true, modeBlocked, true, HeldVPNUnusable},
	} {
		t.Run(c.name, func(t *testing.T) {
			p, _ := planFor(c.vpn, c.untilVPN)
			if p.mode != c.mode || p.hold != c.hold || p.reason != c.reason {
				t.Errorf("plan = %+v, want mode %d hold %v reason %q", p, c.mode, c.hold, c.reason)
			}
		})
	}
	// A saved, working VPN: the setting changes nothing.
	good := oneVPN("[Interface]\nPrivateKey = yAnz5TF+lXXJte14tji3zlMNq+hd2rYUIgJBgB3fBmk=\nAddress = 10.2.0.2/32\n\n" +
		"[Peer]\nPublicKey = xTIBA5rboUvnH4htodjb6e697QjLERt1NAB4mZqp8Dg=\nEndpoint = 127.0.0.1:9\nAllowedIPs = 0.0.0.0/0\n")
	off, _ := planFor(good, false)
	on, _ := planFor(good, true)
	if off != on || on.mode != modeVPN || on.hold {
		t.Errorf("with a VPN saved: off %+v, on %+v", off, on)
	}
}

// The status page's reason while the engine can't even start still tells
// the truth about the hold.
func TestHoldUntilVPNReasonWhenTheEngineCantStart(t *testing.T) {
	h := newHost(t, t.TempDir(), &testNet{})
	h.HoldUntilVPN()
	h.mu.Lock()
	h.want, h.err = wanted(t.TempDir()), context.DeadlineExceeded
	h.mu.Unlock()
	if st := h.Cached(); st.State != VPNHeld || st.HeldReason != HeldNoVPNYet {
		t.Errorf("status = %+v", st)
	}
}

// Adding a torrent by its web address while the engine is held fetches
// nothing, whatever the hold's reason: a held engine with no working VPN
// is given the computer's own network, so the fetch would go out on the
// person's real address. Each refusal says what to do. Not held (no VPN by
// choice, or a VPN connected), the fetch works as it always has.
func TestHeldFetchesNoTorrentFile(t *testing.T) {
	var asked atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked.Add(1)
		_, _ = w.Write(smallTorrent(t))
	}))
	defer srv.Close()
	address := srv.URL + "/x.torrent?" + secret

	for _, c := range []struct {
		name     string
		vpn      settings.VPN
		untilVPN bool
		want     error
		words    string
	}{
		{"no VPN yet", settings.VPN{}, true, ErrHeldUntilVPN, "No VPN is set up yet"},
		{"the last VPN removed", settings.VPN{Held: true}, false, ErrHeldVPNGone, "The VPN was removed"},
		{"the last VPN removed, with the setting on", settings.VPN{Held: true, ChoseNoVPN: true}, true, ErrHeldVPNGone, "The VPN was removed"},
		{"a saved VPN that can't be read", settings.VPN{Saved: []settings.VPNProfile{{ID: "a", Unreadable: true}}, Active: "a"}, false, ErrHeldVPNBroken, "The saved VPN can't be used"},
		{"a saved VPN that can't be used", settings.VPN{Saved: []settings.VPNProfile{{ID: "a", Config: "[Interface]\nnonsense"}}, Active: "a"}, false, ErrHeldVPNBroken, "Settings → VPN"},
	} {
		t.Run(c.name, func(t *testing.T) {
			nw := &testNet{}
			h := newHost(t, t.TempDir(), nw)
			if c.untilVPN {
				h.HoldUntilVPN()
			}
			s := &Service{Host: h}
			w := wanted(t.TempDir())
			w.VPN = c.vpn
			h.Apply(w)
			if got := h.State(); got != VPNHeld {
				t.Fatalf("state = %q, want held", got)
			}
			before := asked.Load()
			_, err := s.FetchTorrent(context.Background(), address)
			if !errors.Is(err, c.want) {
				t.Errorf("fetch while held: %v, want %v", err, c.want)
			}
			if err != nil && (strings.Contains(err.Error(), secret) || !strings.Contains(strings.ToUpper(err.Error()[:1])+err.Error()[1:], c.words)) {
				t.Errorf("refusal words: %v", err)
			}
			if asked.Load() != before || usedNetwork(nw) != "" {
				t.Errorf("the address was reached while held (%s)", usedNetwork(nw))
			}
		})
	}

	t.Run("not held: no VPN, by choice", func(t *testing.T) {
		h := newHost(t, t.TempDir(), &testNet{})
		h.HoldUntilVPN()
		s := &Service{Host: h}
		w := wanted(t.TempDir())
		w.VPN.ChoseNoVPN = true
		h.Apply(w)
		if got, err := s.FetchTorrent(context.Background(), address); err != nil || len(got.Torrent) == 0 {
			t.Errorf("fetch: %v", err)
		}
	})
	t.Run("not held: no VPN, setting off", func(t *testing.T) {
		h := newHost(t, t.TempDir(), &testNet{})
		s := &Service{Host: h}
		h.Apply(wanted(t.TempDir()))
		if got, err := s.FetchTorrent(context.Background(), address); err != nil || len(got.Torrent) == 0 {
			t.Errorf("fetch: %v", err)
		}
	})
	t.Run("not held: a VPN connected", func(t *testing.T) {
		vw := newVPNWorld(t)
		h := vw.host(t, t.TempDir(), &testNet{})
		s := &Service{Host: h}
		h.Apply(vpnSettings(t.TempDir(), vw.config()))
		waitHostState(t, h, VPNConnected, 15*time.Second)
		// A home-network address (here 127.0.0.1) is fetched directly, as
		// always; the point is that a VPN in use isn't a hold.
		if got, err := s.FetchTorrent(context.Background(), address); err != nil || len(got.Torrent) == 0 {
			t.Errorf("fetch: %v", err)
		}
	})
}

// Other things that could reach out while held reach nothing: editing a
// torrent's trackers (a UDP tracker's name would be looked up), asking
// trackers again, adding a magnet link (a watch folder's .magnet file goes
// this way), and the VPN page's status (the "what IP do peers see" check
// runs only with a VPN). Held here for the oldest reason, the VPN removed.
func TestHeldEngineReachesNothing(t *testing.T) {
	for name, untilVPN := range map[string]bool{"VPN removed": false, "no VPN yet": true} {
		t.Run(name, func(t *testing.T) {
			nw := &testNet{}
			h := newHost(t, t.TempDir(), nw)
			withDHT(h)
			w := wanted(t.TempDir())
			if untilVPN {
				h.HoldUntilVPN()
			} else {
				w.VPN.Held = true
			}
			h.Apply(w)
			e := mustEngine(t, h)
			hash, err := e.Add(engine.AddRequest{Magnet: magnetOf(hashOf(31)) + "&tr=udp%3A%2F%2Ftracker.example.invalid%3A6969"})
			if err != nil {
				t.Fatal(err)
			}
			if err := e.SetTrackers(hash, [][]string{{"udp://tracker.example.invalid:6969"}, {"http://tracker.example.invalid/announce"}}); err != nil {
				t.Fatal(err)
			}
			if err := e.Reannounce([]string{hash}); err != nil {
				t.Fatal(err)
			}
			if _, err := h.Status(context.Background(), true); err != nil {
				t.Fatal(err)
			}
			time.Sleep(500 * time.Millisecond)
			if used := usedNetwork(nw); used != "" {
				t.Errorf("the computer's network was used while held: %s", used)
			}
		})
	}
}
