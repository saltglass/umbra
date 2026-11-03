package torrents

// Tests of the host that runs the engine. Nothing here reaches beyond
// 127.0.0.1: every engine gets testNet, which refuses any other address.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/saltglass/umbra/internal/engine"
	"github.com/saltglass/umbra/internal/settings"
)

// testNet is a engine.Network that only reaches 127.0.0.1 and counts dials.
type testNet struct {
	dials, refused         atomic.Int64
	listens, packets, look atomic.Int64
}

func loopbackAddr(addr string) (string, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", err
	}
	if host == "" || host == "0.0.0.0" {
		return net.JoinHostPort("127.0.0.1", port), nil
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		return "", fmt.Errorf("test network: %s isn't on this computer", addr)
	}
	return addr, nil
}

func (n *testNet) Dial(ctx context.Context, network, addr string) (net.Conn, error) {
	n.dials.Add(1)
	a, err := loopbackAddr(addr)
	if err != nil {
		n.refused.Add(1)
		return nil, err
	}
	return (&net.Dialer{}).DialContext(ctx, network, a)
}

func (n *testNet) Listen(ctx context.Context, network, addr string) (net.Listener, error) {
	n.listens.Add(1)
	a, err := loopbackAddr(addr)
	if err != nil {
		n.refused.Add(1)
		return nil, err
	}
	return (&net.ListenConfig{}).Listen(ctx, network, a)
}

func (n *testNet) ListenPacket(ctx context.Context, network, addr string) (net.PacketConn, error) {
	n.packets.Add(1)
	a, err := loopbackAddr(addr)
	if err != nil {
		n.refused.Add(1)
		return nil, err
	}
	return (&net.ListenConfig{}).ListenPacket(ctx, "udp4", a)
}

func (n *testNet) LookupHost(context.Context, string) ([]string, error) {
	n.look.Add(1)
	n.refused.Add(1)
	return nil, errors.New("test network: no name lookups")
}

func newHost(t *testing.T, dataDir string, nw *testNet) *Host {
	t.Helper()
	h := NewHost(dataDir, slog.New(slog.DiscardHandler))
	h.network = nw
	h.tune = func(c *engine.Config) {
		c.ListenPort = 0 // any free port
		c.ListenHost = "127.0.0.1"
		c.DHT, c.PEX = false, false
		c.Tick, c.StalledAfter = 50*time.Millisecond, 3*time.Second
	}
	t.Cleanup(h.Close)
	return h
}

// wanted is a host's settings with defaults, saving into folder.
func wanted(folder string) Wanted {
	return Wanted{
		Downloads:  settings.Downloads{Folder: folder},
		Queue:      settings.Queue{MaxActiveDownloads: 3, MaxActiveSeeds: 25},
		Connection: settings.Connection{ListenPort: 6881},
		Speed:      settings.Speed{SlowDownloadKBs: 5120, SlowUploadKBs: 1024},
	}
}

func hashOf(n int) string { return fmt.Sprintf("%040x", n) }

func magnetOf(hash string) string { return "magnet:?xt=urn:btih:" + hash + "&dn=Example" }

func mustEngine(t *testing.T, h *Host) *engine.Engine {
	t.Helper()
	e, err := h.Engine()
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func TestHostFollowsTheSettings(t *testing.T) {
	h := newHost(t, t.TempDir(), &testNet{})
	w := wanted(t.TempDir())
	if _, err := h.Engine(); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("before Apply: %v", err)
	}
	h.Apply(w)
	first := mustEngine(t, h)
	if h.State() != VPNNone {
		t.Errorf("state %q without a VPN", h.State())
	}

	// Limits, queue sizes, folders and slow mode apply live, to the same engine.
	live := w
	live.Queue = settings.Queue{MaxActiveDownloads: 7, MaxActiveSeeds: 9}
	live.Speed.DownloadLimitKBs, live.Speed.UploadLimitKBs = 100, 50
	inc := t.TempDir()
	live.Downloads.IncompleteFolder = inc
	h.Apply(live)
	if mustEngine(t, h) != first {
		t.Error("a change of limits restarted the engine")
	}
	c := first.Config()
	if c.MaxActiveDownloads != 7 || c.MaxActiveSeeds != 9 || c.DownloadLimitKBs != 100 || c.UploadLimitKBs != 50 || c.IncompleteFolder != inc {
		t.Errorf("engine config = %+v", c)
	}
	live.Speed.SlowMode = true
	h.Apply(live)
	if c := first.Config(); c.DownloadLimitKBs != 5120 || c.UploadLimitKBs != 1024 {
		t.Errorf("slow mode limits not applied: %+v", c)
	}
	h.Close()
	if _, err := h.Engine(); err == nil {
		t.Error("Close left the engine running")
	}
}

func TestHostDefaultFolderIsInTheDataFolder(t *testing.T) {
	data := t.TempDir()
	h := newHost(t, data, &testNet{})
	h.Apply(wanted(""))
	if got := mustEngine(t, h).Config().Folder; got != filepath.Join(data, "downloads") {
		t.Errorf("folder %s", got)
	}
}

func TestHostReportsWhyTheEngineCantStart(t *testing.T) {
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	port := busy.Addr().(*net.TCPAddr).Port
	h := newHost(t, t.TempDir(), &testNet{})
	h.tune = func(c *engine.Config) {
		c.ListenPort, c.ListenHost = port, "127.0.0.1"
		c.DHT, c.PEX = false, false
	}
	h.Apply(wanted(t.TempDir()))
	_, err = h.Engine()
	if !errors.Is(err, ErrNotRunning) || !strings.Contains(err.Error(), fmt.Sprintf("can't listen on TCP port %d", port)) {
		t.Errorf("a busy port: %v", err)
	}
	// It's the port, not the VPN: with no VPN set up the top bar still says
	// "No VPN", and the problem names the port.
	if h.State() != VPNNone {
		t.Errorf("a busy port shows the VPN as %q", h.State())
	}
	if problem, busy := h.Problem(); !busy || !strings.Contains(problem, fmt.Sprintf("port %d", port)) {
		t.Errorf("the problem: %q, port busy %v", problem, busy)
	}
	// Once the port is free, the engine runs and the problem is gone.
	busy.Close()
	h.Apply(wanted(t.TempDir()))
	if problem, _ := h.Problem(); problem != "" {
		t.Errorf("still a problem with the port free: %q", problem)
	}
}

// The torrents survive the host (the server) restarting.
func TestHostKeepsTorrentsAcrossARestart(t *testing.T) {
	data := t.TempDir()
	w := wanted(t.TempDir())
	h := newHost(t, data, &testNet{})
	h.Apply(w)
	hash := hashOf(77)
	if _, err := mustEngine(t, h).Add(engine.AddRequest{Magnet: magnetOf(hash), Category: "tv", Stopped: true}); err != nil {
		t.Fatal(err)
	}
	h.Close()
	h2 := newHost(t, data, &testNet{})
	h2.Apply(w)
	ts := mustEngine(t, h2).List()
	if len(ts) != 1 || ts[0].Hash != hash || ts[0].Category != "tv" || ts[0].State != engine.StatePaused {
		t.Errorf("after a restart: %+v", ts)
	}
	if _, err := os.Stat(filepath.Join(data, "engine", "state.db")); err != nil {
		t.Errorf("the records aren't in the data folder's engine folder: %v", err)
	}
}
