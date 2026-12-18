package torrents

// The VPN as the host runs it. The VPN server is a
// WireGuard device inside the test process (engine/vpntest), reached over
// 127.0.0.1; "the computer's own network" is testNet, which refuses anything
// that isn't loopback and counts what it is asked. Nothing here reaches the
// internet, and the keys are made up.

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/saltglass/umbra/internal/engine"
	"github.com/saltglass/umbra/internal/engine/vpntest"
	"github.com/saltglass/umbra/internal/settings"
)

func init() {
	// A test that forgets to point the IP check at a stub still can't reach
	// Cloudflare: nothing listens on port 1.
	TraceURL = "http://127.0.0.1:1/cdn-cgi/trace"
}

const (
	realIP = "198.51.100.9" // what the computer's own network shows (documentation range)
	vpnIP  = "203.0.113.7"  // what the VPN shows
)

// vpnWorld is a VPN server with a trace page, a tracker that answers every
// announce with no peers, and a stub of the trace page for the computer's own
// network.
type vpnWorld struct {
	t       *testing.T
	server  *vpntest.Server
	keys    vpntest.Keys
	setExit func(string)
	// announces counts the announces the tracker in the tunnel received.
	announces atomic.Int64

	realMu  sync.Mutex
	realIP  string
	direct  *httptest.Server
	directN atomic.Int64
	clock   *fakeClock // for the address lookups
	vpnTime *fakeClock // for the VPN
	// slept moves only the VPN's calendar clock: a sleep (engine.VPNOptions.Wall).
	slept atomic.Int64
	guard *vpntest.GuardBind
}

// fakeClock is the real time plus whatever a test has moved it forward by.
type fakeClock struct {
	skew atomic.Int64
}

func (c *fakeClock) Now() time.Time { return time.Now().Add(time.Duration(c.skew.Load())) }

func (c *fakeClock) add(d time.Duration) { c.skew.Add(int64(d)) }

func newVPNWorld(t *testing.T) *vpnWorld {
	t.Helper()
	w := &vpnWorld{t: t, keys: vpntest.NewKeys(t), realIP: realIP, guard: vpntest.NewGuardBind(), clock: &fakeClock{}, vpnTime: &fakeClock{}}
	trace, set := vpntest.TraceHandler(vpnIP, "NL")
	w.setExit = set
	w.server = vpntest.New(t, w.keys, func(s *vpntest.Server) {
		s.ServeDNS(map[string]string{"tracker.vpn-test.invalid": vpntest.ServerIP})
		s.Serve(80, trace)
		s.Serve(6969, http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
			w.announces.Add(1)
			_, _ = rw.Write([]byte("d8:completei0e10:incompletei0e8:intervali1e5:peers0:e"))
		}))
	})
	w.server.Start()
	w.direct = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
		w.directN.Add(1)
		w.realMu.Lock()
		ip := w.realIP
		w.realMu.Unlock()
		_, _ = fmt.Fprintf(rw, "fl=1\nip=%s\nloc=US\n", ip)
	}))
	t.Cleanup(w.direct.Close)
	return w
}

func (w *vpnWorld) setRealIP(ip string) {
	w.realMu.Lock()
	w.realIP = ip
	w.realMu.Unlock()
}

// config is a wg-quick file for the host's VPN.
func (w *vpnWorld) config() string { return w.server.ConfigText(w.keys, "") }

// host makes a built-in host whose VPN talks to this world.
func (w *vpnWorld) host(t *testing.T, data string, nw *testNet) *Host {
	t.Helper()
	h := newHost(t, data, nw)
	start := time.Now()
	h.tuneVPN = func(o *engine.VPNOptions) {
		o.Bind = w.guard
		o.Poll, o.NudgeEvery = 100*time.Millisecond, time.Second
		o.Logger = slog.New(slog.DiscardHandler)
		o.Now = w.vpnTime.Now
		// The calendar runs on the awake clock from the real date at the
		// start, so only the sleeps a test acts out (slept) move it on, not
		// real sleeps of the machine running the tests (see newVPNRig in
		// the engine's tests).
		o.Wall = func() time.Time {
			return start.Round(0).Add(w.vpnTime.Now().Sub(start) + time.Duration(w.slept.Load()))
		}
	}
	h.traceDirect = w.direct.URL + "/cdn-cgi/trace"
	h.traceTunnel = "http://" + vpntest.ServerIP + "/cdn-cgi/trace"
	h.ipClock = w.clock.Now
	return h
}

func vpnSettings(folder, text string) Wanted {
	w := wanted(folder)
	w.VPN = oneVPN(text)
	return w
}

// oneVPN is Settings → VPN with one saved VPN, in use.
func oneVPN(text string) settings.VPN {
	return settings.VPN{Saved: []settings.VPNProfile{{ID: "test", Name: "Test", Config: text}}, Active: "test"}
}

func waitHostState(t *testing.T, h *Host, want string, within time.Duration) {
	t.Helper()
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		if h.State() == want {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("the engine never got to %q; it is %q", want, h.State())
}

func status(t *testing.T, h *Host, refresh bool) Status {
	t.Helper()
	st, err := h.Status(context.Background(), refresh)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func TestHostRunsTheEngineBehindTheVPNAndShowsBothAddresses(t *testing.T) {
	w := newVPNWorld(t)
	nw := &testNet{}
	h := w.host(t, t.TempDir(), nw)
	h.Apply(vpnSettings(t.TempDir(), w.config()))
	mustEngine(t, h)
	waitHostState(t, h, VPNConnected, 15*time.Second)

	// Nothing has looked at the addresses yet: the engine and the VPN's own
	// polling never contact the page.
	if n := w.directN.Load(); n != 0 {
		t.Errorf("the page was asked %d times before anybody looked", n)
	}
	st := status(t, h, false)
	if st.State != VPNConnected || st.Leak || st.Endpoint == "" || len(st.TunnelAddresses) != 1 || st.TunnelAddresses[0] != vpntest.ClientIP+"/32" ||
		len(st.DNS) != 1 || st.DNS[0] != vpntest.ServerIP || st.LastHandshake.IsZero() || st.Since.IsZero() {
		t.Errorf("status = %+v", st)
	}
	if st.PublicIP == nil || st.PublicIP.IP != realIP || st.PublicIP.Country != "US" || st.VPNIP == nil || st.VPNIP.IP != vpnIP || st.VPNIP.Country != "NL" ||
		st.CheckedAt.IsZero() || st.PublicIPError != "" || st.VPNIPError != "" {
		t.Errorf("addresses = %+v / %+v (%q, %q)", st.PublicIP, st.VPNIP, st.PublicIPError, st.VPNIPError)
	}
	// A page that polls every few seconds doesn't make a new lookup each time,
	// and "Check again" can't be used more than once in 30 seconds.
	for i := 0; i < 5; i++ {
		status(t, h, false)
	}
	if n := w.directN.Load(); n != 1 {
		t.Errorf("%d direct lookups for 6 status calls", n)
	}
	status(t, h, true)
	status(t, h, true)
	if n := w.directN.Load(); n != 2 {
		t.Errorf("a first and a second quick refresh made %d lookups in all, want 2 (the first one counts, the second is too soon)", n)
	}
	w.clock.add(31 * time.Second)
	status(t, h, true)
	if n := w.directN.Load(); n != 3 {
		t.Errorf("a refresh after 30 seconds made %d lookups in all, want 3", n)
	}
	w.clock.add(6 * time.Minute)
	status(t, h, false)
	if n := w.directN.Load(); n != 4 {
		t.Errorf("after 5 minutes the answer should be asked again: %d", n)
	}

	// The engine resolved the tracker's name through the tunnel's DNS, and the
	// computer's own network was never used for the engine's traffic.
	hash := hashOf(4242)
	magnet := "magnet:?xt=urn:btih:" + hash + "&dn=Through&tr=" + "http%3A%2F%2Ftracker.vpn-test.invalid%3A6969%2Fannounce"
	if _, err := mustEngine(t, h).Add(engine.AddRequest{Magnet: magnet}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for w.announces.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if w.announces.Load() == 0 {
		t.Error("the tracker, reached by name through the tunnel, was never announced to")
	}
	if !contains(w.server.DNSQueries(), "tracker.vpn-test.invalid") {
		t.Errorf("the tunnel's DNS was asked %v", w.server.DNSQueries())
	}
	// Only the page lookups and nothing of the engine's reached testNet: no
	// listening, no UDP socket, no name lookup, and dials only to the stub page.
	if nw.listens.Load() != 0 || nw.packets.Load() != 0 || nw.look.Load() != 0 || nw.dials.Load() != w.directN.Load() {
		t.Errorf("the computer's network was used: %d listens, %d UDP sockets, %d lookups, %d dials (%d page lookups)",
			nw.listens.Load(), nw.packets.Load(), nw.look.Load(), nw.dials.Load(), w.directN.Load())
	}
	if w.guard.Opens() != 1 || w.guard.Violations() != 0 {
		t.Errorf("WireGuard's socket: %d opens, %d sends beyond loopback", w.guard.Opens(), w.guard.Violations())
	}
	if ts := mustEngine(t, h).List(); len(ts) != 1 || ts[0].State != engine.StateMetadata {
		t.Errorf("torrents = %+v", ts)
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// If the VPN shows the same address as the computer, it isn't hiding anything:
// that counts as down.
func TestHostTreatsAVPNThatShowsTheRealAddressAsDown(t *testing.T) {
	w := newVPNWorld(t)
	w.setRealIP(vpnIP) // the "VPN" and the computer look the same to the page
	h := w.host(t, t.TempDir(), &testNet{})
	h.Apply(vpnSettings(t.TempDir(), w.config()))
	waitHostState(t, h, VPNConnected, 15*time.Second)
	if _, err := mustEngine(t, h).Add(engine.AddRequest{Magnet: magnetOf(hashOf(9))}); err != nil {
		t.Fatal(err)
	}
	e := mustEngine(t, h)
	running := func() int { return len(runningTorrents(e)) }
	if running() != 1 {
		t.Fatalf("the magnet link isn't running: %d", running())
	}
	_ = e

	st := status(t, h, false)
	if st.State != VPNDown || !st.Leak || !strings.Contains(st.Message, "Peers would see your real IP: the VPN isn't hiding it") {
		t.Fatalf("status = %+v", st)
	}
	if h.State() != VPNDown {
		t.Errorf("state = %s", h.State())
	}
	deadline := time.Now().Add(5 * time.Second)
	for running() != 0 && time.Now().Before(deadline) {
		time.Sleep(25 * time.Millisecond)
	}
	if running() != 0 {
		t.Error("torrents kept running while the VPN showed the real address")
	}
	// It stays that way on the next look (the tunnel is still checked, now
	// every 30 seconds), and is released when the addresses differ.
	if st := status(t, h, false); st.State != VPNDown || !st.Leak {
		t.Errorf("a second look: %+v", st)
	}
	w.setRealIP(realIP)
	w.clock.add(31 * time.Second)
	st = status(t, h, true)
	if st.State != VPNConnected || st.Leak || st.Message != "" {
		t.Fatalf("after the leak was fixed: %+v", st)
	}
	deadline = time.Now().Add(5 * time.Second)
	for running() != 1 && time.Now().Before(deadline) {
		time.Sleep(25 * time.Millisecond)
	}
	if running() != 1 {
		t.Error("the torrent didn't start again after the leak was fixed")
	}
}

// runningTorrents are the engine's torrents that are using the network
// (a magnet link with no details reads as metadata while it runs, and as queued
// while it is held).
func runningTorrents(e *engine.Engine) []engine.Status {
	var out []engine.Status
	for _, x := range e.List() {
		if x.State == engine.StateMetadata || x.State == engine.StateDownloading || x.State == engine.StateStalled {
			out = append(out, x)
		}
	}
	return out
}

func TestHostHoldsTheClientWhenTheVPNGoesAway(t *testing.T) {
	w := newVPNWorld(t)
	h := w.host(t, t.TempDir(), &testNet{})
	h.Apply(vpnSettings(t.TempDir(), w.config()))
	waitHostState(t, h, VPNConnected, 15*time.Second)
	c := mustEngine(t, h)
	if _, err := c.Add(engine.AddRequest{Magnet: magnetOf(hashOf(10))}); err != nil {
		t.Fatal(err)
	}
	w.server.Stop()
	w.vpnTime.add(200 * time.Second)
	waitHostState(t, h, VPNDown, 10*time.Second)
	st := status(t, h, false)
	if st.State != VPNDown || !strings.Contains(st.Message, "isn't connected") {
		t.Errorf("status = %+v", st)
	}
	// The tunnel's connections are closed and new ones refused before the
	// state reads down; the engine parks its torrents on its next beat, a
	// moment later (an instant check failed 1 in 50, 2026-12-17).
	deadline := time.Now().Add(5 * time.Second)
	for len(runningTorrents(c)) != 0 && time.Now().Before(deadline) {
		time.Sleep(25 * time.Millisecond)
	}
	if n := len(runningTorrents(c)); n != 0 {
		t.Errorf("%d torrents run with the VPN down", n)
	}
	// While down, no lookup through the tunnel is attempted: the real address
	// only (it is the computer's own network, not the engine's).
	if st.VPNIP != nil {
		t.Errorf("a VPN address while down: %+v", st.VPNIP)
	}
	w.server.Start()
	waitHostState(t, h, VPNConnected, 30*time.Second)
	deadline = time.Now().Add(5 * time.Second)
	for len(runningTorrents(c)) != 1 && time.Now().Before(deadline) {
		time.Sleep(25 * time.Millisecond)
	}
	if n := len(runningTorrents(c)); n != 1 {
		t.Errorf("%d torrents run after the VPN came back", n)
	}
}

// Removing the VPN holds the downloads until the person says to go on without
// it, and the hold survives the server restarting.
func TestHostHoldsDownloadsAfterTheVPNIsRemovedUntilToldOtherwise(t *testing.T) {
	w := newVPNWorld(t)
	data, folder := t.TempDir(), t.TempDir()
	h := w.host(t, data, &testNet{})
	withVPN := vpnSettings(folder, w.config())
	h.Apply(withVPN)
	waitHostState(t, h, VPNConnected, 15*time.Second)
	c := mustEngine(t, h)
	hash := hashOf(11)
	if _, err := c.Add(engine.AddRequest{Magnet: magnetOf(hash)}); err != nil {
		t.Fatal(err)
	}
	if len(runningTorrents(c)) != 1 {
		t.Fatal("not running behind the VPN")
	}

	// What the settings say right after "Remove" is confirmed.
	removed := wanted(folder)
	removed.VPN = settings.VPN{Held: true}
	h.Apply(removed)
	if got := h.State(); got != VPNHeld {
		t.Fatalf("state after removing the VPN = %q", got)
	}
	c = mustEngine(t, h)
	time.Sleep(300 * time.Millisecond)
	if n := len(runningTorrents(c)); n != 0 {
		t.Errorf("%d torrents run while held", n)
	}
	if ts := c.List(); len(ts) != 1 || ts[0].State != engine.StateQueued || !ts[0].Held {
		t.Errorf("held torrents = %+v", ts)
	}
	st := status(t, h, false)
	if st.State != VPNHeld || !strings.Contains(st.Message, "Downloads are stopped until you start them without the VPN") || st.PublicIP != nil {
		t.Errorf("held status = %+v", st)
	}
	// A server restart doesn't release it.
	h.Close()
	h2 := w.host(t, data, &testNet{})
	h2.Apply(removed)
	time.Sleep(300 * time.Millisecond)
	if got := h2.State(); got != VPNHeld {
		t.Fatalf("state after a restart = %q", got)
	}
	c3 := mustEngine(t, h2)
	if n := len(runningTorrents(c3)); n != 0 {
		t.Errorf("%d torrents run after a restart while held", n)
	}
	// "Start without VPN".
	released := removed
	released.VPN.Held = false
	h2.Apply(released)
	if got := h2.State(); got != VPNNone {
		t.Fatalf("state after starting without the VPN = %q", got)
	}
	c3 = mustEngine(t, h2)
	deadline := time.Now().Add(5 * time.Second)
	for len(runningTorrents(c3)) != 1 && time.Now().Before(deadline) {
		time.Sleep(25 * time.Millisecond)
	}
	if n := len(runningTorrents(c3)); n != 1 {
		t.Errorf("%d torrents run after starting without the VPN", n)
	}
	// Without a VPN nothing is looked up: the top bar just says "No VPN".
	n := w.directN.Load()
	if st := status(t, h2, false); st.State != VPNNone || st.PublicIP != nil || st.VPNIP != nil || st.Endpoint != "" || w.directN.Load() != n {
		t.Errorf("unprotected status = %+v", st)
	}
}

// A VPN that is set up but can't be used must never mean "download unprotected".
func TestHostNeverFallsBackToTheComputersNetwork(t *testing.T) {
	cases := map[string]settings.VPN{
		"a config that can't be read": {Saved: []settings.VPNProfile{{ID: "a", Unreadable: true}}, Active: "a"},
		"a config that can't be used": {Saved: []settings.VPNProfile{{ID: "a", Config: "[Interface]\nnonsense"}}, Active: "a"},
		// Never stored so, but if it were: still a VPN, still held.
		"no saved VPN in use": {Saved: []settings.VPNProfile{{ID: "a", Config: "[Interface]\nnonsense"}}, Active: "gone"},
	}
	for name, vpn := range cases {
		t.Run(name, func(t *testing.T) {
			nw := &testNet{}
			h := newHost(t, t.TempDir(), nw)
			cfg := vpnSettings(t.TempDir(), "")
			cfg.VPN = vpn
			h.Apply(cfg)
			if got := h.State(); got != VPNHeld {
				t.Fatalf("state = %q", got)
			}
			c := mustEngine(t, h)
			if _, err := c.Add(engine.AddRequest{Magnet: magnetOf(hashOf(12))}); err != nil {
				t.Fatal(err)
			}
			time.Sleep(400 * time.Millisecond)
			if n := len(runningTorrents(c)); n != 0 {
				t.Errorf("%d torrents run", n)
			}
			if nw.listens.Load() != 0 || nw.packets.Load() != 0 || nw.dials.Load() != 0 || nw.look.Load() != 0 {
				t.Errorf("the computer's network was used: %d listens, %d UDP, %d dials, %d lookups", nw.listens.Load(), nw.packets.Load(), nw.dials.Load(), nw.look.Load())
			}
			st, err := h.Status(context.Background(), false)
			if err != nil || st.State != VPNHeld || st.Message == "" {
				t.Errorf("status = %+v, %v", st, err)
			}
			// Held for good: the settings never say otherwise until the person fixes the VPN.
			h.Apply(cfg)
			if got := h.State(); got != VPNHeld {
				t.Errorf("state after applying again = %q", got)
			}
		})
	}
}

// Replacing the config restarts the engine in VPN mode; new limits don't.
func TestHostRestartsForANewVPNConfig(t *testing.T) {
	w := newVPNWorld(t)
	h := w.host(t, t.TempDir(), &testNet{})
	cfg := vpnSettings(t.TempDir(), w.config())
	h.Apply(cfg)
	waitHostState(t, h, VPNConnected, 15*time.Second)
	first := mustEngine(t, h)

	same := cfg
	same.Speed.DownloadLimitKBs = 100
	h.Apply(same)
	if mustEngine(t, h) != first {
		t.Error("new limits restarted the engine")
	}
	// A config for a server that isn't there: a new engine, connecting, nothing runs.
	h.Apply(vpnSettings(cfg.Downloads.Folder, w.server.ConfigText(w.keys, "127.0.0.1:"+fmt.Sprint(vpntest.FreeUDPPort(t)))))
	if mustEngine(t, h) == first {
		t.Fatal("a new config didn't restart the engine")
	}
	if got := h.State(); got != VPNConnecting {
		t.Errorf("state with an unreachable server = %q", got)
	}
	if st := status(t, h, false); st.State != VPNConnecting || st.VPNIP != nil {
		t.Errorf("connecting status = %+v", st)
	}
}

func TestHostStatusBeforeTheEngineIsAskedFor(t *testing.T) {
	h := newHost(t, t.TempDir(), &testNet{})
	if _, err := h.Status(context.Background(), false); !errors.Is(err, ErrNotRunning) {
		t.Errorf("status with no engine: %v", err)
	}
	if got := h.State(); got != "" {
		t.Errorf("state with no engine: %q", got)
	}
}

func TestParseTrace(t *testing.T) {
	good, err := parseTrace("fl=1\nip=203.0.113.7\nloc=nl\nts=1\n")
	if err != nil || good != (IPInfo{IP: "203.0.113.7", Country: "NL"}) {
		t.Errorf("good = %+v %v", good, err)
	}
	if v6, err := parseTrace("ip=2001:db8::1\n"); err != nil || v6.IP != "2001:db8::1" || v6.Country != "" {
		t.Errorf("v6 = %+v %v", v6, err)
	}
	if mapped, err := parseTrace("ip=::ffff:203.0.113.7\n"); err != nil || mapped.IP != "203.0.113.7" {
		t.Errorf("mapped = %+v %v", mapped, err)
	}
	for _, bad := range []string{"", "loc=NL\n", "ip=not an address\n", "<html>Cloudflare error</html>"} {
		if _, err := parseTrace(bad); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
}

func TestIPLookupFailuresAreShownNotFatal(t *testing.T) {
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "no", http.StatusBadGateway) }))
	defer bad.Close()
	w := newVPNWorld(t)
	h := w.host(t, t.TempDir(), &testNet{})
	h.traceDirect = bad.URL
	h.Apply(vpnSettings(t.TempDir(), w.config()))
	waitHostState(t, h, VPNConnected, 15*time.Second)
	st := status(t, h, false)
	if st.State != VPNConnected || st.PublicIP != nil || !strings.Contains(st.PublicIPError, "502") || st.VPNIP == nil || st.CheckedAt.IsZero() {
		t.Errorf("status = %+v", st)
	}
}

// The VPN and IP-check code reach the network only through what they are given
// (the engine's Network, the VPN's Probe): nothing in them dials, listens or
// looks up a name on its own, and the HTTP client they make takes its dialer as
// a parameter and no proxy from the environment.
func TestVPNAndIPCheckCodeDoNotReachTheNetworkThemselves(t *testing.T) {
	for _, name := range []string{"host.go", "vpn.go", "ip.go", "service.go"} {
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			id, ok := sel.X.(*ast.Ident)
			if !ok {
				return true
			}
			bad := map[string][]string{
				"net":  {"Dial", "DialTimeout", "DialTCP", "DialUDP", "Listen", "ListenTCP", "ListenUDP", "ListenPacket", "LookupHost", "LookupIP", "DefaultResolver", "Dialer", "ListenConfig", "Resolver"},
				"http": {"Get", "Head", "Post", "PostForm", "DefaultClient", "DefaultTransport", "ProxyFromEnvironment", "ListenAndServe"},
			}
			for _, b := range bad[id.Name] {
				if sel.Sel.Name == b {
					t.Errorf("%s uses %s.%s directly", name, id.Name, b)
				}
			}
			return true
		})
		if name == "ip.go" && !strings.Contains(string(src), "Proxy:               nil") {
			t.Error("the IP check's HTTP client must take no proxy from the environment")
		}
	}
}

// Behind the VPN, the engine listens on the port the provider forwards
// (Settings → VPN), inside the tunnel: a peer on the VPN's side reaches
// it. Without one it only connects out, and changing it restarts the
// engine on the new port (Dan, 2026-10-31).
func TestHostListensOnThePortTheVPNForwards(t *testing.T) {
	w := newVPNWorld(t)
	h := w.host(t, t.TempDir(), &testNet{})
	reach := func(port int) bool {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		c, err := w.server.Net().DialContext(ctx, "tcp", fmt.Sprintf("%s:%d", vpntest.ClientIP, port))
		if err != nil {
			return false
		}
		_ = c.Close()
		return true
	}
	waitPort := func(want int) {
		t.Helper()
		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			if e, err := h.Engine(); err == nil && h.State() == VPNConnected && e.Port() == want {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		e, _ := h.Engine()
		t.Fatalf("the engine never listened on %d (state %q, port %v)", want, h.State(), e)
	}

	cfg := vpnSettings(t.TempDir(), w.config())
	cfg.VPN.Saved[0].ForwardedPort = 51999
	h.Apply(cfg)
	waitPort(51999)
	if !reach(51999) {
		t.Error("a peer on the VPN's side couldn't reach the forwarded port")
	}

	cfg.VPN.Saved[0].ForwardedPort = 52111
	first := mustEngine(t, h)
	h.Apply(cfg)
	if mustEngine(t, h) == first {
		t.Error("a new forwarded port didn't restart the engine")
	}
	waitPort(52111)
	if !reach(52111) || reach(51999) {
		t.Errorf("after the change: new port reached %v, old port reached %v", reach(52111), reach(51999))
	}

	cfg.VPN.Saved[0].ForwardedPort = 0
	h.Apply(cfg)
	waitPort(0)
	if reach(52111) {
		t.Error("with forwarding off, something still listens")
	}
}

// In development (UMBRA_LOOPBACK_ONLY) a VPN server beyond this computer
// is refused before WireGuard opens its socket (which doesn't go through
// the loopback network), and the engine never runs unprotected.
func TestLoopbackOnlyRefusesAVPNServerElsewhere(t *testing.T) {
	h := newHost(t, t.TempDir(), &testNet{})
	h.KeepToLoopback()
	conf := "[Interface]\nPrivateKey = yAnz5TF+lXXJte14tji3zlMNq+hd2rYUIgJBgB3fBmk=\nAddress = 10.2.0.2/32\n\n" +
		"[Peer]\nPublicKey = xTIBA5rboUvnH4htodjb6e697QjLERt1NAB4mZqp8Dg=\nEndpoint = 203.0.113.1:51820\nAllowedIPs = 0.0.0.0/0\n"
	h.Apply(vpnSettings(t.TempDir(), conf))
	if _, err := h.Engine(); !errors.Is(err, engine.ErrNotLoopback) {
		t.Errorf("the engine with a VPN server elsewhere: %v", err)
	}
	if h.State() != VPNDown || h.vpn != nil {
		t.Errorf("state %q, VPN %v", h.State(), h.vpn)
	}
}

// "Check again" (and the Mac app, as it wakes from sleep) looks at the
// tunnel then, instead of answering with the last look, which can be from
// before the computer slept. The tunnel's own looks are an hour apart here,
// so only the ones asked for can see anything.
func TestCheckAgainLooksAtTheTunnelNow(t *testing.T) {
	w := newVPNWorld(t)
	h := w.host(t, t.TempDir(), &testNet{})
	tune := h.tuneVPN
	h.tuneVPN = func(o *engine.VPNOptions) { tune(o); o.Poll = time.Hour }
	h.Apply(vpnSettings(t.TempDir(), w.config()))
	waitChecked := func(want string) {
		t.Helper()
		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			if status(t, h, true).State == want {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatalf("checking again never said %q; the state is %q", want, h.State())
	}
	waitChecked(VPNConnected)
	if got := h.State(); got != VPNConnected {
		t.Fatalf("after the check the state is %q", got)
	}

	// Asleep for 6 hours; the server forgot the session meanwhile.
	w.server.Stop()
	w.server.Start()
	w.slept.Add(int64(6 * time.Hour))
	if got := h.State(); got != VPNConnected {
		t.Fatalf("without a look the state already changed to %q", got)
	}
	if got := status(t, h, true).State; got != VPNDown {
		t.Fatalf("checking again after a long sleep says %q, want down", got)
	}
	// ...and the check also asked for a new session, so it comes back.
	waitChecked(VPNConnected)
}
