package engine

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/saltglass/umbra/internal/engine/vpntest"
)

// The computer sleeps with a download running behind the VPN (the Mac app's
// lid closing). Go's clock on macOS stops during sleep, and so does
// wireguard-go's: without care, Umbra would wake up still sure its session
// was a few seconds old, and say "connected" for up to three minutes while
// the VPN server, whose clock kept going, had long thrown that session away.
//
// The sleep is acted out with the rig's calendar clock (rig.sleep), and the
// server forgetting the session by stopping and starting it. The nudge is
// set to a minute, so a quick reconnect can only be the one a sleep asks
// for. A tracker on this computer's own network (a "decoy") is added to the
// torrent: it must never hear from Umbra.
func TestVPNAfterTheComputerSleeps(t *testing.T) {
	c := makeContent(t, "Asleep.2021", contentOpts{announce: announceURL(), big: 8 << 20})
	w := newTunnelWorld(t, c)
	decoy := startTracker(t)
	rig := newVPNRig(t, w.config(), func(o *VPNOptions) { o.NudgeEvery = time.Minute })
	waitState(t, rig.vpn, VPNConnected, 15*time.Second)
	e, cfg := engineOverVPN(t, rig, engineOpts{cfg: func(c *Config) { c.DownloadLimitKBs = 400 }})
	hash, err := e.Add(AddRequest{Torrent: c.torrent, Category: cat})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.AddTrackers(hash, []string{decoy.url()}); err != nil {
		t.Fatal(err)
	}
	unstick(t, engineTorrent(e, hash), nil) // as in TestVPNEngineDownloadsThroughTheTunnel
	waitFor(t, e, hash, "some progress", 30*time.Second, func(s Status) bool { return s.Have > 100<<10 })

	// 1. A short sleep (a minute): the session is still good on both sides,
	// so nothing changes.
	gen := rig.vpn.Status().Generation
	rig.sleep(time.Minute)
	time.Sleep(time.Second)
	if st := rig.vpn.Status(); st.State != VPNConnected || st.Generation != gen {
		t.Fatalf("after a one-minute sleep: %s, generation %d -> %d", st.State, gen, st.Generation)
	}

	// 2. A long sleep, and the network is back at once on waking: the
	// server forgot the session. Umbra must notice at its next look and make
	// a new one straight away (well before wireguard-go's own retry, 15 s
	// after it sends something that gets no answer, and the minute's nudge).
	w.server.Stop()
	w.server.Start()
	rig.sleep(6 * time.Hour)
	eventuallyWithin(t, 4*time.Second, "a new session after the sleep", func() bool {
		st := rig.vpn.Status()
		return st.State == VPNConnected && st.Generation > gen
	})

	// 3. A long sleep, and the network isn't back yet on waking (the VPN
	// server can't be reached). "Connected" must go within a look or two;
	// everything stops; nothing gets through.
	waitFor(t, e, hash, "more progress", 30*time.Second, func(s Status) bool { return s.Have > 400<<10 })
	w.server.Stop()
	rig.sleep(8 * time.Hour)
	eventuallyWithin(t, time.Second, "the VPN to stop saying connected", func() bool {
		return rig.vpn.Status().State == VPNDown
	})
	if rig.vpn.Usable() {
		t.Error("the gate is open after a long sleep")
	}
	eventuallyWithin(t, 5*time.Second, "the torrent to be held", func() bool { return running(e) == 0 })
	if _, err := rig.vpn.Dial(context.Background(), "tcp", vpntest.ServerIP+":80"); !errors.Is(err, ErrVPNDown) {
		t.Errorf("Dial after the sleep: %v", err)
	}
	before := status(t, e, hash).Have
	time.Sleep(1500 * time.Millisecond)
	if got := status(t, e, hash).Have; got != before {
		t.Errorf("bytes arrived with the VPN down: %d -> %d", before, got)
	}

	// The network comes back: Umbra reconnects by itself and finishes.
	w.server.Start()
	waitState(t, rig.vpn, VPNConnected, 20*time.Second)
	waitFor(t, e, hash, "finishing after waking", 60*time.Second, func(s Status) bool { return s.Progress >= 1 })
	sameFiles(t, cfg.Folder, c)

	if n := decoy.called(c.hash); n != 0 {
		t.Errorf("a tracker on the computer's own network was reached %d times", n)
	}
	if v := rig.guard.Violations(); v != 0 {
		t.Errorf("WireGuard's socket sent beyond the VPN server %d times", v)
	}
	for _, d := range rig.guard.Destinations() {
		if d != fmt.Sprintf("127.0.0.1:%d", w.server.Port()) {
			t.Errorf("WireGuard's socket sent to %s, not the VPN server", d)
		}
	}
}
