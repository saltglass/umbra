package auth

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/saltglass/umbra/internal/settings"
	"github.com/saltglass/umbra/internal/store"
	"github.com/saltglass/umbra/internal/store/storetest"
)

const testLaunch = "launch-token-0123456789abcdef0123456789"

// A ticket is good once, for 30 seconds, and only while a launch token is
// set; at most 8 wait at once, a ninth pushing out the oldest.
func TestDesktopTickets(t *testing.T) {
	storetest.Each(t, func(t *testing.T, db *store.Store) {
		f := newFixture(t, db)
		start := func(ticket string) string {
			t.Helper()
			token, err := f.auth.StartDesktopSession(ticket)
			if err != nil {
				t.Fatal(err)
			}
			return token
		}
		ticket := func() string {
			t.Helper()
			tk, err := f.auth.NewDesktopTicket()
			if err != nil {
				t.Fatal(err)
			}
			return tk
		}

		t.Run("nothing without a launch token", func(t *testing.T) {
			if token := start(ticket()); token != "" {
				t.Errorf("a ticket worked with no launch token: %q", token)
			}
		})

		f.auth.SetLaunchToken(testLaunch)
		t.Run("once and only once", func(t *testing.T) {
			tk := ticket()
			if len(tk) != 43 { // 32 bytes, URL-safe base64 without padding
				t.Errorf("ticket %q is %d characters", tk, len(tk))
			}
			token := start(tk)
			if token == "" || token == tk {
				t.Fatalf("first use: %q", token)
			}
			if again := start(tk); again != "" {
				t.Error("a ticket worked twice")
			}
			if start("") != "" || start("made-up") != "" {
				t.Error("a made-up ticket worked")
			}
		})
		t.Run("expires after 30 seconds", func(t *testing.T) {
			tk := ticket()
			f.advance(DesktopTicketLife - time.Second)
			if start(tk) == "" {
				t.Error("refused within its 30 seconds")
			}
			tk = ticket()
			f.advance(DesktopTicketLife)
			if start(tk) != "" {
				t.Error("an expired ticket worked")
			}
		})
		t.Run("at most 8 wait", func(t *testing.T) {
			first := ticket()
			var rest []string
			for range maxDesktopTickets {
				rest = append(rest, ticket())
			}
			if start(first) != "" {
				t.Error("the oldest ticket survived a ninth")
			}
			for _, tk := range rest {
				if start(tk) == "" {
					t.Error("a newer ticket was dropped")
				}
			}
		})
		t.Run("turned off again", func(t *testing.T) {
			tk := ticket()
			f.auth.SetLaunchToken("")
			if start(tk) != "" {
				t.Error("a ticket worked after the launch token was removed")
			}
		})
	})
}

// A desktop session is the launch owner, from loopback only; it lives in
// memory alone (not in the database, so not in a backup, and unknown to
// a new Service: dies with the process), and signing out ends it.
func TestDesktopSessions(t *testing.T) {
	storetest.Each(t, func(t *testing.T, db *store.Store) {
		ctx := context.Background()
		f := newFixture(t, db)
		f.saveSecurity(t, func(u *settings.SecurityUpdate) { u.TrustedProxies = []string{"127.0.0.2"} })
		f.auth.SetLaunchToken(testLaunch)
		tk, err := f.auth.NewDesktopTicket()
		if err != nil {
			t.Fatal(err)
		}
		token, err := f.auth.StartDesktopSession(tk)
		if err != nil || token == "" {
			t.Fatalf("start: %q %v", token, err)
		}
		withCookie := func(remote string) *http.Request {
			r := newReq(remote)
			r.AddCookie(&http.Cookie{Name: SessionCookie, Value: token})
			return r
		}

		for _, remote := range []string{"127.0.0.1:1", "[::1]:1"} {
			ri := probe(t, f, withCookie(remote))
			if ri.Identity == nil || ri.Identity.Via != ViaLaunch || !ri.Identity.Desktop || ri.Identity.User != nil {
				t.Errorf("%s: got %+v", remote, ri.Identity)
			}
		}
		for _, remote := range []string{"192.168.1.50:1", "203.0.113.9:1"} {
			if ri := probe(t, f, withCookie(remote)); ri.Identity != nil {
				t.Errorf("from %s: got %+v", remote, ri.Identity)
			}
		}
		r := withCookie("127.0.0.2:1") // a trusted proxy on loopback, forwarding an outsider
		r.Header.Set("X-Forwarded-For", "203.0.113.9")
		if ri := probe(t, f, r); ri.Identity != nil {
			t.Errorf("forwarded from elsewhere: got %+v", ri.Identity)
		}

		n, err := db.DB.NewSelect().Model((*session)(nil)).Count(ctx)
		if err != nil || n != 0 {
			t.Errorf("sessions in the database: %d, %v", n, err)
		}
		fresh := &fixture{db: db, settings: f.settings, auth: New(db, f.settings, f.auth.logger), clock: f.clock}
		fresh.auth.SetLaunchToken(testLaunch)
		if ri := probe(t, fresh, withCookie("127.0.0.1:1")); ri.Identity != nil {
			t.Errorf("a new Service (Umbra restarted) knows it: %+v", ri.Identity)
		}

		// With the launch token gone the cookie means nothing.
		f.auth.SetLaunchToken("")
		if ri := probe(t, f, withCookie("127.0.0.1:1")); ri.Identity != nil {
			t.Errorf("without a launch token: %+v", ri.Identity)
		}
		f.auth.SetLaunchToken(testLaunch)

		if err := f.auth.Logout(ctx, token); err != nil {
			t.Fatal(err)
		}
		if ri := probe(t, f, withCookie("127.0.0.1:1")); ri.Identity != nil {
			t.Errorf("after signing out: %+v", ri.Identity)
		}
	})
}

// Desktop sessions are capped, the oldest going first.
func TestDesktopSessionsAreCapped(t *testing.T) {
	storetest.Each(t, func(t *testing.T, db *store.Store) {
		f := newFixture(t, db)
		f.auth.SetLaunchToken(testLaunch)
		var tokens []string
		for range maxDesktopSessions + 1 {
			f.advance(time.Second)
			tk, _ := f.auth.NewDesktopTicket()
			token, err := f.auth.StartDesktopSession(tk)
			if err != nil || token == "" {
				t.Fatal(err)
			}
			tokens = append(tokens, token)
		}
		if f.auth.isDesktopSession(tokens[0]) {
			t.Error("the oldest session survived")
		}
		for _, token := range tokens[1:] {
			if !f.auth.isDesktopSession(token) {
				t.Error("a newer session was dropped")
			}
		}
	})
}

// With a launch token set, only this computer's own name for the port the
// request came in on is answered; anything else gets 421. Without one,
// every Host passes as before.
func TestCheckHost(t *testing.T) {
	storetest.Each(t, func(t *testing.T, db *store.Store) {
		f := newFixture(t, db)
		h := f.auth.CheckHost(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusTeapot)
		}))
		code := func(local, host string) int {
			r := httptest.NewRequest("GET", "/ping", nil)
			r.Host = host
			if local != "" {
				addr, err := net.ResolveTCPAddr("tcp", local)
				if err != nil {
					t.Fatal(err)
				}
				r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, addr))
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r)
			return rec.Code
		}

		if c := code("0.0.0.0:7979", "umbra.example.com"); c != http.StatusTeapot {
			t.Errorf("no launch token: %d", c)
		}
		if c := code("", "anything"); c != http.StatusTeapot {
			t.Errorf("no launch token, no listener: %d", c)
		}

		f.auth.SetLaunchToken(testLaunch)
		for _, c := range []struct {
			local, host string
			ok          bool
		}{
			{"127.0.0.1:41234", "127.0.0.1:41234", true},
			{"127.0.0.1:41234", "localhost:41234", true},
			{"127.0.0.1:41234", "LOCALHOST:41234", true},
			{"[::1]:41234", "[::1]:41234", true},
			{"[::1]:41234", "localhost:41234", true},
			{"127.0.0.1:41234", "[::1]:41234", false}, // not listening on IPv6
			{"127.0.0.1:41234", "127.0.0.1:7979", false},
			{"127.0.0.1:41234", "127.0.0.1", false},
			{"127.0.0.1:41234", "localhost", false},
			{"127.0.0.1:41234", "evil.example:41234", false}, // DNS rebinding
			{"127.0.0.1:41234", "127.0.0.1.evil.example:41234", false},
			{"127.0.0.1:41234", "", false},
			{"", "127.0.0.1:41234", false}, // no listener to check against
		} {
			want := http.StatusMisdirectedRequest
			if c.ok {
				want = http.StatusTeapot
			}
			if got := code(c.local, c.host); got != want {
				t.Errorf("listening on %s, Host %q: %d, want %d", c.local, c.host, got, want)
			}
		}
	})
}
