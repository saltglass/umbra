package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/saltglass/umbra/internal/api/gen"
	"github.com/saltglass/umbra/internal/settings"
	"github.com/saltglass/umbra/internal/torrents"
)

// The torrent settings groups are sent as they are stored: their JSON field
// names are the spec's (DownloadsSettings, SpeedSettings, ...).

type downloadsOut struct {
	settings.Downloads
	DefaultFolder string `json:"defaultFolder"`
}

func (h *Handlers) downloadsOut(d settings.Downloads) downloadsOut {
	return downloadsOut{Downloads: d, DefaultFolder: h.Torrents.DefaultFolder(d)}
}

// GetDownloadsSettings returns Settings → Downloads.
func (h *Handlers) GetDownloadsSettings(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, h.downloadsOut(h.Settings.Downloads()))
}

// PutDownloadsSettings saves Settings → Downloads.
func (h *Handlers) PutDownloadsSettings(w http.ResponseWriter, r *http.Request) {
	// Fields left out keep their saved values (a caller from before a
	// field existed doesn't reset it).
	body := h.Settings.Downloads()
	if !decode(w, r, &body) {
		return
	}
	saved, err := h.Settings.SaveDownloads(r.Context(), body)
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, h.downloadsOut(saved))
}

// GetSpeedSettings returns Settings → Speed.
func (h *Handlers) GetSpeedSettings(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, h.Settings.Speed())
}

// PutSpeedSettings saves Settings → Speed.
func (h *Handlers) PutSpeedSettings(w http.ResponseWriter, r *http.Request) {
	var body settings.Speed
	if !decode(w, r, &body) {
		return
	}
	saved, err := h.Settings.SaveSpeed(r.Context(), body)
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

// GetQueueSettings returns Settings → Queue.
func (h *Handlers) GetQueueSettings(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, h.Settings.Queue())
}

// PutQueueSettings saves Settings → Queue.
func (h *Handlers) PutQueueSettings(w http.ResponseWriter, r *http.Request) {
	var body settings.Queue
	if !decode(w, r, &body) {
		return
	}
	saved, err := h.Settings.SaveQueue(r.Context(), body)
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

// GetSeedingSettings returns Settings → Seeding.
func (h *Handlers) GetSeedingSettings(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, h.Settings.Seeding())
}

// PutSeedingSettings saves Settings → Seeding.
func (h *Handlers) PutSeedingSettings(w http.ResponseWriter, r *http.Request) {
	var body settings.Seeding
	if !decode(w, r, &body) {
		return
	}
	saved, err := h.Settings.SaveSeeding(r.Context(), body)
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

// GetConnectionSettings returns Settings → Connection.
func (h *Handlers) GetConnectionSettings(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, h.Settings.Connection())
}

// PutConnectionSettings saves Settings → Connection.
func (h *Handlers) PutConnectionSettings(w http.ResponseWriter, r *http.Request) {
	var body settings.Connection
	if !decode(w, r, &body) {
		return
	}
	saved, err := h.Settings.SaveConnection(r.Context(), body)
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

// GetVpn returns the VPN's state and the addresses the world sees.
func (h *Handlers) GetVpn(w http.ResponseWriter, r *http.Request, params gen.GetVpnParams) {
	v := h.Settings.VPN()
	out := gen.VpnStatus{
		Configured: v.HasVPN(),
		Saved:      vpnProfilesOut(v),
		Failover:   gen.VpnFailover{Enabled: v.Failover, Minutes: v.FailoverMinutes},
	}
	if port := v.ForwardedPort(); port != 0 {
		out.ForwardedPort = &port
	}
	if sw := v.LastSwitch; sw != nil {
		out.LastSwitch = &gen.VpnSwitch{FromId: sw.FromID, FromName: sw.FromName, ToId: sw.ToID, ToName: sw.ToName, At: sw.At, Minutes: sw.Minutes}
	}
	if sum, problem := v.Summary(); sum != nil {
		out.PublicKey, out.Endpoint, out.TunnelAddresses = &sum.PublicKey, &sum.Endpoint, &sum.TunnelAddresses
	} else if problem != "" {
		out.Problem = &problem
	}
	st, err := h.Torrents.Status(r.Context(), deref(params.Refresh))
	if errors.Is(err, torrents.ErrNotRunning) {
		st = h.Torrents.Cached()
	}
	out.State = gen.VpnState(st.State)
	if st.State == "" {
		out.State = gen.VpnStateDown
	}
	str := func(s string) *string {
		if s == "" {
			return nil
		}
		return &s
	}
	tm := func(t time.Time) *time.Time {
		if t.IsZero() {
			return nil
		}
		return &t
	}
	out.Message = str(st.Message)
	out.HeldReason = heldReasonOut(st.HeldReason)
	if st.VPNIP != nil {
		out.VpnIp = &st.VPNIP.IP
	}
	if st.PublicIP != nil {
		out.RealIp = &st.PublicIP.IP
	}
	out.IpError = str(st.VPNIPError)
	if out.IpError == nil {
		out.IpError = str(st.PublicIPError)
	}
	out.LastHandshake, out.Since, out.CheckedAt = tm(st.LastHandshake), tm(st.Since), tm(st.CheckedAt)
	writeJSON(w, http.StatusOK, out)
}

// heldReasonOut is why the engine is held, for the API (nil unless held).
func heldReasonOut(reason string) *gen.VpnHeldReason {
	if reason == "" {
		return nil
	}
	r := gen.VpnHeldReason(reason)
	return &r
}

// vpnProfilesOut is the saved VPNs as the API shows them: summaries only,
// never a config or a private key.
func vpnProfilesOut(v settings.VPN) []gen.VpnProfile {
	out := make([]gen.VpnProfile, 0, len(v.Saved))
	for _, p := range v.Saved {
		g := gen.VpnProfile{Id: p.ID, Name: p.Name, InUse: p.ID == v.Active}
		if p.ForwardedPort != 0 {
			g.ForwardedPort = &p.ForwardedPort
		}
		if sum, problem := p.Summary(); sum != nil {
			g.Endpoint, g.PublicKey, g.TunnelAddresses = &sum.Endpoint, &sum.PublicKey, &sum.TunnelAddresses
		} else {
			g.Problem = &problem
		}
		out = append(out, g)
	}
	return out
}

// writeVpnError is writeServiceError, with a 404 for an unknown id.
func (h *Handlers) writeVpnError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, settings.ErrNoSuchVPN) {
		writeError(w, http.StatusNotFound, "not_found", "There is no saved VPN with that id (removed meanwhile?).", nil)
		return
	}
	// A config's problems are in words for the person and never contain
	// the key (engine/vpnconf.go).
	h.writeServiceError(w, r, err)
}

// AddVpn saves a WireGuard config.
func (h *Handlers) AddVpn(w http.ResponseWriter, r *http.Request) {
	var body gen.AddVpnJSONBody
	if !decode(w, r, &body) {
		return
	}
	p, err := h.Settings.AddVPN(r.Context(), deref(body.Name), body.Config, deref(body.ForwardedPort))
	if err != nil {
		h.writeVpnError(w, r, err)
		return
	}
	h.Logger.Info("VPN config saved", "name", p.Name, "client", client(r).IP)
	v := h.Settings.VPN()
	for _, g := range vpnProfilesOut(v) {
		if g.Id == p.ID {
			writeJSON(w, http.StatusCreated, g)
			return
		}
	}
	w.WriteHeader(http.StatusCreated) // removed meanwhile
}

// EditVpn renames a saved VPN, sets its port or replaces its file.
func (h *Handlers) EditVpn(w http.ResponseWriter, r *http.Request, id gen.VpnId) {
	var body gen.EditVpnJSONBody
	if !decode(w, r, &body) {
		return
	}
	err := h.Settings.EditVPN(r.Context(), id, settings.VPNChange{Name: body.Name, Config: body.Config, ForwardedPort: body.ForwardedPort})
	if err != nil {
		h.writeVpnError(w, r, err)
		return
	}
	p, _ := h.Settings.VPN().Find(id)
	h.Logger.Info("saved VPN changed", "name", p.Name, "new config", body.Config != nil, "port", p.ForwardedPort, "client", client(r).IP)
	w.WriteHeader(http.StatusNoContent)
}

// RemoveVpn removes a saved VPN; the last one's removal holds torrents.
func (h *Handlers) RemoveVpn(w http.ResponseWriter, r *http.Request, id gen.VpnId) {
	if err := h.Settings.RemoveVPN(r.Context(), id); err != nil {
		h.writeVpnError(w, r, err)
		return
	}
	if h.Settings.VPN().HasVPN() {
		h.Logger.Info("saved VPN removed", "id", id, "client", client(r).IP)
	} else {
		h.Logger.Info("VPN removed; torrents are held until started without it", "client", client(r).IP)
	}
	w.WriteHeader(http.StatusNoContent)
}

// UseVpn puts a saved VPN in use.
func (h *Handlers) UseVpn(w http.ResponseWriter, r *http.Request, id gen.VpnId) {
	if err := h.Settings.UseVPN(r.Context(), id); err != nil {
		h.writeVpnError(w, r, err)
		return
	}
	p, _ := h.Settings.VPN().Find(id)
	h.Logger.Info("VPN put in use", "name", p.Name, "client", client(r).IP)
	w.WriteHeader(http.StatusNoContent)
}

// OrderVpns sets the order switching tries the saved VPNs in.
func (h *Handlers) OrderVpns(w http.ResponseWriter, r *http.Request) {
	var body gen.OrderVpnsJSONBody
	if !decode(w, r, &body) {
		return
	}
	if err := h.Settings.OrderVPNs(r.Context(), body.Ids); err != nil {
		h.writeVpnError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// PutVpnFailover sets switching when the VPN in use is down.
func (h *Handlers) PutVpnFailover(w http.ResponseWriter, r *http.Request) {
	var body gen.VpnFailover
	if !decode(w, r, &body) {
		return
	}
	if err := h.Settings.SetVPNFailover(r.Context(), body.Enabled, body.Minutes); err != nil {
		h.writeVpnError(w, r, err)
		return
	}
	h.Logger.Info("VPN switching set", "on", body.Enabled, "minutes", body.Minutes, "client", client(r).IP)
	w.WriteHeader(http.StatusNoContent)
}

// StartWithoutVpn releases the hold.
func (h *Handlers) StartWithoutVpn(w http.ResponseWriter, r *http.Request) {
	if err := h.Settings.StartWithoutVPN(r.Context()); err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	h.Logger.Warn("torrents started without a VPN; peers see the real address", "client", client(r).IP)
	w.WriteHeader(http.StatusNoContent)
}
