package settings

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"github.com/saltglass/umbra/internal/validation"
)

// maxNetworks caps the bypass and trusted-proxy lists; anything longer is
// almost certainly a paste mistake.
const maxNetworks = 100

// Security holds Settings → Security.
type Security struct {
	// LocalLoginEnabled allows username and password sign-in. It can only
	// be turned off while single sign-on is on and linked to the account.
	LocalLoginEnabled bool `json:"localLoginEnabled"`
	// BypassNetworks can use Umbra without signing in. Canonical CIDR form.
	BypassNetworks []string `json:"bypassNetworks"`
	// TrustedProxies are reverse proxies whose X-Forwarded-For is believed.
	// Canonical CIDR form.
	TrustedProxies []string `json:"trustedProxies"`
	// SessionDays is how long a sign-in lasts.
	SessionDays int `json:"sessionDays"`
	// APIKey is decrypted in memory and encrypted in the database.
	APIKey string `json:"-"`
	// AppPassword is what apps that speak qBittorrent's API (Radarr,
	// Sonarr, autobrr, ...) sign in with, and all it opens: not the web UI,
	// not the native API. It keeps the account's password out of their
	// settings and off the network (Dan, 2026-10-30). Encrypted in the
	// database, like the API key.
	AppPassword string `json:"-"`
	// FileDownloadsOff stops the web page handing out torrents' files
	// (M10). Stored as the opposite so that settings saved before it
	// existed, without it, read as on.
	FileDownloadsOff bool `json:"fileDownloadsOff,omitempty"`
}

// storedSecurity is the database form: the API key replaced by its
// encrypted version.
type storedSecurity struct {
	Security
	APIKeySealed      string `json:"apiKeySealed"`
	AppPasswordSealed string `json:"appPasswordSealed,omitempty"`
}

// SecurityUpdate is what the user can change. The API key and the app
// password change only through RegenerateAPIKey and RegenerateAppPassword.
type SecurityUpdate struct {
	LocalLoginEnabled bool
	BypassNetworks    []string
	TrustedProxies    []string
	SessionDays       int
	// FileDownloads, when set, turns downloading torrents' files from the
	// web page on or off (left alone when nil, for callers that don't
	// know it).
	FileDownloads *bool
	// SSOLinked says the account can sign in through single sign-on (the
	// caller knows the accounts); password sign-in can only be turned off
	// then.
	SSOLinked bool
}

// DefaultSecurity is a new install's security: password sign-in on, nobody
// bypassed, no proxies trusted, sign-ins lasting 30 days.
func DefaultSecurity() Security {
	return Security{LocalLoginEnabled: true, BypassNetworks: []string{}, TrustedProxies: []string{}, SessionDays: 30}
}

// Security returns the current security settings.
func (s *Service) Security() Security {
	s.mu.RLock()
	defer s.mu.RUnlock()
	sec := s.security
	sec.BypassNetworks = slices.Clone(sec.BypassNetworks)
	sec.TrustedProxies = slices.Clone(sec.TrustedProxies)
	return sec
}

func (s *Service) openSecurity(st storedSecurity) Security {
	sec := st.Security
	sec.APIKey = s.openSecret("apiKey", st.APIKeySealed)
	sec.AppPassword = s.openSecret(appPasswordField, st.AppPasswordSealed)
	if sec.BypassNetworks == nil {
		sec.BypassNetworks = []string{}
	}
	if sec.TrustedProxies == nil {
		sec.TrustedProxies = []string{}
	}
	return sec
}

// SaveSecurity validates and stores u, returning the saved settings.
func (s *Service) SaveSecurity(ctx context.Context, u SecurityUpdate) (Security, error) {
	var errs validation.Errors
	bypass := canonicalNetworks("bypassNetworks", u.BypassNetworks, &errs)
	proxies := canonicalNetworks("trustedProxies", u.TrustedProxies, &errs)
	if u.SessionDays < 1 || u.SessionDays > 365 {
		errs.Add("sessionDays", "Choose between 1 and 365 days.")
	}
	s.mu.Lock()
	if !u.LocalLoginEnabled && (!s.sso.Ready() || !u.SSOLinked) {
		errs.Add("localLoginEnabled", "Password sign-in can't be turned off until single sign-on is on and linked to your account.")
	}
	if err := errs.Err(); err != nil {
		s.mu.Unlock()
		return Security{}, err
	}

	next := s.security
	next.LocalLoginEnabled = u.LocalLoginEnabled
	next.BypassNetworks = bypass
	next.TrustedProxies = proxies
	next.SessionDays = u.SessionDays
	if u.FileDownloads != nil {
		next.FileDownloadsOff = !*u.FileDownloads
	}
	err := s.saveSecurityLocked(ctx, next)
	s.mu.Unlock()
	if err != nil {
		return Security{}, err
	}
	s.notify(GroupSecurity)
	return s.Security(), nil
}

// RegenerateAPIKey replaces the API key. Apps using the old one stop
// working until they're given the new one.
func (s *Service) RegenerateAPIKey(ctx context.Context) (string, error) {
	s.mu.Lock()
	next := s.security
	next.APIKey = NewAPIKey()
	err := s.saveSecurityLocked(ctx, next)
	s.mu.Unlock()
	if err != nil {
		return "", err
	}
	s.logger.Info("API key regenerated")
	s.notify(GroupSecurity)
	return next.APIKey, nil
}

// RegenerateAppPassword replaces the app password. Apps signed in with
// the old one stop working until they're given the new one.
func (s *Service) RegenerateAppPassword(ctx context.Context) (string, error) {
	s.mu.Lock()
	next := s.security
	next.AppPassword = NewAPIKey()
	err := s.saveSecurityLocked(ctx, next)
	s.mu.Unlock()
	if err != nil {
		return "", err
	}
	s.logger.Info("app password regenerated")
	s.notify(GroupSecurity)
	return next.AppPassword, nil
}

// EnableLocalLogin turns password sign-in on (UMBRA_RESET_AUTH and
// `umbra reset-auth`).
func (s *Service) EnableLocalLogin(ctx context.Context) error {
	s.mu.Lock()
	next := s.security
	next.LocalLoginEnabled = true
	err := s.saveSecurityLocked(ctx, next)
	s.mu.Unlock()
	if err == nil {
		s.notify(GroupSecurity)
	}
	return err
}

func (s *Service) saveSecurity(ctx context.Context, sec Security) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveSecurityLocked(ctx, sec)
}

// saveSecurityLocked stores sec and makes it current. Caller holds mu.
func (s *Service) saveSecurityLocked(ctx context.Context, sec Security) error {
	sealed, err := s.sealOrKeep("apiKey", sec.APIKey)
	if err != nil {
		return err
	}
	appSealed, err := s.sealOrKeep(appPasswordField, sec.AppPassword)
	if err != nil {
		return err
	}
	if err := s.put(ctx, GroupSecurity, storedSecurity{Security: sec, APIKeySealed: sealed, AppPasswordSealed: appSealed}); err != nil {
		return err
	}
	s.security = sec
	return nil
}

// appPasswordField names the app password among the stored credentials.
const appPasswordField = "appPassword"

// NewAPIKey returns a random 32-character hex key, the same shape as
// qBittorrent's and the *arr apps' keys.
func NewAPIKey() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(fmt.Sprintf("crypto/rand failed: %v", err))
	}
	return hex.EncodeToString(b[:])
}

// Prefixes parses canonical CIDR strings (as stored) into prefixes. Invalid
// entries, which validation keeps out, are skipped.
func Prefixes(list []string) []netip.Prefix {
	out := make([]netip.Prefix, 0, len(list))
	for _, s := range list {
		if p, err := netip.ParsePrefix(s); err == nil {
			out = append(out, p)
		}
	}
	return out
}

// canonicalNetworks accepts addresses ("192.168.1.5") and networks
// ("192.168.1.0/24"), and returns them in CIDR form without duplicates.
func canonicalNetworks(field string, in []string, errs *validation.Errors) []string {
	if len(in) > maxNetworks {
		errs.Add(field, fmt.Sprintf("Use at most %d entries.", maxNetworks))
		return nil
	}
	out := []string{}
	for _, raw := range in {
		v := strings.TrimSpace(raw)
		if v == "" {
			continue
		}
		var p netip.Prefix
		if strings.Contains(v, "/") {
			pp, err := netip.ParsePrefix(v)
			if err != nil {
				errs.Add(field, fmt.Sprintf("%q isn't an IP address or a network such as 192.168.1.0/24.", v))
				continue
			}
			p = pp.Masked()
		} else {
			a, err := netip.ParseAddr(v)
			if err != nil {
				errs.Add(field, fmt.Sprintf("%q isn't an IP address or a network such as 192.168.1.0/24.", v))
				continue
			}
			a = a.Unmap()
			p = netip.PrefixFrom(a, a.BitLen())
		}
		if p.Bits() == 0 {
			errs.Add(field, fmt.Sprintf("%q would cover every address on the internet.", v))
			continue
		}
		if c := p.String(); !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	return out
}
