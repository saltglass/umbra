package api

import (
	"log/slog"
	"net/http"
	"net/url"

	"github.com/saltglass/umbra/internal/api/gen"
	"github.com/saltglass/umbra/internal/auth"
	"github.com/saltglass/umbra/internal/server"
)

// Signing a desktop app's window in (umbra-desktop): the app swaps its launch token for a
// ticket here, then opens server.DesktopPath with it (auth/desktop.go has
// the rules). Both exist only while a launch token is set.

// CreateDesktopTicket gives the app that started Umbra a ticket for its
// window. Only the launch token in the header will do: not a desktop
// session (the window itself), so a page in the window can't mint more.
func (h *Handlers) CreateDesktopTicket(w http.ResponseWriter, r *http.Request) {
	if !h.Auth.LaunchTokenSet() {
		writeError(w, http.StatusNotFound, "not_found", "There is no such API endpoint.", nil)
		return
	}
	id := auth.Info(r.Context()).Identity
	if id == nil || id.Via != auth.ViaLaunch || id.Desktop {
		writeError(w, http.StatusForbidden, "launch_token_required",
			"Only the app that started Umbra, with its launch token, can ask for this.", nil)
		return
	}
	ticket, err := h.Auth.NewDesktopTicket()
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, gen.DesktopTicket{
		Ticket:           ticket,
		StartPath:        h.URLBase + server.DesktopPath + "?ticket=" + url.QueryEscape(ticket),
		ExpiresInSeconds: int(auth.DesktopTicketLife.Seconds()),
	})
}

// DesktopStart serves server.DesktopPath. While a launch token is set, a GET
// with a good ticket uses it up, sets a desktop session's cookie and goes
// to the main page; a bad, used or expired ticket gets a short page
// saying to open Umbra from its app (never the sign-in form, which the
// app's owner may have no account for). Without a launch token, or for
// another method, the request goes on to next, whatever served this
// address before (the web page), as if the route weren't there.
func DesktopStart(a *auth.Service, urlBase string, logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !a.LaunchTokenSet() || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
			next.ServeHTTP(w, r)
			return
		}
		// The address carries the ticket: never let it be sent on.
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")

		token, err := a.StartDesktopSession(r.URL.Query().Get("ticket"))
		if err != nil {
			logger.Error("can't start the app window's session", "error", err)
		}
		if token == "" {
			logger.Warn("the app's window brought a ticket that's unknown, used or expired",
				"client", a.ClientAddr(r))
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(openFromTheApp))
			return
		}
		// A browser-session cookie (no days): the session dies with this
		// Umbra anyway, so the window shouldn't keep it past closing.
		auth.SetSessionCookie(w, r, token, urlBase+"/", 0)
		http.Redirect(w, r, urlBase+"/", http.StatusSeeOther)
	})
}

// openFromTheApp is the page for a ticket that doesn't work.
const openFromTheApp = `<!doctype html><meta charset="utf-8"><title>Umbra</title>
<body style="font-family:system-ui;padding:2rem">
<h1>Open Umbra from its app</h1>
<p>This link has already been used or has expired. Open Umbra's window from the Umbra app.</p>`
