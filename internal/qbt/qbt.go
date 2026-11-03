// Package qbt answers qBittorrent's Web API v2 (/api/v2) the way
// qBittorrent 5.3 does, so apps that drive qBittorrent (Radarr, Sonarr,
// Prowlarr, autobrr, cross-seed, dashboards) drive Umbra unchanged.
//
// It only translates: the rules live in internal/torrents, shared with the
// native API. The contract is the traffic recorded from a real
// qBittorrent in testdata/qbt/ (see its README); the tests replay it.
//
// qBittorrent's ways, kept here because callers depend on them:
//   - parameters come in the query or a form body, for GET and POST alike;
//   - lists of hashes are "|"-separated, and "all" means every torrent;
//   - answers that aren't JSON are plain text ("Not Found", "Forbidden");
//   - anything that changes something is POST only (405 otherwise), which
//     is also what keeps another website from changing anything with a
//     link or an image.
package qbt

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"sync"

	"github.com/go-chi/chi/v5"

	"github.com/saltglass/umbra/internal/auth"
	"github.com/saltglass/umbra/internal/engine"
	"github.com/saltglass/umbra/internal/settings"
	"github.com/saltglass/umbra/internal/torrents"
)

// The qBittorrent and Web API versions Umbra answers as: the ones the
// recordings come from. Callers choose what to call by them (cross-seed
// uses torrents/stop and start from v5 on, pause and resume before).
const (
	appVersion    = "v5.3.0"
	webAPIVersion = "2.16.2"
)

// maxBodyBytes caps request bodies: .torrent files, several at once.
const maxBodyBytes = 64 << 20

// Deps are the services the handlers use.
type Deps struct {
	Auth     *auth.Service
	Settings *settings.Service
	Torrents *torrents.Service
	Logger   *slog.Logger
	// URLBase is the normalized path prefix ("" or "/something"), for the
	// session cookie's path.
	URLBase string
}

type handlers struct {
	Deps
	sessions *sessions
	facts    *factCache
	sync     *syncState
	madeTags tagSet
	// noted is what's been noted once in the log (notOffered).
	noted sync.Map
}

// Router returns the API handler. Mount it at URLBase + "/api/v2". It
// expects auth.Identify to have run already (for the client's address).
func Router(d Deps) http.Handler {
	_, r := newRouter(d)
	return r
}

// newRouter is Router, also returning its handlers (for tests).
func newRouter(d Deps) (*handlers, http.Handler) {
	h := &handlers{Deps: d, sessions: newSessions(), facts: newFactCache(), sync: newSyncState()}
	r := chi.NewRouter()
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			req.Body = http.MaxBytesReader(w, req.Body, maxBodyBytes)
			next.ServeHTTP(w, req)
		})
	})
	r.Use(crossSiteRefused)
	r.NotFound(func(w http.ResponseWriter, _ *http.Request) { text(w, http.StatusNotFound, "Not Found") })
	r.MethodNotAllowed(func(w http.ResponseWriter, _ *http.Request) {
		text(w, http.StatusMethodNotAllowed, "Method Not Allowed")
	})

	r.Post("/auth/login", h.login)
	r.Group(func(r chi.Router) {
		r.Use(h.requireAuth)
		r.Post("/auth/logout", h.logout)

		r.Get("/app/version", h.version)
		r.Post("/app/version", h.version)
		r.Get("/app/webapiVersion", h.webapiVersion)
		r.Post("/app/webapiVersion", h.webapiVersion)
		r.Get("/app/buildInfo", h.buildInfo)
		r.Post("/app/buildInfo", h.buildInfo)
		r.Get("/app/defaultSavePath", h.defaultSavePath)
		r.Post("/app/defaultSavePath", h.defaultSavePath)
		r.Get("/app/preferences", h.preferences)
		r.Post("/app/preferences", h.preferences)

		for path, fn := range map[string]http.HandlerFunc{
			"/torrents/info":            h.info,
			"/torrents/properties":      h.properties,
			"/torrents/trackers":        h.trackers,
			"/torrents/files":           h.files,
			"/torrents/categories":      h.categories,
			"/torrents/tags":            h.tags,
			"/transfer/info":            h.transferInfo,
			"/transfer/speedLimitsMode": h.speedLimitsMode,
			"/sync/maindata":            h.maindata,
		} {
			r.Get(path, fn)
			r.Post(path, fn)
		}

		// What changes something: POST only, as in qBittorrent.
		for path, fn := range map[string]http.HandlerFunc{
			"/torrents/add":                      h.add,
			"/torrents/delete":                   h.del,
			"/torrents/stop":                     h.stop(),
			"/torrents/start":                    h.start(),
			"/torrents/pause":                    h.stop(), // qBittorrent 4's names, still sent by older callers
			"/torrents/resume":                   h.start(),
			"/torrents/recheck":                  h.recheck(),
			"/torrents/reannounce":               h.reannounce(),
			"/torrents/setForceStart":            h.forceStart(),
			"/torrents/topPrio":                  h.queue((*engine.Engine).Top),
			"/torrents/bottomPrio":               h.queue((*engine.Engine).Bottom),
			"/torrents/increasePrio":             h.queue((*engine.Engine).Up),
			"/torrents/decreasePrio":             h.queue((*engine.Engine).Down),
			"/torrents/setCategory":              h.setCategory,
			"/torrents/createCategory":           h.createCategory,
			"/torrents/editCategory":             h.editCategory,
			"/torrents/removeCategories":         h.removeCategories,
			"/torrents/addTags":                  h.addTags,
			"/torrents/removeTags":               h.removeTags,
			"/torrents/createTags":               h.createTags,
			"/torrents/deleteTags":               h.deleteTags,
			"/torrents/setLocation":              h.setLocation,
			"/torrents/addTrackers":              h.addTrackers,
			"/torrents/editTracker":              h.editTracker,
			"/torrents/removeTrackers":           h.removeTrackers,
			"/torrents/filePrio":                 h.filePrio,
			"/torrents/setShareLimits":           h.setShareLimits,
			"/torrents/setDownloadLimit":         h.setSpeedLimit(false),
			"/torrents/setUploadLimit":           h.setSpeedLimit(true),
			"/torrents/downloadLimit":            h.speedLimits(false),
			"/torrents/uploadLimit":              h.speedLimits(true),
			"/torrents/toggleSequentialDownload": h.notOffered("sequential download"),
			"/torrents/toggleFirstLastPiecePrio": h.notOffered("first and last pieces first"),
			"/torrents/setSuperSeeding":          h.notOffered("super seeding"),
			"/torrents/setAutoManagement":        h.notOffered("automatic torrent management"),
			"/torrents/rename":                   h.notOffered("renaming a torrent"),
			"/torrents/renameFile":               h.notOffered("renaming a file"),
			"/torrents/renameFolder":             h.notOffered("renaming a folder"),
			"/transfer/toggleSpeedLimitsMode":    h.toggleSlowMode,
			"/transfer/setSpeedLimitsMode":       h.setSlowMode,
			"/transfer/setDownloadLimit":         h.setGlobalLimit(false),
			"/transfer/setUploadLimit":           h.setGlobalLimit(true),
			"/app/setPreferences":                h.setPreferences,
		} {
			r.Post(path, fn)
		}
		for path, fn := range map[string]http.HandlerFunc{
			"/torrents/export":        h.export,
			"/torrents/webseeds":      h.webseeds,
			"/torrents/count":         h.count,
			"/transfer/downloadLimit": h.globalLimit(false),
			"/transfer/uploadLimit":   h.globalLimit(true),
			// RSS and search aren't offered: these answer as a qBittorrent
			// with none set up, and their other calls are 404s.
			"/rss/items":      func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, map[string]any{}) },
			"/rss/rules":      func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, map[string]any{}) },
			"/search/plugins": func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, []any{}) },
		} {
			r.Get(path, fn)
			r.Post(path, fn)
		}
	})
	return h, r
}

// param is a parameter from the query or the form body (url-encoded or
// multipart), as qBittorrent reads them.
func param(r *http.Request, name string) string {
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		_ = r.ParseMultipartForm(maxBodyBytes) //nolint:gosec // the body is capped at maxBodyBytes by the router
	}
	return r.FormValue(name)
}

// hashesParam reads a "|"-separated list of hashes. all is true for
// "all", which means every torrent.
func hashesParam(r *http.Request, name string) (hashes []string, all bool) {
	v := strings.TrimSpace(param(r, name))
	if strings.EqualFold(v, "all") {
		return nil, true
	}
	for _, h := range strings.Split(v, "|") {
		if h = strings.ToLower(strings.TrimSpace(h)); h != "" {
			hashes = append(hashes, h)
		}
	}
	return hashes, false
}

// text answers in plain text, as qBittorrent does for anything not JSON.
func text(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "text/plain; charset=UTF-8")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(body))
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// missing answers qBittorrent's 400 for a required parameter left out.
func missing(w http.ResponseWriter, name string) {
	text(w, http.StatusBadRequest, "Missing required parameters: "+name)
}

// crossSiteRefused refuses requests another website's page makes in a
// browser and that change something (or sign in), as qBittorrent's
// cross-site protection does, with its 401. Apps send no browser headers
// and pass. Without it, a page open in a browser on an address in the
// bypass list could control Umbra.
func crossSiteRefused(next http.Handler) http.Handler {
	p := http.NewCrossOriginProtection()
	p.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		text(w, http.StatusUnauthorized, "Unauthorized")
	}))
	return p.Handler(next)
}
