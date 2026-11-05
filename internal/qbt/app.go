package qbt

import (
	_ "embed"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

func (h *handlers) version(w http.ResponseWriter, _ *http.Request) {
	text(w, http.StatusOK, appVersion)
}

func (h *handlers) webapiVersion(w http.ResponseWriter, _ *http.Request) {
	text(w, http.StatusOK, webAPIVersion)
}

// buildInfo names the libraries, as qBittorrent does; Umbra's own are
// different, so these say what it answers as.
func (h *handlers) buildInfo(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, map[string]any{
		"bitness": 64, "boost": "", "libtorrent": "", "openssl": "", "platform": "linux", "qt": "", "zlib": "",
	})
}

func (h *handlers) defaultSavePath(w http.ResponseWriter, _ *http.Request) {
	text(w, http.StatusOK, h.Torrents.CategoryFolder(""))
}

// defaultPreferences is qBittorrent 5.3's answer to app/preferences with
// its default settings: all 241 fields, since callers read the ones they
// know and some fail on a missing one. Umbra's own settings are put over
// it (preferences); the rest are qBittorrent's defaults, accepted and
// ignored when set.
//
//go:embed preferences.json
var defaultPreferences []byte

// preferences answers app/preferences: qBittorrent's defaults with
// Umbra's settings in place of the ones it has. Speeds are bytes per
// second, 0 for no limit.
func (h *handlers) preferences(w http.ResponseWriter, _ *http.Request) {
	var p map[string]any
	if err := json.Unmarshal(defaultPreferences, &p); err != nil {
		panic("qbt: the embedded preferences aren't JSON: " + err.Error())
	}
	d, sp, q, c, sec := h.Settings.Downloads(), h.Settings.Speed(), h.Settings.Queue(), h.Settings.Connection(), h.Settings.Security()
	p["save_path"] = h.Torrents.CategoryFolder("")
	p["temp_path_enabled"] = d.IncompleteFolder != ""
	if d.IncompleteFolder != "" {
		p["temp_path"] = d.IncompleteFolder
	}
	p["dl_limit"], p["up_limit"] = sp.DownloadLimitKBs<<10, sp.UploadLimitKBs<<10
	p["alt_dl_limit"], p["alt_up_limit"] = sp.SlowDownloadKBs<<10, sp.SlowUploadKBs<<10
	sc := sp.SlowModeSchedule
	p["scheduler_enabled"] = sc.Enabled
	p["schedule_from_hour"], p["schedule_from_min"] = hourMinute(sc.From)
	p["schedule_to_hour"], p["schedule_to_min"] = hourMinute(sc.To)
	p["scheduler_days"] = schedulerDays(sc.Days)

	// Umbra always queues; 0 seeds is no limit, which qBittorrent writes -1.
	p["queueing_enabled"] = true
	p["max_active_downloads"] = q.MaxActiveDownloads
	p["max_active_uploads"] = q.MaxActiveSeeds
	if q.MaxActiveSeeds == 0 {
		p["max_active_uploads"] = -1
	}
	p["max_active_torrents"] = -1

	// Settings → Seeding: the seed goals. At one a torrent is stopped
	// (max_ratio_act 0, qBittorrent's default), never removed.
	g := h.Settings.Seeding()
	p["max_ratio_enabled"], p["max_ratio"] = g.Ratio != nil, -1
	if g.Ratio != nil {
		p["max_ratio"] = *g.Ratio
	}
	for key, v := range map[string]*int{"max_seeding_time": g.SeedingMinutes, "max_inactive_seeding_time": g.InactiveMinutes} {
		p[key+"_enabled"], p[key] = v != nil, -1
		if v != nil {
			p[key] = *v
		}
	}
	p["max_ratio_act"] = 0

	// Behind a VPN, peers reach the port it forwards (0: none).
	p["listen_port"] = c.ListenPort
	if v := h.Settings.VPN(); v.HasVPN() {
		p["listen_port"] = v.ForwardedPort()
	}
	p["dht"], p["pex"] = c.DHT, c.PEX
	p["lsd"], p["upnp"], p["web_ui_upnp"] = false, false, false
	p["bypass_auth_subnet_whitelist_enabled"] = len(sec.BypassNetworks) > 0
	p["bypass_auth_subnet_whitelist"] = strings.Join(sec.BypassNetworks, "\n")
	p["web_ui_session_timeout"] = int(sessionTimeout.Seconds())
	// No lockout for wrong app passwords (auth.CheckAppPassword).
	p["web_ui_max_auth_fail_count"] = 0
	writeJSON(w, p)
}

// hourMinute splits "HH:MM".
func hourMinute(hhmm string) (int, int) {
	hh, mm, _ := strings.Cut(hhmm, ":")
	hi, _ := strconv.Atoi(hh)
	mi, _ := strconv.Atoi(mm)
	return hi, mi
}

// schedulerDays is qBittorrent's word for the schedule's days: 0 every
// day, 1 weekdays, 2 weekends, 3–9 one day from Monday. Umbra's days can be
// any set; one qBittorrent can't name is "every day".
func schedulerDays(days []int) int {
	d := slices.Clone(days)
	slices.Sort(d)
	switch {
	case slices.Equal(d, []int{1, 2, 3, 4, 5}):
		return 1
	case slices.Equal(d, []int{0, 6}):
		return 2
	case len(d) == 1:
		return 3 + (d[0]+6)%7 // Monday is 3, Sunday 9
	}
	return 0
}
