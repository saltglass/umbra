package settings

import (
	"context"
	"net/url"
	"strings"

	"github.com/saltglass/umbra/internal/validation"
)

// GroupSSO is Settings → Security's single sign-on (OIDC) part.
const GroupSSO = "sso"

// ssoSecretField names the sealed client secret for sealedKeep.
const ssoSecretField = "sso.clientSecret"

// SSO is single sign-on through an OpenID Connect provider (Authentik).
// It signs in the account it is linked to (see internal/auth/sso.go); it
// never makes accounts.
type SSO struct {
	Enabled bool `json:"enabled"`
	// Issuer is the provider's issuer address, exactly as it gives it
	// (Authentik's ends in a slash: https://auth.example/application/o/umbra/).
	Issuer   string `json:"issuer"`
	ClientID string `json:"clientId"`
	// ClientSecret is stored encrypted and never sent to the browser or
	// logged. Empty for a public client (PKCE only).
	ClientSecret string `json:"-"`
	// RequiredGroup, when set, must be among the groups the provider says
	// the person is in.
	RequiredGroup string `json:"requiredGroup"`
}

// Ready says single sign-on is on and has what it needs to run.
func (s SSO) Ready() bool { return s.Enabled && s.Issuer != "" && s.ClientID != "" }

type storedSSO struct {
	SSO
	ClientSecretSealed string `json:"clientSecretSealed,omitempty"`
}

// SSOUpdate is a change to SSO. ClientSecret nil keeps the stored one;
// pointing at "" removes it.
type SSOUpdate struct {
	Enabled       bool
	Issuer        string
	ClientID      string
	ClientSecret  *string
	RequiredGroup string
}

// SSO returns the single sign-on settings.
func (s *Service) SSO() SSO {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.sso
}

// SaveSSO checks and stores u. Single sign-on can't be turned off while
// password sign-in is off: nobody could sign in.
func (s *Service) SaveSSO(ctx context.Context, u SSOUpdate) (SSO, error) {
	next := SSO{
		Enabled: u.Enabled, Issuer: strings.TrimSpace(u.Issuer), ClientID: strings.TrimSpace(u.ClientID),
		RequiredGroup: strings.TrimSpace(u.RequiredGroup),
	}
	var errs validation.Errors
	if next.Issuer != "" {
		if p, err := url.Parse(next.Issuer); err != nil || (p.Scheme != "https" && p.Scheme != "http") || p.Host == "" {
			errs.Add("issuer", "Enter the provider's issuer address, like https://auth.example.com/application/o/umbra/.")
		}
	}
	if next.Enabled && next.Issuer == "" {
		errs.Add("issuer", "Enter the provider's issuer address.")
	}
	if next.Enabled && next.ClientID == "" {
		errs.Add("clientId", "Enter the client ID the provider gave Umbra.")
	}

	s.mu.Lock()
	saved, err := s.saveSSOLocked(ctx, next, u.ClientSecret, errs)
	s.mu.Unlock()
	if err != nil {
		return SSO{}, err
	}
	s.notify(GroupSSO)
	return saved, nil
}

func (s *Service) saveSSOLocked(ctx context.Context, next SSO, secret *string, errs validation.Errors) (SSO, error) {
	if !next.Enabled && !s.security.LocalLoginEnabled {
		errs.Add("enabled", "Turn password sign-in back on first, or nobody could sign in.")
	}
	if err := errs.Err(); err != nil {
		return SSO{}, err
	}
	next.ClientSecret = s.sso.ClientSecret
	if secret != nil {
		next.ClientSecret = strings.TrimSpace(*secret)
	}
	sealed, err := s.sealOrKeep(ssoSecretField, next.ClientSecret)
	if err != nil {
		return SSO{}, err
	}
	if secret != nil && next.ClientSecret == "" {
		delete(s.sealedKeep, ssoSecretField) // removed on purpose
		sealed = ""
	}
	if err := s.put(ctx, GroupSSO, storedSSO{SSO: next, ClientSecretSealed: sealed}); err != nil {
		return SSO{}, err
	}
	s.sso = next
	return next, nil
}

func (s *Service) loadSSO(ctx context.Context) error {
	var st storedSSO
	if _, err := s.load(ctx, GroupSSO, &st); err != nil {
		return err
	}
	v := st.SSO
	v.ClientSecret = s.openSecret(ssoSecretField, st.ClientSecretSealed)
	s.sso = v
	return nil
}
