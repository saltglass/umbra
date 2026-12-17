package torrents

import (
	"context"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/saltglass/umbra/internal/engine/vpntest"
	"github.com/saltglass/umbra/internal/secrets"
	"github.com/saltglass/umbra/internal/settings"
	"github.com/saltglass/umbra/internal/store/storetest"
)

// failoverRig is a Service behind saved VPNs talking to a vpnWorld, with
// its clock in the test's hands.
type failoverRig struct {
	t     *testing.T
	w     *vpnWorld
	s     *Service
	st    *settings.Service
	now   time.Time
	watch failoverWatch
	// modes is every engine mode the host ran with, in order.
	modes []engineMode
}

func newFailoverRig(t *testing.T) *failoverRig {
	t.Helper()
	box, _ := secrets.New("test-secret-key-0123456789")
	st, err := settings.New(context.Background(), storetest.New(t), box, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	d := st.Downloads()
	d.Folder = t.TempDir()
	if _, err := st.SaveDownloads(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	r := &failoverRig{t: t, w: newVPNWorld(t), st: st, now: time.Date(2026, 11, 5, 14, 0, 0, 0, time.UTC)}
	r.s = NewService(t.TempDir(), st, slog.New(slog.DiscardHandler))
	r.s.Host = r.w.host(t, t.TempDir(), &testNet{})
	r.s.now = func() time.Time { return r.now }
	return r
}

// good is a config for the world's VPN server; dead one for a server that
// isn't there (it stays connecting).
func (r *failoverRig) good() string { return r.w.config() }
func (r *failoverRig) dead() string {
	return r.w.server.ConfigText(r.w.keys, "127.0.0.1:"+fmt.Sprint(vpntest.FreeUDPPort(r.t)))
}

func (r *failoverRig) add(name, text string, port int) settings.VPNProfile {
	r.t.Helper()
	p, err := r.st.AddVPN(context.Background(), name, text, port)
	if err != nil {
		r.t.Fatal(err)
	}
	return p
}

// apply does what Service.Run does when the settings change.
func (r *failoverRig) apply() {
	r.s.Apply(WantedFrom(r.st))
	r.s.mu.Lock()
	r.modes = append(r.modes, r.s.plan.mode)
	r.s.mu.Unlock()
}

// after moves the clock on and looks, as the Run loop's ticker does; a
// switch is applied as Run would.
func (r *failoverRig) after(d time.Duration) {
	r.now = r.now.Add(d)
	before := r.st.VPN().Active
	r.s.checkFailover(context.Background(), &r.watch)
	if r.st.VPN().Active != before {
		r.apply()
	}
}

func (r *failoverRig) inUse() string {
	p, _ := r.st.VPN().Current()
	return p.Name
}

// Down for the time set, it switches to the next, which then runs on its
// own forwarded port; not a moment before; and a VPN that works is left.
func TestSwitchingToTheNextVPNWhenDown(t *testing.T) {
	r := newFailoverRig(t)
	r.add("A", r.dead(), 51001)
	r.add("B", r.good(), 51002)
	if err := r.st.SetVPNFailover(context.Background(), true, 5); err != nil {
		t.Fatal(err)
	}
	r.apply()
	if got := r.s.State(); got != VPNConnecting {
		t.Fatalf("A's state = %q", got)
	}
	r.after(0)
	r.after(4*time.Minute + 59*time.Second)
	if r.inUse() != "A" {
		t.Fatal("switched before the wait was over")
	}
	r.after(time.Second)
	if r.inUse() != "B" {
		t.Fatalf("after 5 minutes down, %s is in use", r.inUse())
	}
	sw := r.st.VPN().LastSwitch
	if sw == nil || sw.FromName != "A" || sw.ToName != "B" || sw.Minutes != 5 || !sw.At.Equal(r.now) {
		t.Errorf("last switch = %+v", sw)
	}
	waitHostState(t, r.s.Host, VPNConnected, 15*time.Second)
	// The engine is started again behind B in the background, a moment
	// after the VPN reads connected: wait for it to listen on B's port
	// (as TestHostListensOnThePortTheVPNForwards does), not just look once.
	port := 0
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if port = mustEngine(t, r.s.Host).Port(); port == 51002 {
			break
		}
	}
	if port != 51002 {
		t.Errorf("behind B the engine listens on %d, want B's port 51002", port)
	}
	// B works: it is left in use however long it runs.
	for range 3 {
		r.after(10 * time.Minute)
	}
	if r.inUse() != "B" {
		t.Errorf("a VPN that works was left for %s", r.inUse())
	}
}

// With every saved VPN failing it goes round the list, one wait each, for
// ever, and the engine never once gets the computer's network.
func TestSwitchingGoesRoundTheListAndNeverLeavesTheVPN(t *testing.T) {
	r := newFailoverRig(t)
	r.add("A", r.dead(), 0)
	r.add("B", r.dead(), 0)
	r.add("C", r.dead(), 0)
	if err := r.st.SetVPNFailover(context.Background(), true, 2); err != nil {
		t.Fatal(err)
	}
	r.apply()
	r.after(0)
	var seen []string
	for range 7 {
		r.after(time.Minute)
		r.after(time.Minute)
		seen = append(seen, r.inUse())
		if st := r.s.State(); st != VPNConnecting && st != VPNDown {
			t.Fatalf("state %q while every VPN is down", st)
		}
	}
	if want := "[B C A B C A B]"; fmt.Sprint(seen) != want {
		t.Errorf("went %v, want %s", seen, want)
	}
	for i, m := range r.modes {
		if m != modeVPN {
			t.Errorf("engine %d ran in mode %d, not behind a VPN", i, m)
		}
	}
}

// Off, or with nowhere else to go, it never switches; a VPN put in use by
// hand gets its own full wait.
func TestSwitchingOnlyWhenOnAndThereIsAnother(t *testing.T) {
	r := newFailoverRig(t)
	r.add("A", r.dead(), 0)
	r.apply()
	r.after(0)
	r.after(time.Hour)
	if r.inUse() != "A" {
		t.Fatal("switched with switching off")
	}
	if err := r.st.SetVPNFailover(context.Background(), true, 5); err != nil {
		t.Fatal(err)
	}
	r.after(time.Hour)
	if r.inUse() != "A" || r.st.VPN().LastSwitch != nil {
		t.Fatal("switched with only one VPN saved")
	}

	r.add("B", r.dead(), 0)
	r.after(time.Minute)
	if r.inUse() != "B" {
		t.Fatalf("with switching on and a second VPN, %s is still in use", r.inUse())
	}
	// The person chose A meanwhile: the count starts again for it.
	if err := r.st.UseVPN(context.Background(), r.st.VPN().Saved[0].ID); err != nil {
		t.Fatal(err)
	}
	r.apply()
	r.after(4 * time.Minute)
	if r.inUse() != "A" {
		t.Errorf("switched %s after 4 minutes of A being down", r.inUse())
	}
}

// While the engine hasn't caught up with a VPN just put in use, switching
// waits rather than counting from what it can't see.
func TestSwitchingWaitsForTheEngine(t *testing.T) {
	r := newFailoverRig(t)
	r.add("A", r.good(), 0)
	r.add("B", r.dead(), 0)
	if err := r.st.SetVPNFailover(context.Background(), true, 1); err != nil {
		t.Fatal(err)
	}
	r.apply()
	waitHostState(t, r.s.Host, VPNConnected, 15*time.Second)
	if err := r.st.UseVPN(context.Background(), r.st.VPN().Saved[1].ID); err != nil {
		t.Fatal(err)
	}
	// Not applied yet: the host still runs A.
	if _, known := r.s.vpnTrouble(r.st.VPN().Active); known {
		t.Error("switching thinks it knows about a VPN the engine isn't running")
	}
	r.after(time.Hour)
	if r.inUse() != "B" {
		t.Error("switched away from a VPN the engine hasn't started yet")
	}
}

// The computer sleeps for hours with switching on (the Mac's lid closed
// overnight). Asleep is not down: the hours don't count towards the wait,
// because switching's clock (like Go's on macOS) stops during sleep and it
// only counts from when the kill switch says down. On waking, the VPN in use
// gets a new session within seconds, and is kept.
func TestALongSleepIsNotALongOutage(t *testing.T) {
	r := newFailoverRig(t)
	r.add("A", r.good(), 0)
	r.add("B", r.good(), 0)
	if err := r.st.SetVPNFailover(context.Background(), true, 1); err != nil {
		t.Fatal(err)
	}
	r.apply()
	waitHostState(t, r.s.Host, VPNConnected, 15*time.Second)
	r.after(0)

	// Asleep: the server forgets the session, the calendar moves on 9 hours,
	// and switching's own clock doesn't move.
	r.w.server.Stop()
	r.w.server.Start()
	r.w.slept.Add(int64(9 * time.Hour))

	// Awake: switching keeps looking, its clock in step with the real one,
	// while the tunnel makes a new session.
	sawDown := false
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		r.after(100 * time.Millisecond)
		if r.inUse() != "A" {
			t.Fatalf("switched to %s on waking", r.inUse())
		}
		if r.s.State() != VPNConnected {
			sawDown = true
		} else if sawDown {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !sawDown {
		t.Error("after 9 hours asleep the VPN never stopped saying connected")
	}
	waitHostState(t, r.s.Host, VPNConnected, 5*time.Second)
	r.after(failoverEvery)
	if r.inUse() != "A" || r.st.VPN().LastSwitch != nil {
		t.Errorf("a sleep made it switch: %s in use, last switch %+v", r.inUse(), r.st.VPN().LastSwitch)
	}
}
