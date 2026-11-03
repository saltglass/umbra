package api

import (
	"errors"
	"net/http"
	"net/url"

	"github.com/saltglass/umbra/internal/api/gen"
	"github.com/saltglass/umbra/internal/auth"
	"github.com/saltglass/umbra/internal/settings"
)

// Single sign-on's browser side: off to the provider and back (see
// internal/auth/sso.go for the flow itself).

// ssoStateCookie ties a flow's state to the browser that started it.
const ssoStateCookie = "umbra_sso"

// SsoStart sends the browser to the provider, to sign in or (with link) to
// link the signed-in account.
func (h *Handlers) SsoStart(w http.ResponseWriter, r *http.Request, params gen.SsoStartParams) {
	link := deref(params.Link)
	var linkUser int64
	if link {
		id := auth.Info(r.Context()).Identity
		if id == nil || id.User == nil {
			h.ssoBack(w, r, false, "expired", "")
			return
		}
		linkUser = id.User.ID
	}
	to, state, err := h.Auth.SSOStart(r.Context(), h.ssoRedirectURI(r), linkUser)
	switch {
	case errors.Is(err, auth.ErrSSOOff):
		h.ssoBack(w, r, link, "off", "")
		return
	case err != nil:
		h.Logger.Warn("single sign-on couldn't start", "error", err)
		h.ssoBack(w, r, link, "failed", capitalize(err.Error())+".")
		return
	}
	http.SetCookie(w, &http.Cookie{ // #nosec G124 -- Secure follows the request scheme, as the session cookie's
		Name: ssoStateCookie, Value: state, Path: h.cookiePath(), MaxAge: 600,
		HttpOnly: true, Secure: auth.Info(r.Context()).HTTPS,
		// Lax: the provider's redirect back is a top-level navigation from
		// its site, which Lax cookies go with (Strict ones don't).
		SameSite: http.SameSiteLaxMode,
	})
	// to is the provider's authorization endpoint (from its discovery, for
	// the issuer in Settings), not anything the request chose.
	http.Redirect(w, r, to, http.StatusFound) //nolint:gosec // see above
}

// SsoCallback finishes a flow and sends the browser on.
func (h *Handlers) SsoCallback(w http.ResponseWriter, r *http.Request, params gen.SsoCallbackParams) {
	state := deref(params.State)
	c, _ := r.Cookie(ssoStateCookie)
	http.SetCookie(w, &http.Cookie{ // #nosec G124 -- see SsoStart
		Name: ssoStateCookie, Path: h.cookiePath(), MaxAge: -1, HttpOnly: true,
		Secure: auth.Info(r.Context()).HTTPS, SameSite: http.SameSiteLaxMode,
	})
	var signedIn *auth.User
	if id := auth.Info(r.Context()).Identity; id != nil {
		signedIn = id.User
	}
	// Whether this was a link decides where a problem is shown; it is
	// only known for sure once the flow is found, so a signed-in browser's
	// problems go to Settings.
	link := signedIn != nil
	if e := deref(params.Error); e != "" {
		h.Logger.Info("single sign-on was refused at the provider", "error", e, "description", deref(params.ErrorDescription))
		h.ssoBack(w, r, link, "denied", deref(params.ErrorDescription))
		return
	}
	if state == "" || c == nil || c.Value != state {
		h.ssoBack(w, r, link, "expired", "")
		return
	}
	res, err := h.Auth.SSOFinish(r.Context(), state, deref(params.Code), h.ssoRedirectURI(r), client(r), signedIn)
	switch {
	case err == nil && res.Linked:
		h.ssoBack(w, r, true, "linked", "")
	case err == nil:
		auth.SetSessionCookie(w, r, res.Token, h.cookiePath(), h.Settings.Security().SessionDays)
		http.Redirect(w, r, h.cookiePath(), http.StatusFound)
	case errors.Is(err, auth.ErrSSOOff):
		h.ssoBack(w, r, link, "off", "")
	case errors.Is(err, auth.ErrSSOFlowGone):
		h.ssoBack(w, r, link, "expired", "")
	case errors.Is(err, auth.ErrSSONotLinked):
		h.Logger.Warn("single sign-on refused: the provider account isn't linked to an Umbra account", "client", client(r).IP)
		h.ssoBack(w, r, false, "not_linked", "")
	case errors.Is(err, auth.ErrSSONotInGroup):
		h.Logger.Warn("single sign-on refused: not in the required group", "group", h.Settings.SSO().RequiredGroup, "client", client(r).IP)
		h.ssoBack(w, r, link, "not_in_group", "")
	default:
		h.Logger.Warn("single sign-on failed", "error", err, "client", client(r).IP)
		h.ssoBack(w, r, link, "failed", capitalize(err.Error())+".")
	}
}

// ssoBack sends the browser to the sign-in page (or Settings → Security,
// for a link) with the outcome.
func (h *Handlers) ssoBack(w http.ResponseWriter, r *http.Request, link bool, outcome, detail string) {
	page := "login"
	if link {
		page = "settings/security"
	}
	q := url.Values{"sso": {outcome}}
	if detail != "" {
		q.Set("detail", detail)
	}
	http.Redirect(w, r, h.cookiePath()+page+"?"+q.Encode(), http.StatusFound)
}

// ssoRedirectURI is the callback's address as this browser reaches Umbra:
// the one to register with the provider.
func (h *Handlers) ssoRedirectURI(r *http.Request) string {
	scheme := "http"
	if auth.Info(r.Context()).HTTPS {
		scheme = "https"
	}
	host := auth.ExternalHost(r, settings.Prefixes(h.Settings.Security().TrustedProxies))
	return scheme + "://" + host + h.URLBase + "/api/v1/auth/sso/callback"
}

// SsoUnlink forgets the account's single sign-on identity.
func (h *Handlers) SsoUnlink(w http.ResponseWriter, r *http.Request) {
	id := auth.Info(r.Context()).Identity
	if id == nil || id.User == nil {
		writeError(w, http.StatusConflict, "no_account", "Sign in to your account to unlink single sign-on.", nil)
		return
	}
	err := h.Auth.SSOUnlink(r.Context(), id.User.ID)
	if errors.Is(err, auth.ErrSSOStillOnly) {
		writeError(w, http.StatusConflict, "sso_only", "Password sign-in is off, so single sign-on is the only way in. Turn password sign-in on first.", nil)
		return
	}
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// GetSsoSettings returns the single sign-on settings, without the secret.
func (h *Handlers) GetSsoSettings(w http.ResponseWriter, r *http.Request) {
	h.writeSSO(w, r, h.Settings.SSO())
}

// PutSsoSettings saves the single sign-on settings.
func (h *Handlers) PutSsoSettings(w http.ResponseWriter, r *http.Request) {
	var body gen.SsoSettingsUpdate
	if !decode(w, r, &body) {
		return
	}
	saved, err := h.Settings.SaveSSO(r.Context(), settings.SSOUpdate{
		Enabled: body.Enabled, Issuer: body.Issuer, ClientID: body.ClientId,
		ClientSecret: body.ClientSecret, RequiredGroup: body.RequiredGroup,
	})
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	h.writeSSO(w, r, saved)
}

func (h *Handlers) writeSSO(w http.ResponseWriter, r *http.Request, s settings.SSO) {
	linked, err := h.Auth.SSOLinked(r.Context())
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	redirect := h.ssoRedirectURI(r)
	writeJSON(w, http.StatusOK, gen.SsoSettings{
		Enabled: s.Enabled, Issuer: s.Issuer, ClientId: s.ClientID, ClientSecretSet: s.ClientSecret != "",
		RequiredGroup: s.RequiredGroup, RedirectUri: &redirect, Linked: &linked,
	})
}
