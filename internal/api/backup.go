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
//
// A backup holds the accounts (password hashes), the sessions, and the
// sealed passwords and VPN configs, so only two kinds of caller get one:
//
//   - someone signed in with their account (a browser session);
//   - the app that started Umbra as its helper (the launch token, which
//     only counts over a loopback connection; see auth.Identify). That app
//     runs as the same user as Umbra and started it on a data folder it
//     can already read every file of, the secret key included, so a backup
//     gives it nothing it couldn't already reach. The Mac app saves its
//     backups this way.
//
// The API key and the bypass list are refused: they are for other
// programs and other computers, and must not carry the accounts away.
func (h *Handlers) DownloadBackup(w http.ResponseWriter, r *http.Request) {
	id := auth.Info(r.Context()).Identity
	if id == nil || (id.Via != auth.ViaSession && id.Via != auth.ViaLaunch) {
		writeError(w, http.StatusForbidden, "account_needed",
			"A backup holds the accounts and settings: sign in with your account to download one (the API key or the bypass list isn't enough).", nil)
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
	if id.User != nil {
		h.Logger.Info("backup downloaded", "user", id.User.Username)
	} else {
		h.Logger.Info("backup downloaded by the app that started Umbra")
	}
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+backup.FileName(now)+`"`)
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, "", now, f)
}
