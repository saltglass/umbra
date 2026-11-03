package qbt

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"

	"github.com/saltglass/umbra/internal/settings"
)

// The calls that change Umbra's settings. Only speed limits, slow mode,
// queue sizes and the default folder can be changed this way. Sign-in,
// the bypass list, the VPN, peer discovery and the listen port never are,
// whatever is sent: an app has no business changing them, and qBittorrent's
// other preferences have no equivalent in Umbra. Those are accepted and
// ignored, so callers that send them keep working.

// kb turns qBittorrent's bytes per second into Umbra's KB/s: 0 or less is
// no limit, and a limit never rounds down to none.
func kb(bytesPerSecond int64) int {
	if bytesPerSecond <= 0 {
		return 0
	}
	return int((bytesPerSecond + 1023) >> 10)
}

func (h *handlers) saveSpeed(w http.ResponseWriter, r *http.Request, change func(*settings.Speed)) {
	sp := h.Settings.Speed()
	change(&sp)
	if _, err := h.Settings.SaveSpeed(r.Context(), sp); err != nil {
		h.conflict(w, r, err)
		return
	}
	ok(w)
}

// toggleSlowMode switches slow mode (qBittorrent's alternative speed
// limits) on or off.
func (h *handlers) toggleSlowMode(w http.ResponseWriter, r *http.Request) {
	h.saveSpeed(w, r, func(s *settings.Speed) { s.SlowMode = !s.SlowMode })
}

func (h *handlers) setSlowMode(w http.ResponseWriter, r *http.Request) {
	if !required(w, r, "mode") {
		return
	}
	mode := param(r, "mode")
	if mode != "0" && mode != "1" {
		text(w, http.StatusBadRequest, "Bad Request")
		return
	}
	h.saveSpeed(w, r, func(s *settings.Speed) { s.SlowMode = mode == "1" })
}

// setGlobalLimit sets the normal download or upload limit (not slow
// mode's), bytes per second.
func (h *handlers) setGlobalLimit(up bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !required(w, r, "limit") {
			return
		}
		limit, err := strconv.ParseInt(param(r, "limit"), 10, 64)
		if err != nil {
			text(w, http.StatusBadRequest, "Bad Request")
			return
		}
		h.saveSpeed(w, r, func(s *settings.Speed) {
			if up {
				s.UploadLimitKBs = kb(limit)
			} else {
				s.DownloadLimitKBs = kb(limit)
			}
		})
	}
}

// globalLimit is the limit in force now (slow mode's while it's on), in
// bytes per second; 0 is none.
func (h *handlers) globalLimit(up bool) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		t := h.Torrents.Transfer()
		limit := t.DownLimit
		if up {
			limit = t.UpLimit
		}
		text(w, http.StatusOK, strconv.FormatInt(limit, 10))
	}
}

// settable are the preferences app/setPreferences changes; everything
// else is ignored.
var settable = []string{
	"dl_limit", "up_limit", "alt_dl_limit", "alt_up_limit",
	"max_active_downloads", "max_active_uploads", "save_path",
}

// setPreferences changes the few preferences Umbra has (settable). It
// answers 200 whatever is sent, as qBittorrent does; a value Umbra can't
// use (a folder that doesn't exist) is left out and logged.
func (h *handlers) setPreferences(w http.ResponseWriter, r *http.Request) {
	var p map[string]any
	if err := json.Unmarshal([]byte(param(r, "json")), &p); err != nil {
		ok(w)
		return
	}
	number := func(k string) (int64, bool) {
		f, isNum := p[k].(float64)
		return int64(f), isNum
	}
	var changed []string
	for k := range p {
		if slices.Contains(settable, k) {
			changed = append(changed, k)
		}
	}
	slices.Sort(changed)

	sp, speedChanged := h.Settings.Speed(), false
	for k, to := range map[string]*int{
		"dl_limit": &sp.DownloadLimitKBs, "up_limit": &sp.UploadLimitKBs,
		"alt_dl_limit": &sp.SlowDownloadKBs, "alt_up_limit": &sp.SlowUploadKBs,
	} {
		if v, isNum := number(k); isNum && kb(v) != *to {
			*to, speedChanged = kb(v), true
		}
	}
	if speedChanged {
		if _, err := h.Settings.SaveSpeed(r.Context(), sp); err != nil {
			h.Logger.Warn("an app's speed limits weren't saved", "error", err)
		}
	}

	q := h.Settings.Queue()
	if v, isNum := number("max_active_downloads"); isNum {
		q.MaxActiveDownloads = int(v)
		if v <= 0 { // qBittorrent's "no limit"
			q.MaxActiveDownloads = settings.MaxMaxActiveDownloads
		}
	}
	if v, isNum := number("max_active_uploads"); isNum {
		q.MaxActiveSeeds = int(max(v, 0)) // 0 is no limit in Umbra, -1 in qBittorrent
	}
	if q != h.Settings.Queue() {
		if _, err := h.Settings.SaveQueue(r.Context(), q); err != nil {
			h.Logger.Warn("an app's queue sizes weren't saved", "error", err)
		}
	}

	if folder, isText := p["save_path"].(string); isText {
		d := h.Settings.Downloads()
		if folder != d.Folder && folder != h.Torrents.CategoryFolder("") {
			d.Folder = folder
			if _, err := h.Settings.SaveDownloads(r.Context(), d); err != nil {
				h.Logger.Warn("an app's download folder wasn't saved", "folder", folder, "error", err)
			}
		}
	}
	if len(changed) > 0 {
		h.Logger.Info("an app changed settings", "preferences", changed, "client", client(r).IP)
	}
	ok(w)
}
