package notify

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/saltglass/umbra/internal/engine"
	"github.com/saltglass/umbra/internal/secrets"
	"github.com/saltglass/umbra/internal/settings"
	"github.com/saltglass/umbra/internal/store/storetest"
	"github.com/saltglass/umbra/internal/torrents"
)

// fakeSource is a torrent list and engine state that tests change.
type fakeSource struct {
	mu   sync.Mutex
	list []engine.Status
	tr   torrents.Transfer
}

func (f *fakeSource) Torrents() []engine.Status {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]engine.Status(nil), f.list...)
}

func (f *fakeSource) Transfer() torrents.Transfer {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.tr
}

func (f *fakeSource) set(change func(*fakeSource)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change(f)
}

// watching is a Watcher on a fake source, with email on and a clock the test
// moves. It doesn't send: tests read what it queued.
type watching struct {
	t   *testing.T
	w   *Watcher
	src *fakeSource
	now time.Time
}

func newWatching(t *testing.T, change func(*settings.Notifications)) *watching {
	t.Helper()
	ctx := context.Background()
	box, _ := secrets.New("test-secret-key-0123456789")
	st, err := settings.New(ctx, storetest.New(t), box, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	n := settings.DefaultNotifications()
	n.Enabled, n.Host, n.From, n.To = true, "localhost", "umbra@example.com", "dan@example.com"
	if change != nil {
		change(&n)
	}
	if _, err := st.SaveNotifications(ctx, settings.NotificationsUpdate{Notifications: n}); err != nil {
		t.Fatal(err)
	}
	src := &fakeSource{tr: torrents.Transfer{VPN: torrents.VPNNone, FreeSpace: 100 << 30, LowSpace: 5 << 30}}
	wa := &watching{t: t, src: src, now: time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)}
	wa.w = NewWatcher(st, src, &Mailer{Network: engine.LoopbackNetwork{}}, slog.New(slog.DiscardHandler))
	wa.w.now = func() time.Time { return wa.now }
	return wa
}

// look moves the clock on and has the Watcher look once.
func (wa *watching) look(after time.Duration) {
	wa.now = wa.now.Add(after)
	wa.w.look()
}

// queued takes what the Watcher queued since last time.
func (wa *watching) queued() []email {
	var out []email
	for {
		select {
		case e := <-wa.w.queue:
			out = append(out, e)
		default:
			return out
		}
	}
}

func (wa *watching) wantOne(subject string, body ...string) {
	wa.t.Helper()
	got := wa.queued()
	if len(got) != 1 || got[0].subject != subject {
		wa.t.Fatalf("want one email %q, got %+v", subject, got)
	}
	for _, b := range body {
		if !strings.Contains(got[0].body, b) {
			wa.t.Errorf("%q isn't in the email:\n%s", b, got[0].body)
		}
	}
}

func (wa *watching) wantNone(why string) {
	wa.t.Helper()
	if got := wa.queued(); len(got) != 0 {
		wa.t.Errorf("%s: emailed %+v", why, got)
	}
}

func downloading(hash, name string) engine.Status {
	return engine.Status{Hash: hash, Name: name, State: engine.StateDownloading, Size: 4 << 30, Left: 1 << 30, Downloaded: 3 << 30, SavePath: "/downloads/movies", Category: "movies"}
}

func done(s engine.Status) engine.Status {
	s.State, s.Left, s.Downloaded = engine.StateSeeding, 0, s.Size
	return s
}

func TestAFinishedDownloadIsEmailedOnce(t *testing.T) {
	wa := newWatching(t, nil)
	a, b, c := downloading("a", "Film.A.2020"), downloading("b", "Film.B.2021"), downloading("c", "Film.C.2022")
	seeding := done(downloading("s", "Already.Seeding"))
	wa.src.set(func(f *fakeSource) { f.list = []engine.Status{a, b, c, seeding} })
	wa.look(0)
	wa.wantNone("starting up")

	wa.src.set(func(f *fakeSource) { f.list = []engine.Status{done(a), b, c, seeding} })
	wa.look(5 * time.Second)
	wa.wantOne("Umbra: Film.A.2020 finished", "Film.A.2020 finished downloading.", "Size: 4.0 GB", "Folder: /downloads/movies", "Category: movies")
	wa.look(5 * time.Second)
	wa.wantNone("still finished")

	// Two at once make one email.
	wa.src.set(func(f *fakeSource) { f.list = []engine.Status{done(a), done(b), done(c), seeding} })
	wa.look(5 * time.Second)
	wa.wantOne("Umbra: 2 downloads finished", "Film.B.2021", "Film.C.2022")

	// One whose files were found on disk downloaded nothing: not a download
	// finishing (switching from qBittorrent adds hundreds of these).
	found := downloading("f", "Found.On.Disk")
	found.State, found.Downloaded = engine.StateChecking, 0
	wa.src.set(func(f *fakeSource) { f.list = append(f.list, found) })
	wa.look(5 * time.Second)
	found.State, found.Left = engine.StateSeeding, 0
	wa.src.set(func(f *fakeSource) { f.list[len(f.list)-1] = found })
	wa.look(5 * time.Second)
	wa.wantNone("files found on disk")
}

func TestATorrentInTroubleIsEmailedOnceUntilItClears(t *testing.T) {
	wa := newWatching(t, nil)
	a := downloading("a", "Film.A.2020")
	wa.src.set(func(f *fakeSource) { f.list = []engine.Status{a} })
	wa.look(0)

	bad := a
	bad.State, bad.Message = engine.StateError, "its folder can't be written: permission denied"
	wa.src.set(func(f *fakeSource) { f.list = []engine.Status{bad} })
	wa.look(5 * time.Second)
	wa.wantOne("Umbra: a problem with Film.A.2020", "Its folder can't be written: permission denied.")
	wa.look(5 * time.Second)
	wa.wantNone("the same error")

	// Cleared, then missing its files: told again.
	missing := done(a)
	wa.src.set(func(f *fakeSource) { f.list = []engine.Status{missing} })
	wa.look(5 * time.Second)
	wa.wantOne("Umbra: Film.A.2020 finished")
	missing.State, missing.Message = engine.StateMissingFiles, "The files aren't in /downloads/movies any more: they were moved or deleted outside Umbra."
	wa.src.set(func(f *fakeSource) { f.list = []engine.Status{missing} })
	wa.look(5 * time.Second)
	wa.wantOne("Umbra: a problem with Film.A.2020", "moved or deleted outside Umbra.")
}

func TestTheVPNIsEmailedAfterFiveMinutesDownAndWhenBack(t *testing.T) {
	wa := newWatching(t, nil)
	vpn := func(state string) { wa.src.set(func(f *fakeSource) { f.tr.VPN = state }) }
	vpn(torrents.VPNConnected)
	wa.look(0)

	// A short drop sends nothing, either way.
	vpn(torrents.VPNDown)
	wa.look(5 * time.Second)
	wa.look(4 * time.Minute)
	vpn(torrents.VPNConnected)
	wa.look(5 * time.Second)
	wa.wantNone("a short drop")

	vpn(torrents.VPNDown)
	wa.look(5 * time.Second)
	wa.look(4 * time.Minute)
	vpn(torrents.VPNConnecting) // reconnecting, and still nothing through
	wa.look(time.Minute)
	wa.wantOne("Umbra: the VPN is down", "down for 5 minutes", "every torrent is stopped")
	wa.look(time.Hour)
	wa.wantNone("still down")
	vpn(torrents.VPNConnected)
	wa.look(5 * time.Second)
	wa.wantOne("Umbra: the VPN is back", "after 1 hour 5 minutes")

	// Not connecting at all after a start is told too.
	wb := newWatching(t, nil)
	wb.src.set(func(f *fakeSource) { f.tr.VPN = torrents.VPNConnecting })
	wb.look(0)
	wb.look(5 * time.Minute)
	wb.wantOne("Umbra: the VPN is down")

	// Removing the VPN (held) is the person's doing: nothing.
	wc := newWatching(t, nil)
	wc.src.set(func(f *fakeSource) { f.tr.VPN = torrents.VPNHeld })
	wc.look(0)
	wc.look(time.Hour)
	wc.wantNone("held")
}

// A switch to another saved VPN (M9) is told once, under the VPN setting;
// one made before Umbra started isn't.
func TestAVPNSwitchIsEmailedOnce(t *testing.T) {
	const conf = "[Interface]\nPrivateKey = yAnz5TF+lXXJte14tji3zlMNq+hd2rYUIgJBgB3fBmk=\nAddress = 10.2.0.2/32\n\n" +
		"[Peer]\nPublicKey = xTIBA5rboUvnH4htodjb6e697QjLERt1NAB4mZqp8Dg=\nEndpoint = 203.0.113.1:51820\nAllowedIPs = 0.0.0.0/0\n"
	ctx := context.Background()
	setUp := func(wa *watching) (a, b settings.VPNProfile) {
		st := wa.w.settings
		a, _ = st.AddVPN(ctx, "Amsterdam", conf, 0)
		b, _ = st.AddVPN(ctx, "Zurich", conf, 0)
		return a, b
	}

	wa := newWatching(t, nil)
	a, b := setUp(wa)
	wa.look(0)
	if _, moved, err := wa.w.settings.SwitchVPN(ctx, a.ID, b.ID, 5*time.Minute, wa.now); !moved || err != nil {
		t.Fatal(moved, err)
	}
	wa.look(5 * time.Second)
	wa.wantOne("Umbra: switched VPN", "Amsterdam was down for 5 minutes", "now go through Zurich")
	wa.look(5 * time.Second)
	wa.wantNone("the same switch")
	// Chosen by hand: not told.
	_ = wa.w.settings.UseVPN(ctx, a.ID)
	wa.look(5 * time.Second)
	wa.wantNone("chosen by hand")

	// Made before Umbra started: not told.
	wb := newWatching(t, nil)
	a, b = setUp(wb)
	_, _, _ = wb.w.settings.SwitchVPN(ctx, a.ID, b.ID, 5*time.Minute, wb.now)
	wb.look(0)
	wb.look(5 * time.Second)
	wb.wantNone("a switch from before the start")

	// The VPN emails turned off: not told.
	wc := newWatching(t, func(n *settings.Notifications) { n.OnVPN = false })
	a, b = setUp(wc)
	wc.look(0)
	_, _, _ = wc.w.settings.SwitchVPN(ctx, a.ID, b.ID, 5*time.Minute, wc.now)
	wc.look(5 * time.Second)
	wc.wantNone("VPN emails off")
}

func TestEveryTorrentStoppedByAProblemIsEmailed(t *testing.T) {
	wa := newWatching(t, nil)
	wa.look(0)
	wa.src.set(func(f *fakeSource) { f.tr.Problem = "another program is using port 6881" })
	wa.look(5 * time.Second)
	wa.wantNone("a moment")
	wa.look(time.Minute)
	wa.wantOne("Umbra: every torrent is stopped", "another program is using port 6881")
	wa.look(time.Hour)
	wa.wantNone("still stopped")
}

func TestALowDiskIsEmailedOnce(t *testing.T) {
	wa := newWatching(t, nil)
	free := func(gb int64) { wa.src.set(func(f *fakeSource) { f.tr.FreeSpace = gb << 30 }) }
	wa.look(0)
	free(4)
	wa.look(5 * time.Second)
	wa.wantOne("Umbra: the disk is nearly full", "Only 4.0 GB is free", "below the 5.0 GB")
	// Up and down around the level: not again.
	free(5)
	wa.look(5 * time.Second)
	free(4)
	wa.look(5 * time.Second)
	wa.wantNone("around the level")
	// Comfortably above, then low again: told again.
	free(20)
	wa.look(5 * time.Second)
	free(3)
	wa.look(5 * time.Second)
	wa.wantOne("Umbra: the disk is nearly full")

	// Already low when Umbra starts: not told by a restart.
	wb := newWatching(t, nil)
	wb.src.set(func(f *fakeSource) { f.tr.FreeSpace = 1 << 30 })
	wb.look(0)
	wb.look(5 * time.Second)
	wb.wantNone("low at startup")
}

func TestOnlyTheChosenEmailsAreSent(t *testing.T) {
	wa := newWatching(t, func(n *settings.Notifications) {
		n.OnFinished, n.OnError, n.OnVPN, n.OnLowDisk = false, false, false, false
	})
	a := downloading("a", "Film.A.2020")
	wa.src.set(func(f *fakeSource) { f.list, f.tr.VPN = []engine.Status{a}, torrents.VPNConnected })
	wa.look(0)
	bad := done(downloading("b", "Film.B"))
	bad.State = engine.StateError
	wa.src.set(func(f *fakeSource) {
		f.list = []engine.Status{done(a), bad}
		f.tr.VPN, f.tr.FreeSpace = torrents.VPNDown, 1<<30
	})
	wa.look(5 * time.Second)
	wa.look(10 * time.Minute)
	wa.wantNone("all off")
}

// A mail server that fails is tried again; a queued email is dropped if
// email is turned off meanwhile.
func TestAFailedEmailIsTriedAgain(t *testing.T) {
	s := startSMTP(t, func(s *fakeSMTP) { s.starttls, s.failData = false, 1 })
	wa := newWatching(t, func(n *settings.Notifications) {
		n.Port, n.Security = s.port, settings.MailPlain
	})
	wa.w.mailer = mailerFor(s)
	wa.w.retries = []time.Duration{10 * time.Millisecond}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go wa.w.send(ctx)
	wa.w.queueEmail("Umbra: test", "A test.")
	deadline := time.Now().Add(5 * time.Second)
	for len(s.received()) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := s.received(); len(got) != 1 {
		t.Fatalf("after a failure, %d emails arrived", len(got))
	}
}
