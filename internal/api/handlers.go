package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"

	"github.com/saltglass/umbra/internal/api/gen"
	"github.com/saltglass/umbra/internal/auth"
	"github.com/saltglass/umbra/internal/prefs"
	"github.com/saltglass/umbra/internal/settings"
	"github.com/saltglass/umbra/internal/validation"
)

// GetSystemStatus reports the version, when Umbra started and, in
// development, that it is kept on this computer.
func (h *Handlers) GetSystemStatus(w http.ResponseWriter, _ *http.Request) {
	st := gen.SystemStatus{Version: h.Version, StartedAt: h.StartedAt.UTC()}
	if h.LoopbackOnly {
		st.LoopbackOnly = &h.LoopbackOnly
	}
	writeJSON(w, http.StatusOK, st)
}

// GetEvents streams live updates.
func (h *Handlers) GetEvents(w http.ResponseWriter, r *http.Request) {
	h.Events.ServeHTTP(w, r)
}

// GetSecuritySettings returns Settings → Security.
func (h *Handlers) GetSecuritySettings(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, toSecurity(h.Settings.Security()))
}

// PutSecuritySettings saves Settings → Security.
func (h *Handlers) PutSecuritySettings(w http.ResponseWriter, r *http.Request) {
	var body gen.PutSecuritySettingsJSONRequestBody
	if !decode(w, r, &body) {
		return
	}
	linked, err := h.Auth.SSOLinked(r.Context())
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	sec, err := h.Settings.SaveSecurity(r.Context(), settings.SecurityUpdate{
		SSOLinked:         linked,
		LocalLoginEnabled: body.LocalLoginEnabled,
		BypassNetworks:    body.BypassNetworks,
		TrustedProxies:    body.TrustedProxies,
		SessionDays:       body.SessionDays,
		FileDownloads:     body.FileDownloads,
	})
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toSecurity(sec))
}

// RegenerateApiKey replaces the API key.
func (h *Handlers) RegenerateApiKey(w http.ResponseWriter, r *http.Request) {
	key, err := h.Settings.RegenerateAPIKey(r.Context())
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"apiKey": key})
}

// RegenerateAppPassword replaces the qBittorrent API's app password.
func (h *Handlers) RegenerateAppPassword(w http.ResponseWriter, r *http.Request) {
	p, err := h.Settings.RegenerateAppPassword(r.Context())
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"appPassword": p})
}

func toSecurity(s settings.Security) gen.SecuritySettings {
	return gen.SecuritySettings{
		LocalLoginEnabled: s.LocalLoginEnabled,
		BypassNetworks:    s.BypassNetworks,
		TrustedProxies:    s.TrustedProxies,
		SessionDays:       s.SessionDays,
		ApiKey:            s.APIKey,
		AppPassword:       s.AppPassword,
		FileDownloads:     !s.FileDownloadsOff,
	}
}

// GetPreferences returns this user's UI preferences.
func (h *Handlers) GetPreferences(w http.ResponseWriter, r *http.Request) {
	doc, err := h.Preferences.Get(r.Context(), prefsOwner(r))
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	// Only the fields the spec still has: one saved by an older version
	// (such as look.preset, gone in 0.2.0) would otherwise come back, and
	// the browser would send it again and have every save refused.
	var p gen.Preferences
	if err := json.Unmarshal(doc, &p); err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

// PutPreferences replaces this user's UI preferences. Only the fields in
// the spec are kept, and each is checked.
func (h *Handlers) PutPreferences(w http.ResponseWriter, r *http.Request) {
	var body gen.Preferences
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, "too_large", "Preferences are limited to 32 KiB.", nil)
			return
		}
		writeError(w, http.StatusBadRequest, "bad_json", "These aren't valid preferences: "+err.Error(), nil)
		return
	}
	if err := checkPreferences(body); err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	var buf bytes.Buffer
	_ = json.NewEncoder(&buf).Encode(body)
	doc := bytes.TrimSpace(buf.Bytes())
	err := h.Preferences.Put(r.Context(), prefsOwner(r), doc)
	if errors.Is(err, prefs.ErrTooLarge) {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", "Preferences are limited to 32 KiB.", nil)
		return
	}
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, body)
}

func checkPreferences(p gen.Preferences) error {
	var errs validation.Errors
	if p.Theme != nil && !p.Theme.Valid() {
		errs.Add("theme", "Choose dark, light or system.")
	}
	if p.Look != nil {
		checkLook(&errs, *p.Look)
	}
	if p.DetailPanelHeight != nil && (*p.DetailPanelHeight < 120 || *p.DetailPanelHeight > 2000) {
		errs.Add("detailPanelHeight", "Use a height from 120 to 2000.")
	}
	if p.Sort != nil && !p.Sort.Column.Valid() {
		errs.Add("sort.column", "Unknown column.")
	}
	if p.Columns != nil {
		seen := map[gen.ColumnId]bool{}
		for i, c := range *p.Columns {
			field := fmt.Sprintf("columns.%d", i)
			switch {
			case !c.Id.Valid():
				errs.Add(field, "Unknown column.")
			case seen[c.Id]:
				errs.Add(field, "This column is listed twice.")
			case c.Width != nil && (*c.Width < 40 || *c.Width > 1200):
				errs.Add(field, "Use a width from 40 to 1200.")
			}
			seen[c.Id] = true
		}
	}
	return errs.Err()
}

// accentPattern is what a look's accent colour must match.
var accentPattern = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// checkLook checks the shape of the Appearance choices. Whether a colour
// is readable is the client's job (it nudges the accent per theme).
func checkLook(errs *validation.Errors, l gen.Look) {
	if l.Accent != nil && !accentPattern.MatchString(*l.Accent) {
		errs.Add("look.accent", "Use a colour like #c8391a.")
	}
	if l.Corners != nil && !l.Corners.Valid() {
		errs.Add("look.corners", "Choose sharp, soft or round.")
	}
	if l.FontInterface != nil && !l.FontInterface.Valid() {
		errs.Add("look.fontInterface", "Unknown font.")
	}
	if l.FontHeadings != nil && !l.FontHeadings.Valid() {
		errs.Add("look.fontHeadings", "Unknown font.")
	}
	if l.FontNumbers != nil && !l.FontNumbers.Valid() {
		errs.Add("look.fontNumbers", "Unknown font.")
	}
}

// prefsOwner is whose preferences a request reads and writes.
func prefsOwner(r *http.Request) string {
	if id := auth.Info(r.Context()).Identity; id != nil && id.User != nil {
		return prefs.UserOwner(id.User.ID)
	}
	return prefs.Shared
}
