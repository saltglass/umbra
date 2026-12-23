package api

import (
	"errors"
	"mime"
	"net/http"
	"os"
	"path"
	"strconv"

	"github.com/saltglass/umbra/internal/api/gen"
	"github.com/saltglass/umbra/internal/auth"
	"github.com/saltglass/umbra/internal/engine"
	"github.com/saltglass/umbra/internal/torrents"
	"github.com/saltglass/umbra/internal/zipstream"
)

// Downloading torrents' files to the person's computer (M10,
// docs/m10-plan.md): one complete file, with ranges so it can resume, or a
// whole finished torrent (its one file, or a zip made while it's sent). The
// engine decides which file on disk, and whether it may go; this sends it.

// DownloadTorrentFile sends one complete file of a torrent.
func (h *Handlers) DownloadTorrentFile(w http.ResponseWriter, r *http.Request, hash gen.Hash, index int, params gen.DownloadTorrentFileParams) {
	if !h.downloadsOn(w) {
		return
	}
	e, ok := h.engineFor(w, r)
	if !ok {
		return
	}
	f, err := e.FileForDownload(hash, index)
	if err != nil {
		h.writeDownloadError(w, err)
		return
	}
	if params.Check != nil && *params.Check {
		writeJSON(w, http.StatusOK, gen.DownloadCheck{Name: path.Base(f.Name), Size: f.Size})
		return
	}
	h.logDownload(r, f.Torrent, f.Name)
	h.sendFile(w, r, f)
}

// DownloadTorrentData sends a whole finished torrent: its one file, or a
// zip of its files.
func (h *Handlers) DownloadTorrentData(w http.ResponseWriter, r *http.Request, hash gen.Hash, params gen.DownloadTorrentDataParams) {
	if !h.downloadsOn(w) {
		return
	}
	e, ok := h.engineFor(w, r)
	if !ok {
		return
	}
	d, err := e.TorrentForDownload(hash)
	if err != nil {
		h.writeDownloadError(w, err)
		return
	}
	check := params.Check != nil && *params.Check
	if d.Single {
		if check {
			writeJSON(w, http.StatusOK, gen.DownloadCheck{Name: path.Base(d.Files[0].Name), Size: d.Files[0].Size})
			return
		}
		h.logDownload(r, d.Files[0].Torrent, d.Files[0].Name)
		h.sendFile(w, r, d.Files[0])
		return
	}
	entries := make([]zipstream.Entry, len(d.Files))
	for i, f := range d.Files {
		entries[i] = zipstream.Entry{Name: f.Name, Path: f.Path, Size: f.Size, Modified: f.ModTime}
	}
	size := zipstream.Size(entries)
	if check {
		writeJSON(w, http.StatusOK, gen.DownloadCheck{Name: d.Name + ".zip", Size: size, Zip: true})
		return
	}
	h.logDownload(r, d.Files[0].Torrent, d.Name+".zip")
	attachment(w, d.Name+".zip")
	// Made while it's sent, so no ranges: a dropped zip starts again.
	w.Header().Set("Accept-Ranges", "none")
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	if r.Method == http.MethodHead {
		return
	}
	if err := zipstream.Write(w, entries); err != nil {
		// Too late for an error page: the zip ends short of its stated
		// length, so the browser calls the download failed.
		h.Logger.Warn("a zip download stopped", "torrent", d.Name, "error", err)
	}
}

// GetTorrentLocation says where a torrent, or one file of it, is on disk.
// Nothing is sent, so Settings → Security's switch for downloads doesn't
// matter here: the list already shows each torrent's folder.
func (h *Handlers) GetTorrentLocation(w http.ResponseWriter, r *http.Request, hash gen.Hash, params gen.GetTorrentLocationParams) {
	e, ok := h.engineFor(w, r)
	if !ok {
		return
	}
	p, err := e.Location(hash, params.File)
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, gen.TorrentLocation{Path: p})
	case errors.Is(err, engine.ErrNotFound):
		writeTorrentNotFound(w)
	case errors.Is(err, engine.ErrNoSuchFile):
		writeError(w, http.StatusNotFound, "not_found", "The torrent has no file with that number.", nil)
	default:
		writeError(w, http.StatusConflict, "not_there", "Can't show it: "+err.Error()+".", nil)
	}
}

// sendFile sends one file from disk, with ranges.
func (h *Handlers) sendFile(w http.ResponseWriter, r *http.Request, f engine.DownloadFile) {
	file, err := os.Open(f.Path)
	if err != nil {
		h.writeDownloadError(w, err)
		return
	}
	defer file.Close()
	attachment(w, path.Base(f.Name))
	http.ServeContent(w, r, "", f.ModTime, file)
}

// attachment marks an answer as a file to save, never a page to show: a
// torrent's .html or .svg file must not run on Umbra's own address, where
// it could act as the signed-in person.
func attachment(w http.ResponseWriter, name string) {
	disposition := mime.FormatMediaType("attachment", map[string]string{"filename": name})
	if disposition == "" { // a name it can't encode
		disposition = "attachment"
	}
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Disposition", disposition)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "sandbox")
	h.Set("Cache-Control", "private")
}

// downloadsOn refuses when Settings → Security has file downloads off.
func (h *Handlers) downloadsOn(w http.ResponseWriter) bool {
	if h.Settings.Security().FileDownloadsOff {
		writeError(w, http.StatusForbidden, "downloads_off", "Downloading files is turned off in Settings → Security.", nil)
		return false
	}
	return true
}

// logDownload notes who took what: on a public server, the log says.
func (h *Handlers) logDownload(r *http.Request, torrent, what string) {
	if r.Method == http.MethodHead {
		return
	}
	// A browser resuming asks for the rest: logged once, at the start.
	if rg := r.Header.Get("Range"); rg != "" && rg != "bytes=0-" {
		return
	}
	h.Logger.Info("files downloaded through the web page", "torrent", torrent, "file", what,
		"client", auth.Info(r.Context()).ClientIP.String())
}

// writeDownloadError answers why a file can't be downloaded, in words.
func (h *Handlers) writeDownloadError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, torrents.ErrNotRunning):
		writeError(w, http.StatusServiceUnavailable, "engine_down", capitalize(err.Error())+".", nil)
	case errors.Is(err, engine.ErrNotFound):
		writeTorrentNotFound(w)
	case errors.Is(err, engine.ErrNoSuchFile):
		writeError(w, http.StatusNotFound, "not_found", "The torrent has no file with that number.", nil)
	case errors.Is(err, os.ErrNotExist):
		writeError(w, http.StatusConflict, "not_downloadable", "The file is missing from the disk.", nil)
	default:
		writeError(w, http.StatusConflict, "not_downloadable", "Can't download it: "+err.Error()+".", nil)
	}
}
