package api

import (
	"errors"
	"math"
	"net/http"
	"strconv"

	"github.com/saltglass/umbra/internal/api/gen"
	"github.com/saltglass/umbra/internal/auth"
)

// GetAuthState tells the sign-in page what to show.
func (h *Handlers) GetAuthState(w http.ResponseWriter, r *http.Request) {
	need, err := h.Auth.SetupRequired(r.Context())
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	out := gen.AuthState{
		SetupRequired:     need,
		LocalLoginEnabled: h.Settings.Security().LocalLoginEnabled,
		SsoEnabled:        h.Settings.SSO().Ready(),
	}
	if id := auth.Info(r.Context()).Identity; id != nil {
		if id.Via == auth.ViaLaunch {
			// The app that started Umbra is its owner, account or not:
			// never send it to the create-account form.
			out.SetupRequired = false
		}
		out.Authenticated = true
		via := gen.AuthStateVia(id.Via)
		out.Via = &via
		if id.User != nil {
			out.User = toUser(id.User)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// Setup creates the first account.
func (h *Handlers) Setup(w http.ResponseWriter, r *http.Request) {
	var body gen.SetupJSONRequestBody
	if !decode(w, r, &body) {
		return
	}
	token, _, err := h.Auth.Setup(r.Context(), body.Username, body.Password, client(r))
	if errors.Is(err, auth.ErrAlreadySetUp) {
		writeError(w, http.StatusConflict, "already_set_up", "An account already exists. Sign in instead.", nil)
		return
	}
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	auth.SetSessionCookie(w, r, token, h.cookiePath(), h.Settings.Security().SessionDays)
	w.WriteHeader(http.StatusNoContent)
}

// Login signs in with a password.
func (h *Handlers) Login(w http.ResponseWriter, r *http.Request) {
	var body gen.LoginJSONRequestBody
	if !decode(w, r, &body) {
		return
	}
	token, _, err := h.Auth.Login(r.Context(), body.Username, body.Password, client(r))
	var limited *auth.RateLimitedError
	switch {
	case err == nil:
		auth.SetSessionCookie(w, r, token, h.cookiePath(), h.Settings.Security().SessionDays)
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, auth.ErrInvalidCredentials):
		writeError(w, http.StatusUnauthorized, "invalid_credentials", "Wrong username or password.", nil)
	case errors.Is(err, auth.ErrLocalLoginDisabled):
		writeError(w, http.StatusForbidden, "password_login_disabled", "Password sign-in is turned off. Use single sign-on.", nil)
	case errors.As(err, &limited):
		secs := int(math.Ceil(limited.RetryAfter.Seconds()))
		w.Header().Set("Retry-After", strconv.Itoa(secs))
		writeError(w, http.StatusTooManyRequests, "rate_limited",
			"Too many failed attempts. Try again in "+humanSeconds(secs)+".", nil)
	default:
		h.writeServiceError(w, r, err)
	}
}

// Logout ends this browser's session.
func (h *Handlers) Logout(w http.ResponseWriter, r *http.Request) {
	if c := auth.SessionCookieFrom(r); c != nil {
		if err := h.Auth.Logout(r.Context(), c.Value); err != nil {
			h.writeServiceError(w, r, err)
			return
		}
	}
	auth.ClearSessionCookie(w, r, h.cookiePath())
	w.WriteHeader(http.StatusNoContent)
}

// ChangePassword changes the signed-in account's password.
func (h *Handlers) ChangePassword(w http.ResponseWriter, r *http.Request) {
	id := auth.Info(r.Context()).Identity
	if id.User == nil {
		writeError(w, http.StatusBadRequest, "no_account",
			"You're signed in through the bypass list, the API key or the app that started Umbra, which has no password to change.", nil)
		return
	}
	var body gen.ChangePasswordJSONRequestBody
	if !decode(w, r, &body) {
		return
	}
	err := h.Auth.ChangePassword(r.Context(), id.User.ID, body.CurrentPassword, body.NewPassword, id.Token)
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, auth.ErrWrongPassword):
		writeError(w, http.StatusForbidden, "wrong_password", "The current password is wrong.", nil)
	default:
		h.writeServiceError(w, r, err)
	}
}

func toUser(u *auth.User) *gen.User {
	return &gen.User{Id: u.ID, Username: u.Username, HasPassword: u.HasPassword(), SsoLinked: u.SSOLinked()}
}

// humanSeconds says "45 seconds" or "3 minutes".
func humanSeconds(secs int) string {
	if secs < 90 {
		return strconv.Itoa(secs) + " seconds"
	}
	return strconv.Itoa((secs+59)/60) + " minutes"
}
