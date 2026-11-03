package api

import (
	"net/http"

	"github.com/saltglass/umbra/internal/api/gen"
	"github.com/saltglass/umbra/internal/settings"
)

// GetNotificationsSettings returns Settings → Notifications, without the
// password.
func (h *Handlers) GetNotificationsSettings(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, notificationsOut(h.Settings.Notifications()))
}

// PutNotificationsSettings saves Settings → Notifications.
func (h *Handlers) PutNotificationsSettings(w http.ResponseWriter, r *http.Request) {
	var body gen.NotificationsSettingsUpdate
	if !decode(w, r, &body) {
		return
	}
	saved, err := h.Settings.SaveNotifications(r.Context(), notificationsIn(body))
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, notificationsOut(saved))
}

// TestNotifications sends a test email with the page's settings, saved or
// not, and answers with what the mail server said.
func (h *Handlers) TestNotifications(w http.ResponseWriter, r *http.Request) {
	var body gen.NotificationsSettingsUpdate
	if !decode(w, r, &body) {
		return
	}
	n, err := h.Settings.CheckNotifications(notificationsIn(body))
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	if n.Host == "" || n.From == "" || n.To == "" {
		writeError(w, http.StatusUnprocessableEntity, "invalid", "Fill in the server and both addresses first.", nil)
		return
	}
	err = h.Mailer.Send(r.Context(), n, "Umbra: a test email",
		"This is a test from Umbra's Settings → Notifications. Emails like it will come when a download finishes, a torrent has a problem, the VPN is down or the disk is nearly full (whichever you chose).\n\n— Umbra\n")
	if err != nil {
		h.Logger.Warn("the test email wasn't sent", "error", err)
		writeError(w, http.StatusBadGateway, "mail_failed", "Not sent: "+err.Error()+".", nil)
		return
	}
	h.Logger.Info("test email sent", "to", n.To)
	w.WriteHeader(http.StatusNoContent)
}

func notificationsIn(b gen.NotificationsSettingsUpdate) settings.NotificationsUpdate {
	return settings.NotificationsUpdate{
		Notifications: settings.Notifications{
			Enabled: b.Enabled, Host: b.Host, Port: b.Port, Security: string(b.Security),
			Username: b.Username, From: b.From, To: b.To,
			OnFinished: b.OnFinished, OnError: b.OnError, OnVPN: b.OnVpn, OnLowDisk: b.OnLowDisk,
		},
		Password: b.Password,
	}
}

func notificationsOut(n settings.Notifications) gen.NotificationsSettings {
	set := n.Password != ""
	return gen.NotificationsSettings{
		Enabled: n.Enabled, Host: n.Host, Port: n.Port, Security: gen.NotificationsSettingsSecurity(n.Security),
		Username: n.Username, PasswordSet: &set, From: n.From, To: n.To,
		OnFinished: n.OnFinished, OnError: n.OnError, OnVpn: n.OnVPN, OnLowDisk: n.OnLowDisk,
	}
}
