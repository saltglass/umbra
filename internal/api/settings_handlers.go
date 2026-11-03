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
	out := gen.VpnStatus{Configured: v.HasVPN()}
	if v.ForwardedPort != 0 {
		out.ForwardedPort = &v.ForwardedPort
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

// PutVpnConfig stores a WireGuard config.
func (h *Handlers) PutVpnConfig(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Config string `json:"config"`
	}
	if !decode(w, r, &body) {
		return
	}
	if err := h.Settings.SetVPNConfig(r.Context(), body.Config); err != nil {
		// The config's problems are in words for the person and never
		// contain the key (engine/vpnconf.go).
		h.writeServiceError(w, r, err)
		return
	}
	h.Logger.Info("VPN config saved", "client", client(r).IP)
	w.WriteHeader(http.StatusNoContent)
}

// DeleteVpnConfig removes the VPN; torrents are held.
func (h *Handlers) DeleteVpnConfig(w http.ResponseWriter, r *http.Request) {
	if err := h.Settings.RemoveVPN(r.Context()); err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	h.Logger.Info("VPN removed; torrents are held until started without it", "client", client(r).IP)
	w.WriteHeader(http.StatusNoContent)
}

// PutVpnPortForwarding sets the port the VPN provider forwards.
func (h *Handlers) PutVpnPortForwarding(w http.ResponseWriter, r *http.Request) {
	var body gen.PutVpnPortForwardingJSONBody
	if !decode(w, r, &body) {
		return
	}
	if err := h.Settings.SetVPNForwardedPort(r.Context(), body.Port); err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	h.Logger.Info("VPN forwarded port set", "port", body.Port, "client", client(r).IP)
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
