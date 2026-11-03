package api

import (
	"bytes"
	"errors"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/anacrolix/torrent/metainfo"

	"github.com/saltglass/umbra/internal/api/gen"
	"github.com/saltglass/umbra/internal/engine"
	"github.com/saltglass/umbra/internal/validation"
)

// The detail panel's calls: one torrent's row, and its trackers, peers and
// files. Each tab asks only for what it shows, so the Peers tab can poll
// without the rest coming along.

// GetTorrent returns one torrent's row, as the list shows it.
func (h *Handlers) GetTorrent(w http.ResponseWriter, r *http.Request, hash gen.Hash) {
	e, ok := h.engineFor(w, r)
	if !ok {
		return
	}
	if t, ok := findRow(e, hash); ok {
		writeJSON(w, http.StatusOK, t)
		return
	}
	writeTorrentNotFound(w)
}

// GetTorrentTrackers returns a torrent's trackers and how each is doing.
func (h *Handlers) GetTorrentTrackers(w http.ResponseWriter, r *http.Request, hash gen.Hash) {
	e, ok := h.engineFor(w, r)
	if !ok {
		return
	}
	trs, err := e.Trackers(hash)
	if err != nil {
		h.writeDetailError(w, r, err)
		return
	}
	out := gen.TrackerList{Trackers: make([]gen.Tracker, 0, len(trs))}
	for _, tr := range trs {
		out.Trackers = append(out.Trackers, toTracker(tr))
	}
	private, err := e.Private(hash)
	if err != nil {
		h.writeDetailError(w, r, err)
		return
	}
	out.Dht, out.Pex = otherSources(e.Config(), private)
	writeJSON(w, http.StatusOK, out)
}

// otherSources says whether a torrent finds peers through the DHT and peer
// exchange: as the engine is set up, and never when it's private.
func otherSources(cfg engine.Config, private bool) (dht, pex bool) {
	return cfg.DHT && !private, cfg.PEX && !private
}

// SetTorrentTrackers replaces a torrent's trackers.
func (h *Handlers) SetTorrentTrackers(w http.ResponseWriter, r *http.Request, hash gen.Hash) {
	var body gen.TrackerTiers
	if !decode(w, r, &body) {
		return
	}
	e, ok := h.engineFor(w, r)
	if !ok {
		return
	}
	if err := e.SetTrackers(hash, body.Tiers); err != nil {
		h.writeTrackerError(w, r, err)
		return
	}
	h.Feed.Poke()
	w.WriteHeader(http.StatusNoContent)
}

// AddTorrentTrackers adds trackers to a torrent.
func (h *Handlers) AddTorrentTrackers(w http.ResponseWriter, r *http.Request, hash gen.Hash) {
	var body gen.TrackerUrls
	if !decode(w, r, &body) {
		return
	}
	if len(body.Urls) == 0 {
		h.writeServiceError(w, r, validation.Errors{"urls": "Give at least one tracker address."})
		return
	}
	e, ok := h.engineFor(w, r)
	if !ok {
		return
	}
	if err := e.AddTrackers(hash, body.Urls); err != nil {
		h.writeTrackerError(w, r, err)
		return
	}
	h.Feed.Poke()
	w.WriteHeader(http.StatusNoContent)
}

// writeTrackerError answers an error from editing trackers: a bad address
// is the person's to fix (422).
func (h *Handlers) writeTrackerError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, engine.ErrBadTracker) {
		_, detail, _ := strings.Cut(err.Error(), ": ")
		h.writeServiceError(w, r, validation.Errors{"trackers": "That isn't a tracker address: " + detail + "."})
		return
	}
	h.writeDetailError(w, r, err)
}

// GetTorrentPeers returns the peers a torrent is connected to.
func (h *Handlers) GetTorrentPeers(w http.ResponseWriter, r *http.Request, hash gen.Hash) {
	e, ok := h.engineFor(w, r)
	if !ok {
		return
	}
	peers, err := e.Peers(hash)
	if err != nil {
		h.writeDetailError(w, r, err)
		return
	}
	out := gen.PeerList{Peers: make([]gen.Peer, 0, len(peers))}
	for _, p := range peers {
		gp := gen.Peer{
			Address: p.Addr, Encrypted: p.Encrypted, Incoming: p.Incoming,
			Progress: p.Progress, DownSpeed: p.Down, UpSpeed: p.Up,
		}
		if p.Client != "" {
			gp.Client = &p.Client
		}
		out.Peers = append(out.Peers, gp)
	}
	writeJSON(w, http.StatusOK, out)
}

// GetTorrentFiles returns a torrent's files with their progress and
// priority.
func (h *Handlers) GetTorrentFiles(w http.ResponseWriter, r *http.Request, hash gen.Hash) {
	e, ok := h.engineFor(w, r)
	if !ok {
		return
	}
	files, err := e.Files(hash)
	if err != nil {
		h.writeDetailError(w, r, err)
		return
	}
	out := gen.FileList{Files: make([]gen.TorrentFile, 0, len(files))}
	for _, f := range files {
		out.Files = append(out.Files, gen.TorrentFile{
			Index: f.Index, Path: f.Path, Size: f.Size, Done: f.Have, Priority: fromPriority(f.Priority),
		})
	}
	writeJSON(w, http.StatusOK, out)
}

// GetTorrentMagnet returns the torrent's magnet link.
func (h *Handlers) GetTorrentMagnet(w http.ResponseWriter, r *http.Request, hash gen.Hash) {
	e, ok := h.engineFor(w, r)
	if !ok {
		return
	}
	link, err := e.Magnet(hash)
	if err != nil {
		h.writeDetailError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, gen.MagnetLink{Magnet: link})
}

// ExportTorrentFile sends the .torrent file as a download.
func (h *Handlers) ExportTorrentFile(w http.ResponseWriter, r *http.Request, hash gen.Hash) {
	e, ok := h.engineFor(w, r)
	if !ok {
		return
	}
	src, err := e.Source(hash)
	if err != nil {
		h.writeDetailError(w, r, err)
		return
	}
	if len(src.Torrent) == 0 {
		writeError(w, http.StatusConflict, "no_details", "This torrent's details haven't arrived yet, so there's no .torrent file to export. Copy its magnet link instead.", nil)
		return
	}
	// Named after the torrent, as it names itself.
	name := normalHash(hash)
	if mi, err := metainfo.Load(bytes.NewReader(src.Torrent)); err == nil {
		if info, err := mi.UnmarshalInfo(); err == nil && info.Name != "" {
			name = info.Name
		}
	}
	disposition := mime.FormatMediaType("attachment", map[string]string{"filename": name + ".torrent"})
	if disposition == "" { // a name it can't encode
		disposition = mime.FormatMediaType("attachment", map[string]string{"filename": normalHash(hash) + ".torrent"})
	}
	w.Header().Set("Content-Type", "application/x-bittorrent")
	w.Header().Set("Content-Disposition", disposition)
	_, _ = w.Write(src.Torrent)
}

func toTracker(tr engine.TrackerStatus) gen.Tracker {
	out := gen.Tracker{Url: tr.URL, Tier: tr.Tier}
	switch tr.State {
	case engine.TrackerWorking:
		out.State = gen.TrackerStateWorking
		out.Seeds, out.Peers = &tr.Seeds, &tr.Peers
	case engine.TrackerError:
		out.State = gen.TrackerStateError
		if tr.Message != "" {
			out.Message = &tr.Message
		}
	default:
		out.State = gen.TrackerStateNotContacted
	}
	out.LastAnnounce, out.NextAnnounce = timeOrNil(tr.LastAnnounce), timeOrNil(tr.NextAnnounce)
	return out
}

func fromPriority(p engine.Priority) gen.FilePriority {
	switch p {
	case engine.PrioritySkip:
		return gen.Skip
	case engine.PriorityHigh:
		return gen.High
	}
	return gen.Normal
}

// normalHash is a hash as the engine writes it (lower case).
func normalHash(hash string) string { return strings.ToLower(strings.TrimSpace(hash)) }

func timeOrNil(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

// engineFor is the running engine, or answers 503 and returns false.
func (h *Handlers) engineFor(w http.ResponseWriter, r *http.Request) (*engine.Engine, bool) {
	e, err := h.Torrents.Engine()
	if err != nil {
		h.writeEngineError(w, r, err)
		return nil, false
	}
	return e, true
}

// writeDetailError answers an error from asking about one torrent: an
// unknown hash is a 404 that says so (not writeEngineError's "nothing was
// changed", which is about actions).
func (h *Handlers) writeDetailError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, engine.ErrNotFound) {
		writeTorrentNotFound(w)
		return
	}
	h.writeEngineError(w, r, err)
}

func writeTorrentNotFound(w http.ResponseWriter) {
	writeError(w, http.StatusNotFound, "not_found", "Umbra has no torrent with that hash (removed meanwhile?).", nil)
}
