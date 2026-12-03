package qbt

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/saltglass/umbra/internal/auth"
	"github.com/saltglass/umbra/internal/settings"
)

// Signing in. Apps get in one of these ways, all with the app password
// from Settings → Security (any username):
//
//   - auth/login with a username and password, then the SID cookie it
//     sets (autobrr, cross-seed, Homepage);
//   - HTTP Basic on every request (Radarr, Sonarr, Prowlarr);
//   - Authorization: Bearer, qBittorrent's API key (Radarr 6 can).
//
// An address in the bypass list needs none of them, as in qBittorrent.
// The account's password, the native API key and the web UI's session
// don't open this API (Dan, 2026-10-30).

// SessionCookie is the cookie auth/login sets: qBittorrent's classic name.
// (5.3 names it after its port, QBT_SID_8080; callers take whatever name
// comes back.)
const SessionCookie = "SID"

// sessionTimeout is how long an app's session lasts unused, as
// qBittorrent's default. Sessions are kept in memory: after a restart the
// apps get a 403 and sign in again, which all of them do.
const sessionTimeout = time.Hour

// maxSessions bounds memory if something signs in over and over.
const maxSessions = 10000

// sessions are the apps' signed-in sessions, by the token's hash. Each
// remembers the app password it was opened with, so a new app password
// ends every session at once.
type sessions struct {
	mu  sync.Mutex
	m   map[string]session
	now func() time.Time
}

type session struct {
	password [32]byte // the app password's hash, then
	lastSeen time.Time
}

func newSessions() *sessions {
	return &sessions{m: map[string]session{}, now: time.Now}
}

func tokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return base64.RawStdEncoding.EncodeToString(sum[:])
}

// open starts a session and returns its token.
func (s *sessions) open(appPassword string) string {
	var b [24]byte
	_, _ = rand.Read(b[:])
	token := base64.RawURLEncoding.EncodeToString(b[:])
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if len(s.m) >= maxSessions {
		s.pruneLocked(now)
	}
	s.m[tokenHash(token)] = session{password: sha256.Sum256([]byte(appPassword)), lastSeen: now}
	return token
}

// valid says token is a live session opened with the current app
// password, and keeps it alive.
func (s *sessions) valid(token, appPassword string) bool {
	if token == "" {
		return false
	}
	key := tokenHash(token)
	s.mu.Lock()
	defer s.mu.Unlock()
	se, ok := s.m[key]
	now := s.now()
	if !ok || now.Sub(se.lastSeen) > sessionTimeout || se.password != sha256.Sum256([]byte(appPassword)) {
		delete(s.m, key)
		return false
	}
	se.lastSeen = now
	s.m[key] = se
	return true
}

func (s *sessions) end(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, tokenHash(token))
}

// pruneLocked drops expired sessions, and the oldest half if that isn't
// enough. Caller holds mu.
func (s *sessions) pruneLocked(now time.Time) {
	var oldest time.Time
	for k, se := range s.m {
		if now.Sub(se.lastSeen) > sessionTimeout {
			delete(s.m, k)
		} else if oldest.IsZero() || se.lastSeen.Before(oldest) {
			oldest = se.lastSeen
		}
	}
	if len(s.m) < maxSessions {
		return
	}
	cut := oldest.Add(now.Sub(oldest) / 2)
	for k, se := range s.m {
		if se.lastSeen.Before(cut) {
			delete(s.m, k)
		}
	}
}

// errNoCredentials: the request carries no credentials of ours.
var errNoCredentials = errors.New("no credentials")

// credentials checks a request's Authorization header. It returns
// errNoCredentials when there's none (or one of another scheme), and
// auth.ErrWrongAppPassword when the password is wrong.
func (h *handlers) credentials(r *http.Request) error {
	scheme, value, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok {
		return errNoCredentials
	}
	value = strings.TrimSpace(value)
	switch strings.ToLower(scheme) {
	case "basic":
		raw, err := base64.StdEncoding.DecodeString(value)
		if err != nil {
			return auth.ErrWrongAppPassword
		}
		_, password, _ := strings.Cut(string(raw), ":")
		return h.Auth.CheckAppPassword(password, client(r))
	case "bearer":
		return h.Auth.CheckAppPassword(value, client(r))
	}
	return errNoCredentials
}

// requireAuth lets in a request with the app password (Basic or Bearer),
// a live session, or from the bypass list. Wrong credentials are refused
// even from the bypass list, so a misconfigured app gets a clear error
// instead of working by accident. The answers are qBittorrent's: 401 for
// a wrong Basic password, 403 for anything else.
func (h *handlers) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch err := h.credentials(r); {
		case err == nil:
			next.ServeHTTP(w, r)
			return
		case !errors.Is(err, errNoCredentials):
			if strings.HasPrefix(strings.ToLower(r.Header.Get("Authorization")), "basic ") {
				text(w, http.StatusUnauthorized, "Unauthorized")
			} else {
				text(w, http.StatusForbidden, "Forbidden")
			}
			return
		}
		if c, err := r.Cookie(SessionCookie); err == nil && h.sessions.valid(c.Value, h.Settings.Security().AppPassword) {
			next.ServeHTTP(w, r)
			return
		}
		if h.bypassed(r) {
			next.ServeHTTP(w, r)
			return
		}
		text(w, http.StatusForbidden, "Forbidden")
	})
}

// bypassed says the client's address is in the bypass list (the address
// as auth.Identify worked it out, trusting only trusted proxies). While a
// launch token is set (an app's private helper) the list is ignored, as in
// the native API: a list restored from a server's backup would otherwise
// open this API to every program on the computer.
func (h *handlers) bypassed(r *http.Request) bool {
	ip := auth.Info(r.Context()).ClientIP
	if !ip.IsValid() || h.Auth.LaunchTokenSet() {
		return false
	}
	for _, p := range settings.Prefixes(h.Settings.Security().BypassNetworks) {
		if p.Contains(ip.Unmap()) || p.Contains(ip) {
			return true
		}
	}
	return false
}

// login checks the app password and sets the session cookie: an empty
// 204, as qBittorrent 5.3 answers, or its 401 for a wrong password. From
// the bypass list any password is fine, as in qBittorrent.
func (h *handlers) login(w http.ResponseWriter, r *http.Request) {
	password := param(r, "password")
	if !h.bypassed(r) {
		if err := h.Auth.CheckAppPassword(password, client(r)); err != nil {
			text(w, http.StatusUnauthorized, "Unauthorized")
			return
		}
	}
	token := h.sessions.open(h.Settings.Security().AppPassword)
	http.SetCookie(w, &http.Cookie{ // #nosec G124 -- Secure follows the request scheme, as the web UI's cookie
		Name: SessionCookie, Value: token, Path: h.URLBase + "/",
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: auth.Info(r.Context()).HTTPS,
	})
	h.Logger.Debug("an app signed in to the qBittorrent API", "ip", client(r).IP, "agent", r.UserAgent())
	w.WriteHeader(http.StatusNoContent)
}

// logout ends the session and clears its cookie.
func (h *handlers) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(SessionCookie); err == nil {
		h.sessions.end(c.Value)
	}
	http.SetCookie(w, &http.Cookie{ // #nosec G124 -- as in login
		Name: SessionCookie, Value: "", Path: h.URLBase + "/", MaxAge: -1,
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: auth.Info(r.Context()).HTTPS,
	})
	text(w, http.StatusOK, "")
}

func client(r *http.Request) auth.Client {
	ip := auth.Info(r.Context()).ClientIP
	c := auth.Client{UserAgent: r.UserAgent()}
	if ip.IsValid() && ip != (netip.Addr{}) {
		c.IP = ip.String()
	}
	return c
}
