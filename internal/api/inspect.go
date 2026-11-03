package api

import (
	"bytes"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/anacrolix/torrent/metainfo"

	"github.com/saltglass/umbra/internal/api/gen"
	"github.com/saltglass/umbra/internal/engine"
	"github.com/saltglass/umbra/internal/torrents"
	"github.com/saltglass/umbra/internal/validation"
)

// InspectTorrent says what a torrent is before it is added: the Add
// dialog's file list, and its "Already added" notice.
func (h *Handlers) InspectTorrent(w http.ResponseWriter, r *http.Request) {
	var body gen.InspectTorrent
	if !decode(w, r, &body) {
		return
	}
	file, magnet, address := deref(body.TorrentFile), strings.TrimSpace(deref(body.Magnet)), strings.TrimSpace(deref(body.Url))
	given := 0
	for _, ok := range []bool{len(file) > 0, magnet != "", address != ""} {
		if ok {
			given++
		}
	}
	if given != 1 {
		h.writeServiceError(w, r, validation.Errors{"magnet": "Give a .torrent file, a magnet link or a web address (one of them)."})
		return
	}
	e, ok := h.engineFor(w, r)
	if !ok {
		return
	}

	var out gen.TorrentPreview
	if address != "" {
		got, err := h.Torrents.FetchTorrent(r.Context(), address)
		if errors.Is(err, torrents.ErrNotRunning) {
			h.writeEngineError(w, r, err)
			return
		}
		if err != nil {
			h.writeServiceError(w, r, validation.Errors{"url": capitalize(err.Error()) + "."})
			return
		}
		file, magnet = got.Torrent, got.Magnet
		if len(file) > 0 {
			out.TorrentFile = &file
		} else {
			out.Magnet = &magnet
		}
	}
	var err error
	if len(file) > 0 {
		err = previewFile(&out, file)
	} else {
		err = previewMagnet(&out, magnet)
	}
	if err != nil {
		h.writeServiceError(w, r, validation.Errors{fieldOf(file, address): capitalize(err.Error()) + "."})
		return
	}

	if row, ok := findRow(e, out.Hash); ok {
		have := map[string]bool{}
		trs, _ := e.Trackers(out.Hash)
		for _, tr := range trs {
			have[tr.URL] = true
		}
		ex := gen.ExistingTorrent{Hash: row.Hash, Name: row.Name, State: row.State, NewTrackers: []string{}}
		for _, u := range out.Trackers {
			if !have[u] {
				ex.NewTrackers = append(ex.NewTrackers, u)
			}
		}
		out.Existing = &ex
	} else if len(file) == 0 && deref(body.FetchDetails) {
		// Start fetching the magnet's details; it waits, unlisted, to be added.
		folder := h.Torrents.CategoryFolder("")
		_, err := e.Add(engine.AddRequest{Magnet: magnet, SavePath: folder, WaitForFiles: true})
		if err != nil && !errors.Is(err, engine.ErrAlreadyAdded) {
			h.writeEngineError(w, r, err)
			return
		}
		waiting, err := waitingPreview(e, out.Hash)
		if err != nil {
			h.writeEngineError(w, r, err)
			return
		}
		waiting.Magnet = out.Magnet
		out = waiting
	}
	writeJSON(w, http.StatusOK, out)
}

// GetWaitingTorrent is a waiting magnet's preview, with its files once its
// details arrive (the Add dialog asks until they do).
func (h *Handlers) GetWaitingTorrent(w http.ResponseWriter, r *http.Request, hash gen.Hash) {
	e, ok := h.engineFor(w, r)
	if !ok {
		return
	}
	out, err := waitingPreview(e, hash)
	if err != nil {
		h.writeWaitingError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// CancelWaitingTorrent stops waiting on a magnet: the Add dialog closed.
func (h *Handlers) CancelWaitingTorrent(w http.ResponseWriter, r *http.Request, hash gen.Hash) {
	e, ok := h.engineFor(w, r)
	if !ok {
		return
	}
	if err := e.CancelPending(hash); err != nil {
		h.writeWaitingError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// waitingPreview describes a waiting magnet as the engine has it now.
func waitingPreview(e *engine.Engine, hash string) (gen.TorrentPreview, error) {
	st, layout, err := e.Pending(hash)
	if err != nil {
		return gen.TorrentPreview{}, err
	}
	private, _ := e.Private(hash)
	trs, _ := e.Trackers(hash)
	waiting, peers := true, st.Peers
	out := gen.TorrentPreview{
		Hash: st.Hash, Name: st.Name, Private: private, Trackers: []string{},
		DetailsKnown: len(layout.Files) > 0, Waiting: &waiting, Peers: &peers,
	}
	for _, tr := range trs {
		out.Trackers = append(out.Trackers, tr.URL)
	}
	if out.DetailsKnown {
		size := st.TotalSize
		files := make([]gen.PreviewFile, 0, len(layout.Files))
		for _, f := range layout.Files {
			files = append(files, gen.PreviewFile{Path: f.Name, Size: f.Size})
		}
		out.Size, out.Files = &size, &files
	}
	return out, nil
}

func (h *Handlers) writeWaitingError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, engine.ErrNotPending) {
		writeError(w, http.StatusNotFound, "not_found", "No magnet link is waiting with that hash (added, closed or forgotten meanwhile?).", nil)
		return
	}
	h.writeEngineError(w, r, err)
}

// previewFile reads a .torrent file's name, files and trackers.
func previewFile(out *gen.TorrentPreview, file []byte) error {
	mi, err := metainfo.Load(bytes.NewReader(file))
	if err != nil {
		return errors.New("that isn't a .torrent file")
	}
	info, err := mi.UnmarshalInfo()
	if err != nil {
		return errors.New("the .torrent file is damaged")
	}
	if !info.HasV1() {
		return errors.New("umbra can't use a BitTorrent v2-only torrent")
	}
	out.Hash, out.Name, out.DetailsKnown = mi.HashInfoBytes().HexString(), info.BestName(), true
	out.Private = info.Private != nil && *info.Private
	size := info.TotalLength()
	out.Size = &size
	files := []gen.PreviewFile{}
	for _, f := range info.UpvertedFiles() {
		// The same paths as GET /torrents/{hash}/files gives.
		path := info.BestName()
		if len(info.Files) > 0 {
			path += "/" + strings.Join(f.BestPath(), "/")
		}
		files = append(files, gen.PreviewFile{Path: path, Size: f.Length})
	}
	out.Files = &files
	out.Trackers = flatTrackers(mi.UpvertedAnnounceList())
	return nil
}

// previewMagnet reads what a magnet link says: its hash, name and trackers.
func previewMagnet(out *gen.TorrentPreview, magnet string) error {
	m, err := metainfo.ParseMagnetV2Uri(magnet)
	if err != nil || !m.InfoHash.Ok {
		return errors.New("that magnet link has no BitTorrent info hash")
	}
	out.Hash, out.Name = m.InfoHash.Value.HexString(), m.DisplayName
	if out.Name == "" {
		out.Name = out.Hash
	}
	out.Trackers = flatTrackers([][]string{m.Trackers})
	return nil
}

func flatTrackers(tiers [][]string) []string {
	out := []string{}
	for _, tier := range tiers {
		for _, u := range tier {
			if u = strings.TrimSpace(u); u != "" && !slices.Contains(out, u) {
				out = append(out, u)
			}
		}
	}
	return out
}

// fieldOf names the field a preview's problem belongs to.
func fieldOf(file []byte, address string) string {
	switch {
	case address != "":
		return "url"
	case len(file) > 0:
		return "torrentFile"
	}
	return "magnet"
}

// findRow is one torrent's row, as the list shows it. It builds the whole
// list, because queue positions count the other torrents.
func findRow(e *engine.Engine, hash string) (gen.Torrent, bool) {
	for _, t := range toTorrents(e) {
		if t.Hash == normalHash(hash) {
			return t, true
		}
	}
	return gen.Torrent{}, false
}
