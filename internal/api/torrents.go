package api

import (
	"errors"
	"net/http"
	"net/url"

	"github.com/saltglass/umbra/internal/api/gen"
	"github.com/saltglass/umbra/internal/engine"
	"github.com/saltglass/umbra/internal/torrents"
	"github.com/saltglass/umbra/internal/validation"
)

// ListTorrents returns every torrent, as the list shows it.
func (h *Handlers) ListTorrents(w http.ResponseWriter, r *http.Request) {
	snap, err := h.Feed.Snapshot()
	if err != nil {
		h.writeEngineError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

// GetTransfer returns the totals for the top bar and status bar.
func (h *Handlers) GetTransfer(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, toTransfer(h.Torrents.Transfer()))
}

// AddTorrent adds a torrent from a magnet link or a .torrent file.
func (h *Handlers) AddTorrent(w http.ResponseWriter, r *http.Request) {
	var body gen.AddTorrent
	if !decode(w, r, &body) {
		return
	}
	req := torrents.AddRequest{
		Category: deref(body.Category), Stopped: deref(body.Paused), SavePath: deref(body.SavePath),
		Magnet: deref(body.Magnet), Torrent: deref(body.TorrentFile), Tags: deref(body.Tags),
	}
	if body.FilePriorities != nil {
		for _, p := range *body.FilePriorities {
			req.Priorities = append(req.Priorities, toPriority(p))
		}
	}
	hash, already, err := h.Torrents.Add(req)
	if _, invalid := validation.As(err); invalid || errors.Is(err, torrents.ErrNotRunning) {
		h.writeEngineError(w, r, err)
		return
	}
	if err != nil {
		// The engine's reasons are about the input ("that isn't a torrent
		// file", "the magnet link has no info hash").
		writeError(w, http.StatusUnprocessableEntity, "invalid", capitalize(err.Error())+".", nil)
		return
	}
	if !already {
		h.Feed.Poke()
	}
	writeJSON(w, http.StatusOK, gen.AddResult{Hash: hash, AlreadyAdded: already})
}

// TorrentAction pauses, resumes, force-starts, rechecks or moves torrents
// in the queue.
func (h *Handlers) TorrentAction(w http.ResponseWriter, r *http.Request) {
	var body gen.TorrentAction
	if !decode(w, r, &body) {
		return
	}
	if len(body.Hashes) == 0 {
		h.writeServiceError(w, r, validation.Errors{"hashes": "Choose at least one torrent."})
		return
	}
	e, err := h.Torrents.Engine()
	if err != nil {
		h.writeEngineError(w, r, err)
		return
	}
	switch body.Action {
	case gen.Pause:
		err = e.Stop(body.Hashes)
	case gen.Resume:
		err = e.Start(body.Hashes)
	case gen.ForceStart:
		err = e.ForceStart(body.Hashes, true)
	case gen.Reannounce:
		err = e.Reannounce(body.Hashes)
	case gen.QueueTop:
		err = e.Top(body.Hashes)
	case gen.QueueUp:
		err = e.Up(body.Hashes)
	case gen.QueueDown:
		err = e.Down(body.Hashes)
	case gen.QueueBottom:
		err = e.Bottom(body.Hashes)
	case gen.Recheck:
		for _, hash := range body.Hashes {
			if err = e.Recheck(hash); err != nil {
				break
			}
		}
	default:
		writeError(w, http.StatusBadRequest, "bad_request", "Unknown action.", nil)
		return
	}
	if err != nil {
		h.writeEngineError(w, r, err)
		return
	}
	h.Feed.Poke()
	w.WriteHeader(http.StatusNoContent)
}

// RemoveTorrents removes torrents, keeping or deleting their files.
func (h *Handlers) RemoveTorrents(w http.ResponseWriter, r *http.Request) {
	var body gen.RemoveTorrents
	if !decode(w, r, &body) {
		return
	}
	if len(body.Hashes) == 0 {
		h.writeServiceError(w, r, validation.Errors{"hashes": "Choose at least one torrent."})
		return
	}
	e, err := h.Torrents.Engine()
	if err != nil {
		h.writeEngineError(w, r, err)
		return
	}
	if err := e.Remove(body.Hashes, body.DeleteFiles); err != nil {
		h.writeEngineError(w, r, err)
		return
	}
	h.Logger.Info("torrents removed", "count", len(body.Hashes), "deleteFiles", body.DeleteFiles, "client", client(r).IP)
	h.Feed.Poke()
	w.WriteHeader(http.StatusNoContent)
}

// SetTorrentsCategory sets torrents' category; their files stay put.
func (h *Handlers) SetTorrentsCategory(w http.ResponseWriter, r *http.Request) {
	var body gen.TorrentsCategory
	if !decode(w, r, &body) {
		return
	}
	if err := h.Torrents.SetCategory(body.Hashes, body.Category); err != nil {
		h.writeEngineError(w, r, err)
		return
	}
	h.Feed.Poke()
	w.WriteHeader(http.StatusNoContent)
}

// SetTorrentsTags adds and removes tags on torrents.
func (h *Handlers) SetTorrentsTags(w http.ResponseWriter, r *http.Request) {
	var body gen.TorrentsTags
	if !decode(w, r, &body) {
		return
	}
	add, remove := torrents.CleanTags(deref(body.Add)), torrents.CleanTags(deref(body.Remove))
	var errs validation.Errors
	if len(body.Hashes) == 0 {
		errs.Add("hashes", "Choose at least one torrent.")
	}
	if len(add) == 0 && len(remove) == 0 {
		errs.Add("add", "Give a tag to add or remove.")
	}
	if err := errs.Err(); err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	e, ok := h.engineFor(w, r)
	if !ok {
		return
	}
	if err := e.SetTags(body.Hashes, add, remove); err != nil {
		h.writeEngineError(w, r, err)
		return
	}
	h.Feed.Poke()
	w.WriteHeader(http.StatusNoContent)
}

// MoveTorrents starts moving torrents' files to another folder.
func (h *Handlers) MoveTorrents(w http.ResponseWriter, r *http.Request) {
	var body gen.MoveTorrents
	if !decode(w, r, &body) {
		return
	}
	folder, err := h.Torrents.Move(body.Hashes, body.Folder)
	if err != nil {
		h.writeEngineError(w, r, err)
		return
	}
	h.Logger.Info("moving torrents", "count", len(body.Hashes), "folder", folder, "client", client(r).IP)
	h.Feed.Poke()
	w.WriteHeader(http.StatusNoContent)
}

// SetTorrentFilePriorities sets the priority of some of a torrent's files.
func (h *Handlers) SetTorrentFilePriorities(w http.ResponseWriter, r *http.Request, hash gen.Hash) {
	var body gen.FilePriorities
	if !decode(w, r, &body) {
		return
	}
	files := make(map[int]engine.Priority, len(body.Files))
	var errs validation.Errors
	if len(body.Files) == 0 {
		errs.Add("files", "Choose at least one file.")
	}
	for _, f := range body.Files {
		if !f.Priority.Valid() {
			errs.Add("files", "A file's priority is skip, normal or high.")
			break
		}
		files[f.Index] = toPriority(f.Priority)
	}
	if err := errs.Err(); err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	e, ok := h.engineFor(w, r)
	if !ok {
		return
	}
	if err := e.SetFilePriorities(hash, files); err != nil {
		h.writeDetailError(w, r, err)
		return
	}
	h.Feed.Poke()
	w.WriteHeader(http.StatusNoContent)
}

// writeEngineError answers the engine's errors: not running (503), an
// unknown torrent (404), or anything else as a plain-English 409.
func (h *Handlers) writeEngineError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, torrents.ErrNotRunning):
		writeError(w, http.StatusServiceUnavailable, "engine_down", capitalize(err.Error())+".", nil)
	case errors.Is(err, engine.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "One of those torrents isn't in Umbra (removed meanwhile?). Nothing was changed.", nil)
	case errors.Is(err, engine.ErrNoDetails):
		writeError(w, http.StatusConflict, "no_details", capitalize(err.Error())+".", nil)
	default:
		if _, ok := validation.As(err); ok {
			h.writeServiceError(w, r, err)
			return
		}
		h.Logger.Warn("a torrent action failed", "path", r.URL.Path, "error", err)
		writeError(w, http.StatusConflict, "engine", capitalize(err.Error())+".", nil)
	}
}

// toTorrents maps the engine's torrents to the list's rows.
func toTorrents(e *engine.Engine) []gen.Torrent {
	rows := torrents.Rows(e)
	out := make([]gen.Torrent, len(rows))
	for i, row := range rows {
		out[i] = toTorrent(row)
	}
	return out
}

func toTorrent(row torrents.Row) gen.Torrent {
	s := row.Status
	t := gen.Torrent{
		Hash: s.Hash, Name: s.Name, Size: s.Size, Progress: s.Progress,
		DownSpeed: s.Speed, UpSpeed: s.UpSpeed, Ratio: s.Ratio,
		Category: s.Category, Tags: s.Tags, AddedAt: s.Added, CompletedAt: s.Completed,
		SavePath: s.SavePath, Seeds: s.Seeds, SeedsTotal: s.SwarmSeeds, Peers: s.Peers, PeersTotal: s.SwarmPeers,
		Downloaded: s.Downloaded, Uploaded: s.Uploaded, SeedTimeSeconds: int64(s.SeedingTime.Seconds()),
		QueuePosition: row.QueuePosition,
	}
	if t.Tags == nil {
		t.Tags = []string{}
	}
	if s.ETA > 0 {
		eta := int64(s.ETA.Seconds())
		t.EtaSeconds = &eta
	}
	if len(row.Trackers) > 0 {
		if u, err := url.Parse(row.Trackers[0].URL); err == nil && u.Hostname() != "" {
			host := u.Hostname()
			t.Tracker = &host
		}
	}
	t.State = toState(row.State)
	if row.Message != "" {
		t.Error = &row.Message
	}
	if s.OwnFiles {
		own := true
		t.MadeFromOwnFiles = &own
	}
	if w := row.Space; w != nil && row.State == torrents.StateWaitingForSpace {
		t.SpaceWait = &gen.SpaceWait{Need: w.Need, Free: w.Free, Keep: w.Keep, Others: w.Others}
	}
	return t
}

// toState puts a torrent's state into the list's words: a torrent its
// trackers have dropped shows as an error, with their message.
func toState(s torrents.State) gen.TorrentState {
	switch s {
	case torrents.StateError, torrents.StateUnregistered:
		return gen.TorrentStateError
	case torrents.StateMissingFiles:
		return gen.TorrentStateMissingFiles
	case torrents.StateChecking:
		return gen.TorrentStateChecking
	case torrents.StateMoving:
		return gen.TorrentStateMoving
	case torrents.StatePaused:
		return gen.TorrentStatePaused
	case torrents.StateWaitingForVPN:
		return gen.TorrentStateWaitingForVpn
	case torrents.StateFetchingDetails:
		return gen.TorrentStateFetchingDetails
	case torrents.StateWaitingForSpace:
		return gen.TorrentStateWaitingForSpace
	case torrents.StateQueued:
		return gen.TorrentStateQueued
	case torrents.StateSeeding:
		return gen.TorrentStateSeeding
	}
	return gen.TorrentStateDownloading
}

func toTransfer(t torrents.Transfer) gen.Transfer {
	out := gen.Transfer{
		DownSpeed: t.Down, UpSpeed: t.Up, DownLimit: t.DownLimit, UpLimit: t.UpLimit, SlowMode: t.SlowMode,
		SessionDownloaded: t.SessionDown, SessionUploaded: t.SessionUp, FreeSpace: t.FreeSpace,
		Incoming: t.Incoming, DhtNodes: t.DHTNodes, Vpn: gen.VpnState(t.VPN), LowSpace: t.LowSpace,
		VpnHeldReason: heldReasonOut(t.VPNHeldReason),
	}
	if t.VPNIP != "" {
		ip := t.VPNIP
		out.VpnIp = &ip
	}
	if t.Problem != "" {
		out.EngineProblem = &gen.EngineProblem{Message: t.Problem, PortBusy: t.PortBusy}
	}
	return out
}

func toPriority(p gen.FilePriority) engine.Priority {
	switch p {
	case gen.Skip:
		return engine.PrioritySkip
	case gen.High:
		return engine.PriorityHigh
	}
	return engine.PriorityNormal
}

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

// capitalize makes an engine message start like a sentence.
func capitalize(s string) string {
	if s == "" || s[0] < 'a' || s[0] > 'z' {
		return s
	}
	return string(s[0]-32) + s[1:]
}
