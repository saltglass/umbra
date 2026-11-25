package qbt

import (
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/saltglass/umbra/internal/engine"
)

// engineOr503 is the running engine, or answers 503. (An engine held by
// the VPN is running: its torrents are listed as stalled.) Answering an
// empty list instead would tell Radarr its downloads were gone.
func (h *handlers) engineOr503(w http.ResponseWriter) (*engine.Engine, bool) {
	e, err := h.Torrents.Engine()
	if err != nil {
		text(w, http.StatusServiceUnavailable, "Service Unavailable")
		return nil, false
	}
	return e, true
}

// oneTorrent reads the hash parameter of the calls about one torrent,
// answering qBittorrent's 400 or 404 when there's none or it's unknown.
func (h *handlers) oneTorrent(w http.ResponseWriter, r *http.Request) (*engine.Engine, string, bool) {
	hash := param(r, "hash")
	if hash == "" {
		missing(w, "hash")
		return nil, "", false
	}
	e, ok := h.engineOr503(w)
	if !ok {
		return nil, "", false
	}
	if _, err := e.Layout(hash); err != nil {
		text(w, http.StatusNotFound, "Not Found")
		return nil, "", false
	}
	return e, normal(hash), true
}

// properties answers torrents/properties: one torrent's General tab.
func (h *handlers) properties(w http.ResponseWriter, r *http.Request) {
	e, hash, ok := h.oneTorrent(w, r)
	if !ok {
		return
	}
	var t *torrent
	for _, x := range h.torrentList(e) {
		if x.Hash == hash {
			t = &x
			break
		}
	}
	if t == nil {
		text(w, http.StatusNotFound, "Not Found")
		return
	}
	trs, _ := e.Trackers(hash)
	seeds, peers := t.NumComplete, t.NumIncomplete
	for _, tr := range trs {
		seeds, peers = max(seeds, tr.Seeds), max(peers, tr.Peers)
	}
	writeJSON(w, map[string]any{
		"addition_date": t.AddedOn, "availability": max(t.Availability, 0), "comment": t.Comment,
		"completion_date": t.CompletionOn, "created_by": t.CreatedBy, "creation_date": t.CreationDate,
		"dl_limit": orNone(t.DlLimit), "dl_speed": t.Dlspeed, "dl_speed_avg": -1, "download_path": t.DownloadPath,
		"eta": t.ETA, "has_metadata": t.HasMetadata, "hash": t.Hash, "infohash_v1": t.InfohashV1, "infohash_v2": "",
		"is_private": t.Private, "private": t.Private, "last_seen": t.SeenComplete, "name": t.Name,
		"nb_connections": t.ConnectionsCount, "nb_connections_limit": t.ConnectionsLimit,
		"peers": t.NumLeechs, "peers_total": peers, "seeds": t.NumSeeds, "seeds_total": seeds,
		"piece_size": t.PieceSize, "pieces_have": t.PiecesHave, "pieces_num": t.PiecesNum,
		"popularity": t.Popularity, "progress": t.Progress, "reannounce": t.Reannounce,
		"save_path": t.SavePath, "seeding_time": t.SeedingTime, "share_ratio": t.Ratio,
		"time_elapsed": t.TimeActive, "total_downloaded": t.Downloaded, "total_downloaded_session": t.DownloadedSession,
		"total_size": t.TotalSize, "total_uploaded": t.Uploaded, "total_uploaded_session": t.UploadedSession,
		"total_wasted": 0, "up_limit": orNone(t.UpLimit), "up_speed": t.Upspeed, "up_speed_avg": -1,
	})
}

// orNone is a speed limit as properties gives it: -1 for none.
func orNone(limit int64) int64 {
	if limit <= 0 {
		return -1
	}
	return limit
}

// tracker is one row of torrents/trackers. qBittorrent lists the DHT,
// peer exchange and local discovery first, as pseudo-trackers, then one
// row per tracker, with one "endpoint" per address it announces from.
type tracker struct {
	URL           string     `json:"url"`
	Status        int        `json:"status"`
	Tier          int        `json:"tier"`
	NumPeers      int        `json:"num_peers"`
	NumSeeds      int        `json:"num_seeds"`
	NumLeeches    int        `json:"num_leeches"`
	NumDownloaded int        `json:"num_downloaded"`
	Msg           string     `json:"msg"`
	MinAnnounce   *int64     `json:"min_announce,omitempty"`
	NextAnnounce  *int64     `json:"next_announce,omitempty"`
	Updating      *bool      `json:"updating,omitempty"`
	Endpoints     []endpoint `json:"endpoints,omitempty"`
}

type endpoint struct {
	Name          string `json:"name"`
	BTVersion     int    `json:"bt_version"`
	Status        int    `json:"status"`
	Msg           string `json:"msg"`
	NumPeers      int    `json:"num_peers"`
	NumSeeds      int    `json:"num_seeds"`
	NumLeeches    int    `json:"num_leeches"`
	NumDownloaded int    `json:"num_downloaded"`
	MinAnnounce   int64  `json:"min_announce"`
	NextAnnounce  int64  `json:"next_announce"`
	Updating      bool   `json:"updating"`
}

// qBittorrent's tracker statuses.
const (
	trackerDisabled     = 0
	trackerNotContacted = 1
	trackerWorking      = 2
	trackerNotWorking   = 4
	trackerError        = 5 // the tracker answered with a failure ("Unregistered torrent")
)

func (h *handlers) trackers(w http.ResponseWriter, r *http.Request) {
	e, hash, ok := h.oneTorrent(w, r)
	if !ok {
		return
	}
	writeJSON(w, h.trackerList(e, hash, true))
}

// trackerList is a torrent's trackers in torrents/trackers' form, with or
// without the pseudo-trackers first (torrents/info's includeTrackers
// leaves them out).
func (h *handlers) trackerList(e *engine.Engine, hash string, pseudos bool) []tracker {
	private, _ := e.Private(hash)
	cfg := e.Config()
	pseudo := func(name string, on bool) tracker {
		t := tracker{URL: "** [" + name + "] **", Tier: -1}
		switch {
		case private:
			t.Msg = "This torrent is private"
		case on:
			t.Status = trackerWorking
		}
		return t
	}
	out := []tracker{}
	if pseudos {
		out = append(out, pseudo("DHT", cfg.DHT), pseudo("PeX", cfg.PEX), pseudo("LSD", false))
	}
	trs, _ := e.Trackers(hash)
	for _, tr := range trs {
		t := tracker{URL: tr.URL, Tier: tr.Tier, NumPeers: -1, NumSeeds: -1, NumLeeches: -1, NumDownloaded: -1}
		switch tr.State {
		case engine.TrackerWorking:
			t.Status, t.NumSeeds, t.NumLeeches = trackerWorking, tr.Seeds, tr.Peers
			t.NumPeers = tr.Seeds + tr.Peers
		case engine.TrackerError:
			t.Status, t.Msg = trackerNotWorking, tr.Message
			if tr.Message != "" {
				t.Status = trackerError
			}
		default:
			t.Status = trackerNotContacted
		}
		next := unix(tr.NextAnnounce)
		updating := false
		t.MinAnnounce, t.NextAnnounce, t.Updating = &next, &next, &updating
		t.Endpoints = []endpoint{{
			Name: "0.0.0.0:" + strconv.Itoa(e.Port()), BTVersion: 1, Status: t.Status, Msg: t.Msg,
			NumPeers: t.NumPeers, NumSeeds: t.NumSeeds, NumLeeches: t.NumLeeches, NumDownloaded: -1,
			MinAnnounce: next, NextAnnounce: next,
		}}
		out = append(out, t)
	}
	return out
}

// file is one row of torrents/files. Priorities are qBittorrent's: 0
// skip, 1 normal, 6 high.
type file struct {
	Availability float64 `json:"availability"`
	Index        int     `json:"index"`
	IsSeed       *bool   `json:"is_seed,omitempty"`
	Name         string  `json:"name"`
	PieceRange   [2]int  `json:"piece_range"`
	Priority     int     `json:"priority"`
	Progress     float64 `json:"progress"`
	Size         int64   `json:"size"`
}

func (h *handlers) files(w http.ResponseWriter, r *http.Request) {
	e, hash, ok := h.oneTorrent(w, r)
	if !ok {
		return
	}
	list := h.fileList(e, hash)
	if list == nil {
		list = []file{}
	}
	if idx := param(r, "indexes"); idx != "" {
		want := map[int]bool{}
		for _, s := range strings.Split(idx, "|") {
			if n, err := strconv.Atoi(s); err == nil {
				want[n] = true
			}
		}
		list = slices.DeleteFunc(list, func(f file) bool { return !want[f.Index] })
	}
	writeJSON(w, list)
}

// fileList is a torrent's files in torrents/files' form (none while its
// details are still coming).
func (h *handlers) fileList(e *engine.Engine, hash string) []file {
	fs, err := e.Files(hash)
	if err != nil {
		return nil
	}
	f := h.facts.get(e, hash)
	out := make([]file, 0, len(fs))
	seed := true
	for _, x := range fs {
		seed = seed && (x.Have == x.Size || x.Priority == engine.PrioritySkip)
	}
	for _, x := range fs {
		row := file{Index: x.Index, Name: x.Path, Size: x.Size, PieceRange: f.pieceRange(x.Index, x.Size), Availability: 0}
		if x.Size > 0 {
			row.Progress = float64(x.Have) / float64(x.Size)
		} else {
			row.Progress = 1
		}
		switch x.Priority {
		case engine.PrioritySkip:
			row.Priority = 0
		case engine.PriorityHigh:
			row.Priority = 6
		default:
			row.Priority = 1
		}
		if seed {
			row.Availability = -1
		}
		if x.Index == 0 {
			// qBittorrent gives the first file is_seed whether it's true or not.
			row.IsSeed = &seed
		}
		out = append(out, row)
	}
	return out
}

// category is one entry of torrents/categories. Share limits are the
// global ones (-2) until M4.
type category struct {
	Name                     string  `json:"name"`
	SavePath                 string  `json:"savePath"`
	DownloadPath             *string `json:"download_path"`
	InactiveSeedingTimeLimit int     `json:"inactive_seeding_time_limit"`
	RatioLimit               float64 `json:"ratio_limit"`
	SeedingTimeLimit         int     `json:"seeding_time_limit"`
	ShareLimitAction         string  `json:"share_limit_action"`
	ShareLimitsMode          string  `json:"share_limits_mode"`
}

func (h *handlers) categoryMap() map[string]category {
	out := map[string]category{}
	for _, c := range h.Settings.Downloads().Categories {
		out[c.Name] = category{
			Name: c.Name, SavePath: c.Folder,
			RatioLimit: categoryRatio(c.Ratio), SeedingTimeLimit: categoryMinutes(c.SeedingMinutes),
			InactiveSeedingTimeLimit: categoryMinutes(c.InactiveMinutes),
			ShareLimitAction:         "Default", ShareLimitsMode: "Default",
		}
	}
	return out
}

// categoryRatio and categoryMinutes write a category's goal as qBittorrent
// does: -2 follows the global one, -1 is none.
func categoryRatio(v *float64) float64 {
	switch {
	case v == nil:
		return -2
	case *v < 0:
		return -1
	}
	return *v
}

func categoryMinutes(v *int) int {
	switch {
	case v == nil:
		return -2
	case *v < 0:
		return -1
	}
	return *v
}

func (h *handlers) categories(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, h.categoryMap())
}

// tagList is every tag on a torrent, and those apps made before using
// them, sorted.
func (h *handlers) tagList(e *engine.Engine) []string {
	out := h.madeTags.list()
	for _, s := range e.List() {
		for _, t := range s.Tags {
			if !slices.Contains(out, t) {
				out = append(out, t)
			}
		}
	}
	slices.Sort(out)
	return out
}

func (h *handlers) tags(w http.ResponseWriter, _ *http.Request) {
	e, ok := h.engineOr503(w)
	if !ok {
		return
	}
	writeJSON(w, h.tagList(e))
}

// transfer is transfer/info, and the part of sync/maindata's server_state
// it shares.
func (h *handlers) transfer() map[string]any {
	t := h.Torrents.Transfer()
	status := "firewalled"
	switch {
	case t.Incoming:
		status = "connected"
	case t.Port == 0:
		status = "disconnected"
	}
	return map[string]any{
		"connection_status": status, "dht_nodes": t.DHTNodes,
		"dl_info_data": t.SessionDown, "dl_info_speed": t.Down, "dl_rate_limit": t.DownLimit,
		"up_info_data": t.SessionUp, "up_info_speed": t.Up, "up_rate_limit": t.UpLimit,
		"last_external_address_v4": t.VPNIP, "last_external_address_v6": "",
	}
}

func (h *handlers) transferInfo(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, h.transfer())
}

// speedLimitsMode is 1 while slow mode (qBittorrent's alternative speed
// limits) is on.
func (h *handlers) speedLimitsMode(w http.ResponseWriter, _ *http.Request) {
	mode := "0"
	if h.Settings.Speed().SlowMode {
		mode = "1"
	}
	text(w, http.StatusOK, mode)
}

// normal is a hash as the engine writes it (lower case).
func normal(hash string) string { return strings.ToLower(strings.TrimSpace(hash)) }
