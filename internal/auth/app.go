package auth

import (
	"crypto/subtle"
	"errors"
	"sync"
	"time"
)

// ErrWrongAppPassword means an app sent a password that isn't the app
// password.
var ErrWrongAppPassword = errors.New("wrong app password")

// appFailureLogEvery limits the warning for wrong app passwords to one per
// address per minute: an app left with an old one fails every few seconds.
const appFailureLogEvery = time.Minute

// CheckAppPassword checks what an app that speaks qBittorrent's API sent
// as its password (any username goes with it: the password is the
// secret). The app password opens only the qBittorrent API; the account's
// own password and the API key don't open it (Dan, 2026-10-30).
//
// Unlike password sign-in, wrong attempts lock nobody out. The app
// password is 128 random bits, which no number of guesses finds, while a
// lockout would hit innocent apps: apps on one host (Radarr, Sonarr,
// Prowlarr) share its address, so one left with an old password would
// lock out the others, as qBittorrent's own ban does.
func (s *Service) CheckAppPassword(password string, c Client) error {
	want := s.settings.Security().AppPassword
	if want != "" && subtle.ConstantTimeCompare([]byte(password), []byte(want)) == 1 {
		return nil
	}
	if s.appFailures.due(c.IP, s.now()) {
		s.logger.Warn("an app sent the wrong app password (Settings → Security has the right one)", "ip", c.IP)
	}
	return ErrWrongAppPassword
}

// failureLog remembers when each address's wrong app password was last
// logged.
type failureLog struct {
	mu   sync.Mutex
	last map[string]time.Time
}

// due says whether a failure from ip should be logged now, and notes it.
func (f *failureLog) due(ip string, now time.Time) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.last == nil || len(f.last) >= maxLimiterKeys {
		f.last = map[string]time.Time{}
	}
	if t, ok := f.last[ip]; ok && now.Sub(t) < appFailureLogEvery {
		return false
	}
	f.last[ip] = now
	return true
}
