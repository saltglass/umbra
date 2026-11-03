package qbt

import (
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/saltglass/umbra/internal/engine"
	"github.com/saltglass/umbra/internal/torrents"
)

// torrent is one torrent as torrents/info and sync/maindata give it: all
// of qBittorrent 5.3's fields, in its names and types. Times are unix
// seconds, -1 for never; speeds bytes per second; limits -2 for "the
// global one" and -1 for none, as qBittorrent writes them.
type torrent struct {
	AddedOn                  int64   `json:"added_on"`
	AmountLeft               int64   `json:"amount_left"`
	AutoTMM                  bool    `json:"auto_tmm"`
	Availability             float64 `json:"availability"`
	Category                 string  `json:"category"`
	Comment                  string  `json:"comment"`
	Completed                int64   `json:"completed"`
	CompletionOn             int64   `json:"completion_on"`
	ConnectionsCount         int     `json:"connections_count"`
	ConnectionsLimit         int     `json:"connections_limit"`
	ContentPath              string  `json:"content_path"`
	CreatedBy                string  `json:"created_by"`
	CreationDate             int64   `json:"creation_date"`
	DlLimit                  int64   `json:"dl_limit"`
	Dlspeed                  int64   `json:"dlspeed"`
	DownloadPath             string  `json:"download_path"`
	Downloaded               int64   `json:"downloaded"`
	DownloadedSession        int64   `json:"downloaded_session"`
	ETA                      int64   `json:"eta"`
	FLPiecePrio              bool    `json:"f_l_piece_prio"`
	ForceStart               bool    `json:"force_start"`
	HasMetadata              bool    `json:"has_metadata"`
	Hash                     string  `json:"hash"`
	InactiveSeedingTimeLimit int64   `json:"inactive_seeding_time_limit"`
	InfohashV1               string  `json:"infohash_v1"`
	InfohashV2               string  `json:"infohash_v2"`
	LastActivity             int64   `json:"last_activity"`
	MagnetURI                string  `json:"magnet_uri"`
	MaxInactiveSeedingTime   int64   `json:"max_inactive_seeding_time"`
	MaxRatio                 float64 `json:"max_ratio"`
	MaxSeedingTime           int64   `json:"max_seeding_time"`
	Name                     string  `json:"name"`
	NumComplete              int     `json:"num_complete"`
	NumIncomplete            int     `json:"num_incomplete"`
	NumLeechs                int     `json:"num_leechs"`
	NumSeeds                 int     `json:"num_seeds"`
	PieceSize                int64   `json:"piece_size"`
	PiecesHave               int64   `json:"pieces_have"`
	PiecesNum                int     `json:"pieces_num"`
	Popularity               float64 `json:"popularity"`
	Priority                 int     `json:"priority"`
	Private                  bool    `json:"private"`
	Progress                 float64 `json:"progress"`
	Ratio                    float64 `json:"ratio"`
	RatioLimit               float64 `json:"ratio_limit"`
	Reannounce               int64   `json:"reannounce"`
	RootPath                 string  `json:"root_path"`
	SavePath                 string  `json:"save_path"`
	SeedingTime              int64   `json:"seeding_time"`
	SeedingTimeLimit         int64   `json:"seeding_time_limit"`
	SeenComplete             int64   `json:"seen_complete"`
	SeqDl                    bool    `json:"seq_dl"`
	ShareLimitAction         string  `json:"share_limit_action"`
	ShareLimitsMode          string  `json:"share_limits_mode"`
	Size                     int64   `json:"size"`
	State                    string  `json:"state"`
	SuperSeeding             bool    `json:"super_seeding"`
	Tags                     string  `json:"tags"`
	TimeActive               int64   `json:"time_active"`
	TotalSize                int64   `json:"total_size"`
	TotalWasted              int64   `json:"total_wasted"`
	Tracker                  string  `json:"tracker"`
	TrackersCount            int     `json:"trackers_count"`
	UpLimit                  int64   `json:"up_limit"`
	Uploaded                 int64   `json:"uploaded"`
	UploadedSession          int64   `json:"uploaded_session"`
	Upspeed                  int64   `json:"upspeed"`

	// sync/maindata's three more (torrents/info leaves them out; extra
	// fields there do no harm). A tracker error is a tracker's failure
	// answer, such as "Unregistered torrent".
	HasTrackerError       bool `json:"has_tracker_error"`
	HasTrackerWarning     bool `json:"has_tracker_warning"`
	HasOtherAnnounceError bool `json:"has_other_announce_error"`

	// With includeFiles and includeTrackers (torrents/info only).
	Files    []file    `json:"files,omitempty"`
	Trackers []tracker `json:"trackers,omitempty"`
}

// noETA is qBittorrent's "never": 100 days.
const noETA = 8640000

// unix is t in unix seconds, -1 for the zero time.
func unix(t time.Time) int64 {
	if t.IsZero() {
		return -1
	}
	return t.Unix()
}

// toTorrent puts a row in qBittorrent's words. priority is its place in
// the download queue (0 when finished).
func toTorrent(row torrents.Row, f *facts, magnet string, priority int, now time.Time) torrent {
	s := row.Status
	t := torrent{
		AddedOn: unix(s.Added), AmountLeft: s.Left, Availability: -1,
		Category: s.Category, Completed: s.Have, CompletionOn: -1,
		ConnectionsCount: s.Seeds + s.Peers, ConnectionsLimit: 100, ContentPath: s.ContentPath,
		CreationDate: -1, Dlspeed: s.Speed, Downloaded: s.Downloaded, DownloadedSession: s.Downloaded,
		ETA: noETA, ForceStart: s.Force, HasMetadata: s.State != engine.StateMetadata,
		Hash: s.Hash, InfohashV1: s.Hash, LastActivity: unix(s.Added),
		MagnetURI: magnet,
		Name:      s.Name, NumComplete: s.SwarmSeeds, NumIncomplete: s.SwarmPeers, NumLeechs: s.Peers, NumSeeds: s.Seeds,
		Priority: priority, Progress: s.Progress, Ratio: s.Ratio,
		SavePath: s.SavePath, SeedingTime: int64(s.SeedingTime.Seconds()), SeenComplete: -1,
		ShareLimitAction: "Default", ShareLimitsMode: "Default",
		Size: s.Size, State: stateOf(row), Tags: strings.Join(s.Tags, ", "),
		TimeActive: max(int64(now.Sub(s.Added).Seconds()), 0), TotalSize: s.TotalSize,
		TrackersCount: len(row.Trackers), Uploaded: s.Uploaded, UploadedSession: s.Uploaded, Upspeed: s.UpSpeed,
	}
	if s.ETA > 0 {
		t.ETA = int64(s.ETA.Seconds())
	}
	// Its own limits (-2: the global one), and the goals in force (its
	// own, its category's or the global ones; -1 is none), which Radarr
	// reads to decide when a download may be removed.
	l, in := s.Limits, s.InForce
	t.RatioLimit, t.SeedingTimeLimit, t.InactiveSeedingTimeLimit = l.Ratio, l.SeedingMinutes, l.InactiveMinutes
	t.MaxRatio, t.MaxSeedingTime, t.MaxInactiveSeedingTime = max(in.Ratio, -1), max(in.SeedingMinutes, -1), max(in.InactiveMinutes, -1)
	t.DlLimit, t.UpLimit = l.Down, l.Up
	if s.Completed != nil {
		t.CompletionOn, t.SeenComplete = s.Completed.Unix(), s.Completed.Unix()
	}
	if s.Speed > 0 || s.UpSpeed > 0 {
		t.LastActivity = now.Unix()
	} else if s.Completed != nil {
		t.LastActivity = s.Completed.Unix()
	}
	if f != nil {
		t.Comment, t.CreatedBy, t.CreationDate, t.Private = f.comment, f.createdBy, f.creationDate, f.private
		t.PieceSize, t.PiecesNum = f.pieceSize, f.pieces
		t.PiecesHave = piecesHave(s.Have, f.pieceSize, f.pieces)
		if f.multiFile {
			t.RootPath = s.ContentPath
		}
	}
	next := time.Time{}
	for _, tr := range row.Trackers {
		if tr.State == engine.TrackerWorking && t.Tracker == "" {
			t.Tracker = tr.URL
		}
		if tr.State == engine.TrackerError && tr.Message != "" {
			t.HasTrackerError = true
		}
		if !tr.NextAnnounce.IsZero() && (next.IsZero() || tr.NextAnnounce.Before(next)) {
			next = tr.NextAnnounce
		}
	}
	if !next.IsZero() {
		t.Reannounce = max(int64(next.Sub(now).Seconds()), 0)
	}
	return t
}

// stateOf is a torrent's state in qBittorrent's words. Umbra has no word
// of its own for "waiting for the VPN": it shows as stalled, which apps
// treat as "nothing is moving" (Radarr warns about it). A torrent its
// trackers have dropped keeps its state, as in qBittorrent: callers read
// the trackers' messages for that.
func stateOf(row torrents.Row) string {
	s := row.Status
	done := s.Left == 0 && s.State != engine.StateMetadata
	upDown := func(up, down string) string {
		if done {
			return up
		}
		return down
	}
	switch row.State {
	case torrents.StateError:
		return "error"
	case torrents.StateMissingFiles:
		return "missingFiles"
	case torrents.StateChecking:
		return upDown("checkingUP", "checkingDL")
	case torrents.StateMoving:
		return "moving"
	case torrents.StatePaused:
		return upDown("stoppedUP", "stoppedDL")
	case torrents.StateWaitingForVPN:
		return upDown("stalledUP", "stalledDL")
	}
	switch s.State {
	case engine.StateMetadata:
		if s.Force {
			return "forcedMetaDL"
		}
		return "metaDL"
	case engine.StateQueued:
		return upDown("queuedUP", "queuedDL")
	case engine.StateSeeding, engine.StateSeedingStalled:
		switch {
		case s.Force:
			return "forcedUP"
		case s.State == engine.StateSeedingStalled:
			return "stalledUP"
		}
		return "uploading"
	case engine.StateStalled:
		if s.Force {
			return "forcedDL"
		}
		return "stalledDL"
	}
	if s.Force {
		return "forcedDL"
	}
	return "downloading"
}

// filters are torrents/info's filter values (qBittorrent 5 renamed paused
// and resumed to stopped and running; older callers send the old names).
var filters = map[string]func(t torrent) bool{
	"all":                 func(torrent) bool { return true },
	"downloading":         func(t torrent) bool { return inStates(t, downloadingStates...) },
	"seeding":             func(t torrent) bool { return inStates(t, "uploading", "stalledUP", "forcedUP") },
	"completed":           func(t torrent) bool { return t.AmountLeft == 0 && t.HasMetadata },
	"stopped":             func(t torrent) bool { return strings.HasPrefix(t.State, "stopped") },
	"paused":              func(t torrent) bool { return strings.HasPrefix(t.State, "stopped") },
	"running":             func(t torrent) bool { return !strings.HasPrefix(t.State, "stopped") },
	"resumed":             func(t torrent) bool { return !strings.HasPrefix(t.State, "stopped") },
	"active":              func(t torrent) bool { return t.Dlspeed > 0 || t.Upspeed > 0 },
	"inactive":            func(t torrent) bool { return t.Dlspeed == 0 && t.Upspeed == 0 },
	"stalled":             func(t torrent) bool { return inStates(t, "stalledUP", "stalledDL") },
	"stalled_uploading":   func(t torrent) bool { return t.State == "stalledUP" },
	"stalled_downloading": func(t torrent) bool { return t.State == "stalledDL" },
	"checking":            func(t torrent) bool { return strings.HasPrefix(t.State, "checking") },
	"moving":              func(t torrent) bool { return t.State == "moving" },
	"errored":             func(t torrent) bool { return inStates(t, "error", "missingFiles") },
}

var downloadingStates = []string{"downloading", "metaDL", "forcedMetaDL", "stalledDL", "checkingDL", "forcedDL", "queuedDL", "stoppedDL"}

func inStates(t torrent, states ...string) bool {
	for _, s := range states {
		if t.State == s {
			return true
		}
	}
	return false
}

// torrentList builds every torrent in qBittorrent's words.
func (h *handlers) torrentList(e *engine.Engine) []torrent {
	rows := torrents.Rows(e)
	// The download queue's order: unfinished torrents by queue position.
	var unfinished []int
	for i, row := range rows {
		if row.Left > 0 || row.State == torrents.StateFetchingDetails {
			unfinished = append(unfinished, i)
		}
	}
	sort.SliceStable(unfinished, func(a, b int) bool { return rows[unfinished[a]].Position < rows[unfinished[b]].Position })
	priority := make(map[int]int, len(unfinished))
	for n, i := range unfinished {
		priority[i] = n + 1
	}
	now := time.Now()
	out := make([]torrent, len(rows))
	for i, row := range rows {
		f := h.facts.get(e, row.Hash)
		magnet, _ := e.Magnet(row.Hash)
		out[i] = toTorrent(row, f, magnet, priority[i], now)
	}
	return out
}

// info answers torrents/info: the list, filtered (filter, category, tag,
// hashes), sorted (sort, reverse) and paged (limit, offset).
func (h *handlers) info(w http.ResponseWriter, r *http.Request) {
	e, ok := h.engineOr503(w)
	if !ok {
		return
	}
	_ = param(r, "") // parses the form, so r.Form says which were sent
	keep := filters["all"]
	if f := param(r, "filter"); f != "" {
		if fn, ok := filters[f]; ok {
			keep = fn
		}
	}
	hashes, all := hashesParam(r, "hashes")
	want := map[string]bool{}
	for _, h := range hashes {
		want[h] = true
	}
	_, byCategory := r.Form["category"]
	_, byTag := r.Form["tag"]
	category, tag := param(r, "category"), param(r, "tag")
	withFiles, withTrackers := param(r, "includeFiles") == "true", param(r, "includeTrackers") == "true"

	list := []torrent{}
	for _, t := range h.torrentList(e) {
		switch {
		case !keep(t),
			len(want) > 0 && !all && !want[t.Hash],
			byCategory && t.Category != category,
			byTag && !hasTag(t, tag):
			continue
		}
		if withFiles {
			t.Files = h.fileList(e, t.Hash)
		}
		if withTrackers {
			t.Trackers = h.trackerList(e, t.Hash, false)
		}
		list = append(list, t)
	}
	if key := param(r, "sort"); key != "" {
		sortTorrents(list, key)
	}
	if param(r, "reverse") == "true" {
		for i, j := 0, len(list)-1; i < j; i, j = i+1, j-1 {
			list[i], list[j] = list[j], list[i]
		}
	}
	offset, _ := strconv.Atoi(param(r, "offset"))
	if offset < 0 {
		offset = max(len(list)+offset, 0)
	}
	list = list[min(offset, len(list)):]
	if limit, err := strconv.Atoi(param(r, "limit")); err == nil && limit > 0 && limit < len(list) {
		list = list[:limit]
	}
	writeJSON(w, list)
}

// hasTag: tag "" means torrents with no tags, as in qBittorrent.
func hasTag(t torrent, tag string) bool {
	if tag == "" {
		return t.Tags == ""
	}
	for _, x := range strings.Split(t.Tags, ", ") {
		if x == tag {
			return true
		}
	}
	return false
}

// sortTorrents sorts by one of the fields' names; an unknown one leaves
// the order.
func sortTorrents(list []torrent, key string) {
	get := fieldGetter(key)
	if get == nil {
		return
	}
	sort.SliceStable(list, func(i, j int) bool { return less(get(list[i]), get(list[j])) })
}

// piecesHave is how many pieces have verified bytes make. Every piece is
// pieceSize long but the last, which is shorter, so a remainder is the
// last piece: counting only whole pieceSizes would leave it out, and a
// finished torrent would look one piece short.
func piecesHave(have, pieceSize int64, pieces int) int64 {
	if pieceSize <= 0 || have <= 0 {
		return 0
	}
	return min((have+pieceSize-1)/pieceSize, int64(pieces))
}
