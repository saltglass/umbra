package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Signing a desktop app's window in (umbra-desktop; its docs/m0-plan.md, A1).
//
// The app that started Umbra holds the launch token, but its window shows
// the web page, and a web page can't send a header on every request. So
// the app swaps its token for a ticket, and opens /desktop/start with it;
// that page swaps the ticket for a session cookie. The session is a
// desktop session: the launch owner (ViaLaunch), with no account. All of
// this is off unless a launch token is set.
//
//   - A ticket is 32 random bytes, good once, for 30 seconds. At most
//     maxDesktopTickets are waiting at once; a new one pushes out the
//     oldest.
//   - A desktop session lives only in this process's memory: never in the
//     database, so never in a backup, and gone when Umbra stops.

// DesktopTicketLife is how long a ticket can be used for.
const DesktopTicketLife = 30 * time.Second

// maxDesktopTickets caps the tickets waiting to be used. The app asks for
// one each time it opens a window, and uses it at once.
const maxDesktopTickets = 8

// maxDesktopSessions caps the desktop sessions kept, the oldest going
// first. Each opening of the app's window makes one, and they don't
// expire by time (see desktopState), so this bounds the memory of a
// helper left running for months. A window still open on a session this
// old would have to be opened again from the app.
const maxDesktopSessions = 64

type desktopTicket struct {
	hash    [32]byte // the ticket's SHA-256; the ticket itself isn't kept
	expires time.Time
}

// desktopState holds the tickets and desktop sessions, in memory only.
//
// A desktop session has no expiry of its own: it lasts as long as this
// Umbra runs (the app stops and starts its helper with itself), or
// until signed out. An expiry would only hurt: a window left open over a
// long weekend would land on the sign-in page, which the app's owner,
// who may have no account, can't use. The cookie that carries it is a
// browser-session cookie, so the window forgets it too when it closes.
type desktopState struct {
	mu      sync.Mutex
	tickets []desktopTicket // oldest first
	// sessions maps each session token's hash to when it began.
	sessions map[string]time.Time
}

// LaunchTokenSet reports whether UMBRA_LAUNCH_TOKEN is in force. While it
// is, the bypass list is ignored and the Host header is checked.
func (s *Service) LaunchTokenSet() bool { return s.launchToken.Load() != nil }

// NewDesktopTicket makes a ticket for /desktop/start. The caller must
// already have checked that the request came with the launch token.
func (s *Service) NewDesktopTicket() (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	ticket := base64.RawURLEncoding.EncodeToString(raw[:])
	now := s.now()

	d := &s.desktop
	d.mu.Lock()
	defer d.mu.Unlock()
	d.dropExpiredTicketsLocked(now)
	if len(d.tickets) >= maxDesktopTickets {
		d.tickets = d.tickets[len(d.tickets)-maxDesktopTickets+1:]
	}
	d.tickets = append(d.tickets, desktopTicket{hash: sha256.Sum256([]byte(ticket)), expires: now.Add(DesktopTicketLife)})
	return ticket, nil
}

// StartDesktopSession uses up a ticket and returns a new desktop
// session's token, or "" if the ticket is unknown, used or expired, or no
// launch token is set.
func (s *Service) StartDesktopSession(ticket string) (string, error) {
	if !s.LaunchTokenSet() || ticket == "" {
		return "", nil
	}
	want := sha256.Sum256([]byte(ticket))
	now := s.now()

	d := &s.desktop
	d.mu.Lock()
	defer d.mu.Unlock()
	d.dropExpiredTicketsLocked(now)
	// Every waiting ticket is compared, in constant time, so how long this
	// takes says nothing about which one (if any) was close.
	found := -1
	for i, t := range d.tickets {
		if subtle.ConstantTimeCompare(t.hash[:], want[:]) == 1 {
			found = i
		}
	}
	if found < 0 {
		return "", nil
	}
	d.tickets = append(d.tickets[:found], d.tickets[found+1:]...)

	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(raw[:])
	if d.sessions == nil {
		d.sessions = map[string]time.Time{}
	}
	if len(d.sessions) >= maxDesktopSessions {
		oldest, first := "", time.Time{}
		for k, began := range d.sessions {
			if oldest == "" || began.Before(first) {
				oldest, first = k, began
			}
		}
		delete(d.sessions, oldest)
	}
	d.sessions[hashToken(token)] = now
	return token, nil
}

// dropExpiredTicketsLocked forgets tickets past their 30 seconds. Caller
// holds mu.
func (d *desktopState) dropExpiredTicketsLocked(now time.Time) {
	keep := d.tickets[:0]
	for _, t := range d.tickets {
		if now.Before(t.expires) {
			keep = append(keep, t)
		}
	}
	d.tickets = keep
}

// isDesktopSession reports whether token is a live desktop session.
func (s *Service) isDesktopSession(token string) bool {
	if token == "" {
		return false
	}
	d := &s.desktop
	d.mu.Lock()
	defer d.mu.Unlock()
	_, ok := d.sessions[hashToken(token)]
	return ok
}

// endDesktopSession forgets a desktop session (signing out).
func (s *Service) endDesktopSession(token string) {
	d := &s.desktop
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.sessions, hashToken(token))
}

// CheckHost refuses, with 421 Misdirected Request, any request whose Host
// header isn't this computer's own address for the port the request came
// in on: 127.0.0.1:<port> or localhost:<port> (and [::1]:<port> when
// listening on IPv6's loopback). It does this only while a launch token is
// set; otherwise every request passes as before.
//
// This stops DNS rebinding: a web page in the person's browser at
// evil.example can point that name at 127.0.0.1 and send requests to the
// helper, but the browser still says Host: evil.example.
//
// The port is the one the connection really arrived on (UMBRA_LISTEN may
// ask for any free port), never one from configuration.
func (s *Service) CheckHost(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.LaunchTokenSet() || hostAllowed(r) {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusMisdirectedRequest)
		_, _ = w.Write([]byte("Misdirected request: this Umbra answers only at 127.0.0.1 or localhost.\n"))
	})
}

func hostAllowed(r *http.Request) bool {
	local, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if !ok {
		return false // not from a real listener: refuse rather than guess
	}
	host, port, err := net.SplitHostPort(local.String())
	if err != nil {
		return false
	}
	allowed := []string{"127.0.0.1:" + port, "localhost:" + port}
	if ip := net.ParseIP(host); ip != nil && ip.To4() == nil && ip.IsLoopback() {
		allowed = append(allowed, "[::1]:"+port)
	}
	got := strings.ToLower(r.Host)
	for _, a := range allowed {
		if got == a {
			return true
		}
	}
	return false
}
