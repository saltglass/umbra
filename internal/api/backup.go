package api

import (
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/saltglass/umbra/internal/auth"
	"github.com/saltglass/umbra/internal/backup"
)

// DownloadBackup sends a backup of this Umbra as a file to save. It's made
// in the data folder first, so a problem is answered as an error rather
// than as a broken download.
func (h *Handlers) DownloadBackup(w http.ResponseWriter, r *http.Request) {
	if id := auth.Info(r.Context()).Identity; id == nil || id.Via != auth.ViaSession {
		writeError(w, http.StatusForbidden, "account_needed",
			"A backup holds the accounts and settings: sign in with your account to download one (the API key, the bypass list or the app that started Umbra isn't enough).", nil)
		return
	}
	e, ok := h.engineFor(w, r)
	if !ok {
		return
	}
	dir := filepath.Join(h.DataDir, "backups")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	f, err := os.CreateTemp(dir, "download-*.tar.gz")
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	defer func() {
		_ = f.Close()
		_ = os.Remove(f.Name())
	}()
	now := time.Now()
	if err := backup.Write(r.Context(), f, h.Store, e, dir, h.Version, now); err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	h.Logger.Info("backup downloaded", "user", auth.Info(r.Context()).Identity.User.Username)
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+backup.FileName(now)+`"`)
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, "", now, f)
}
