package api

import (
	"errors"
	"mime"
	"net/http"

	"github.com/saltglass/umbra/internal/api/gen"
	"github.com/saltglass/umbra/internal/auth"
	"github.com/saltglass/umbra/internal/torrents"
)

// Create torrent (M8): the folder browser, making torrents, and uploads.
// The rules are in internal/torrents (create.go, upload.go, folders.go);
// these handlers only translate.

// ListFolder lists a folder that can be shared from.
func (h *Handlers) ListFolder(w http.ResponseWriter, r *http.Request, params gen.ListFolderParams) {
	l, err := h.Torrents.ListFolder(deref(params.Path))
	if err != nil {
		h.writeCreateError(w, r, err)
		return
	}
	out := gen.FolderListing{Entries: make([]gen.FolderEntry, 0, len(l.Entries))}
	if l.Path != "" {
		out.Path = &l.Path
	}
	if l.Parent != "" {
		out.Parent = &l.Parent
	}
	for _, e := range l.Entries {
		fe := gen.FolderEntry{Name: e.Name, Path: e.Path, Folder: e.Folder}
		if !e.Folder {
			size := e.Size
			fe.Size = &size
		}
		out.Entries = append(out.Entries, fe)
	}
	writeJSON(w, http.StatusOK, out)
}

// PreviewCreation says what a torrent would hold.
func (h *Handlers) PreviewCreation(w http.ResponseWriter, r *http.Request) {
	var body gen.PreviewCreationJSONBody
	if !decode(w, r, &body) {
		return
	}
	var p torrents.CreationPreview
	var err error
	if body.Path != nil && *body.Path != "" {
		p, err = h.Torrents.PreviewFrom(*body.Path, deref(body.PieceLength), fromLaunchApp(r))
	} else {
		p, err = h.Torrents.PreviewSize(deref(body.Size), deref(body.PieceLength))
	}
	if err != nil {
		h.writeCreateError(w, r, err)
		return
	}
	out := gen.CreationPreview{Files: p.Files, Size: p.Size, PieceLength: p.PieceLength, Pieces: p.Pieces}
	if p.Name != "" {
		out.Name = &p.Name
	}
	writeJSON(w, http.StatusOK, out)
}

// ListCreations lists the torrents being made and made.
func (h *Handlers) ListCreations(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, toCreations(h.Torrents.Creations()))
}

// CreateTorrent queues a torrent to make.
func (h *Handlers) CreateTorrent(w http.ResponseWriter, r *http.Request) {
	var body gen.CreateTorrent
	if !decode(w, r, &body) {
		return
	}
	c, err := h.Torrents.Create(torrents.CreateRequest{
		Path: deref(body.Path), Anywhere: fromLaunchApp(r), Upload: deref(body.Upload), Trackers: deref(body.Trackers),
		Private: deref(body.Private), Comment: deref(body.Comment), Source: deref(body.Source),
		PieceLength: deref(body.PieceLength), Seed: deref(body.Seed),
		Category: deref(body.Category), Tags: deref(body.Tags),
	})
	if err != nil {
		h.writeCreateError(w, r, err)
		return
	}
	h.Feed.PokeCreations()
	writeJSON(w, http.StatusCreated, toCreation(c))
}

// RemoveCreation cancels or dismisses one.
func (h *Handlers) RemoveCreation(w http.ResponseWriter, r *http.Request, id gen.CreationId) {
	if err := h.Torrents.RemoveCreation(id); err != nil {
		h.writeCreateError(w, r, err)
		return
	}
	h.Feed.PokeCreations()
	w.WriteHeader(http.StatusNoContent)
}

// DownloadCreation sends a made torrent's .torrent file.
func (h *Handlers) DownloadCreation(w http.ResponseWriter, r *http.Request, id gen.CreationId) {
	data, name, err := h.Torrents.CreationTorrent(id)
	if err != nil {
		h.writeCreateError(w, r, err)
		return
	}
	disposition := mime.FormatMediaType("attachment", map[string]string{"filename": name + ".torrent"})
	if disposition == "" { // a name it can't encode
		disposition = mime.FormatMediaType("attachment", map[string]string{"filename": "made.torrent"})
	}
	w.Header().Set("Content-Type", "application/x-bittorrent")
	w.Header().Set("Content-Disposition", disposition)
	_, _ = w.Write(data)
}

// ListUploads lists the uploads under way.
func (h *Handlers) ListUploads(w http.ResponseWriter, _ *http.Request) {
	list := h.Torrents.Uploads()
	out := make([]gen.Upload, 0, len(list))
	for _, u := range list {
		out = append(out, toUpload(u))
	}
	writeJSON(w, http.StatusOK, out)
}

// StartUpload starts an upload.
func (h *Handlers) StartUpload(w http.ResponseWriter, r *http.Request) {
	var body gen.StartUpload
	if !decode(w, r, &body) {
		return
	}
	files := make([]torrents.UploadFile, 0, len(body.Files))
	for _, f := range body.Files {
		files = append(files, torrents.UploadFile{Path: f.Path, Size: f.Size})
	}
	u, err := h.Torrents.StartUpload(torrents.UploadRequest{Category: deref(body.Category), Files: files})
	if err != nil {
		h.writeCreateError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, toUpload(u))
}

// CancelUpload cancels an upload.
func (h *Handlers) CancelUpload(w http.ResponseWriter, r *http.Request, id gen.UploadId) {
	if err := h.Torrents.CancelUpload(id); err != nil {
		h.writeCreateError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// UploadChunk takes one chunk of one file.
func (h *Handlers) UploadChunk(w http.ResponseWriter, r *http.Request, id gen.UploadId, index int, params gen.UploadChunkParams) {
	if r.ContentLength < 0 {
		writeError(w, http.StatusUnprocessableEntity, "invalid", "Send the chunk with its length (Content-Length).", nil)
		return
	}
	if r.ContentLength > torrents.ChunkSize {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", "A chunk is at most 8 MB.", nil)
		return
	}
	got, err := h.Torrents.UploadChunk(id, index, params.Offset, r.ContentLength, r.Body)
	var wrong *torrents.WrongOffsetError
	switch {
	case errors.As(err, &wrong):
		writeJSON(w, http.StatusConflict, gen.ChunkReceived{Received: wrong.Want})
	case err != nil:
		h.writeCreateError(w, r, err)
	default:
		writeJSON(w, http.StatusOK, gen.ChunkReceived{Received: got})
	}
}

// fromLaunchApp says the request comes from the app that started Umbra,
// by its launch token. Only that caller may share from anywhere on the
// computer (UMBRA_SHARE_ANYWHERE); a signed-in account, the API key and
// the bypass list are still held to the download folders.
func fromLaunchApp(r *http.Request) bool {
	id := auth.Info(r.Context()).Identity
	return id != nil && id.Via == auth.ViaLaunch
}

// writeCreateError maps the errors of making torrents and uploads to
// answers.
func (h *Handlers) writeCreateError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, torrents.ErrNoSuchCreation):
		writeError(w, http.StatusNotFound, "not_found", "That torrent isn't being made any more (dismissed, or Umbra restarted).", nil)
	case errors.Is(err, torrents.ErrCreationNotDone):
		writeError(w, http.StatusConflict, "not_made", "The torrent isn't made yet.", nil)
	case errors.Is(err, torrents.ErrNoSuchUpload):
		writeError(w, http.StatusNotFound, "not_found", "That upload is gone (cancelled, finished, or deleted after a day with nothing new). Start it again.", nil)
	case errors.Is(err, torrents.ErrUploadIncomplete):
		writeError(w, http.StatusConflict, "upload_incomplete", "Not every file has arrived yet.", nil)
	case errors.Is(err, torrents.ErrNoSuchUploadFile):
		writeError(w, http.StatusUnprocessableEntity, "invalid", "The upload has no file with that number.", map[string]string{"index": "No such file."})
	case errors.Is(err, torrents.ErrChunkTooBig):
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", "A chunk is at most 8 MB.", nil)
	case errors.Is(err, torrents.ErrChunkPastEnd):
		writeError(w, http.StatusUnprocessableEntity, "invalid", "The chunk goes past the end of the file.", map[string]string{"offset": "Past the end of the file."})
	case errors.Is(err, torrents.ErrBadChunk):
		writeError(w, http.StatusBadRequest, "bad_chunk", capitalize(err.Error())+". Send it again.", nil)
	default:
		h.writeServiceError(w, r, err)
	}
}

func toCreations(list []torrents.Creation) []gen.Creation {
	out := make([]gen.Creation, 0, len(list))
	for _, c := range list {
		out = append(out, toCreation(c))
	}
	return out
}

func toCreation(c torrents.Creation) gen.Creation {
	out := gen.Creation{
		Id: c.ID, Name: c.Name, Path: c.Path, State: gen.CreationState(c.State), Files: c.Files, Size: c.Size,
		Read: c.Read, PieceLength: c.PieceLength, Pieces: c.Pieces, Private: c.Private, Seeding: c.Seeding, Started: c.Started,
	}
	if c.Error != "" {
		out.Error = &c.Error
	}
	if c.Hash != "" {
		out.Hash = &c.Hash
	}
	return out
}

func toUpload(u torrents.Upload) gen.Upload {
	out := gen.Upload{
		Id: u.ID, Name: u.Name, Folder: u.Folder, Path: u.Path, Size: u.Size, Received: u.Received,
		Complete: u.Complete, Started: u.Started, Updated: u.Updated, Files: make([]gen.UploadFileStatus, 0, len(u.Files)),
	}
	if u.Category != "" {
		out.Category = &u.Category
	}
	for _, f := range u.Files {
		out.Files = append(out.Files, gen.UploadFileStatus{Path: f.Path, Size: f.Size, Received: f.Received})
	}
	return out
}
