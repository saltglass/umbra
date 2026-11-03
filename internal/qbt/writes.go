package qbt

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/anacrolix/torrent/metainfo"

	"github.com/saltglass/umbra/internal/engine"
	"github.com/saltglass/umbra/internal/torrents"
	"github.com/saltglass/umbra/internal/validation"
)

// The calls that change something. As in qBittorrent: an unknown hash
// among the ones given is skipped, not an error; a parameter left out is
// a 400 naming it; something that can't be done is a 409 with
// qBittorrent's words.

func ok(w http.ResponseWriter) { text(w, http.StatusOK, "") }

// truthy reads qBittorrent's booleans: "true", "True" (Radarr sends
// "False").
func truthy(r *http.Request, name string) bool {
	return strings.EqualFold(strings.TrimSpace(param(r, name)), "true")
}

// required answers 400 naming the parameters left out, and says whether
// all were given.
func required(w http.ResponseWriter, r *http.Request, names ...string) bool {
	_ = param(r, "")
	var gone []string
	for _, n := range names {
		if _, sent := r.Form[n]; !sent {
			gone = append(gone, n)
		}
	}
	if len(gone) > 0 {
		missing(w, strings.Join(gone, ", "))
		return false
	}
	return true
}

// known is the torrents the hashes parameter names that Umbra has
// ("all" for every one).
func (h *handlers) known(e *engine.Engine, r *http.Request) []string {
	hashes, all := hashesParam(r, "hashes")
	var out []string
	for _, s := range e.List() {
		if all || slices.Contains(hashes, s.Hash) {
			out = append(out, s.Hash)
		}
	}
	return out
}

// onTorrents is the shape of most calls: hashes required, then act on the
// known ones (none known: nothing to do).
func (h *handlers) onTorrents(act func(e *engine.Engine, r *http.Request, hashes []string) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !required(w, r, "hashes") {
			return
		}
		e, ok2 := h.engineOr503(w)
		if !ok2 {
			return
		}
		hashes := h.known(e, r)
		if len(hashes) == 0 {
			ok(w)
			return
		}
		if err := act(e, r, hashes); err != nil {
			h.conflict(w, r, err)
			return
		}
		ok(w)
	}
}

// conflict answers a failure as qBittorrent's 409, with Umbra's words for
// it (and logs anything unexpected).
func (h *handlers) conflict(w http.ResponseWriter, r *http.Request, err error) {
	if errs, isInput := validation.As(err); isInput {
		var words []string
		for _, m := range errs {
			words = append(words, m)
		}
		slices.Sort(words)
		text(w, http.StatusConflict, strings.Join(words, " "))
		return
	}
	h.Logger.Warn("a qBittorrent API call failed", "path", r.URL.Path, "error", err)
	text(w, http.StatusConflict, capitalize(err.Error()))
}

func capitalize(s string) string {
	if s == "" || s[0] < 'a' || s[0] > 'z' {
		return s
	}
	return string(s[0]-32) + s[1:]
}

// ---- adding

// addResult is torrents/add's answer in qBittorrent 5.
type addResult struct {
	AddedTorrentIDs []string `json:"added_torrent_ids"`
	FailureCount    int      `json:"failure_count"`
	PendingCount    int      `json:"pending_count"`
	SuccessCount    int      `json:"success_count"`
}

// add answers torrents/add: .torrent files (torrents, one or more) and
// links (urls, one per line: magnets or web addresses, which are fetched
// as the Add dialog fetches them). Options the recordings show callers
// send are honoured (category, tags, savepath, stopped or paused,
// ratioLimit and the other limits); "skip_checking" is ignored, as Umbra
// always checks (Dan, 2026-10-29); the rest is accepted and ignored.
//
// qBittorrent 5.3's answers: a file that isn't a torrent fails the whole
// call (415, nothing added); nothing added at all (a duplicate, a dead
// link) is 409; otherwise 200 with the counts.
func (h *handlers) add(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(32 << 20); err != nil && !errors.Is(err, http.ErrNotMultipart) { //nolint:gosec // the body is capped at maxBodyBytes by the router
		text(w, http.StatusBadRequest, "Bad Request")
		return
	}
	var files [][]byte
	if r.MultipartForm != nil {
		for _, fh := range r.MultipartForm.File["torrents"] {
			b, err := readFile(fh)
			if err != nil || !isTorrent(b) {
				text(w, http.StatusUnsupportedMediaType, fmt.Sprintf("Error: '%s' is not a valid torrent file.", fh.Filename))
				return
			}
			files = append(files, b)
		}
	}
	var links []string
	for _, l := range strings.Split(param(r, "urls"), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			links = append(links, l)
		}
	}
	e, ok2 := h.engineOr503(w)
	if !ok2 {
		return
	}

	req := torrents.AddRequest{
		Category: strings.TrimSpace(param(r, "category")),
		Tags:     strings.Split(param(r, "tags"), ","),
		Stopped:  truthy(r, "stopped") || truthy(r, "paused"),
		SavePath: strings.TrimSpace(param(r, "savepath")),
		Limits:   addLimits(r),
	}
	if req.Category != "" && !h.Torrents.HasCategory(req.Category) {
		// As qBittorrent: adding into a category that doesn't exist makes it.
		if err := h.Torrents.CreateCategory(r.Context(), req.Category, ""); err != nil && !errors.Is(err, torrents.ErrCategoryExists) {
			text(w, http.StatusConflict, "Incorrect category name")
			return
		}
	}
	h.ignored(r, "contentLayout", "Original", "a content layout (Umbra keeps the torrent's own)")
	h.ignored(r, "sequentialDownload", "false", "sequential download")
	h.ignored(r, "firstLastPiecePrio", "false", "first and last pieces first")
	h.ignored(r, "rename", "", "renaming on add")

	res := addResult{AddedTorrentIDs: []string{}}
	tryAdd := func(file []byte, magnet string) {
		one := req
		one.Torrent, one.Magnet = file, magnet
		hash, already, err := h.Torrents.Add(one)
		if err != nil || already {
			if err != nil {
				h.Logger.Info("an app's torrent wasn't added", "error", err)
			}
			res.FailureCount++
			return
		}
		res.SuccessCount++
		res.AddedTorrentIDs = append(res.AddedTorrentIDs, hash)
		if truthy(r, "addToTopOfQueue") {
			_ = e.Top([]string{hash})
		}
	}
	for _, f := range files {
		tryAdd(f, "")
	}
	for _, l := range links {
		if strings.HasPrefix(strings.ToLower(l), "magnet:") {
			tryAdd(nil, l)
			continue
		}
		got, err := h.Torrents.FetchTorrent(r.Context(), l)
		if err != nil {
			h.Logger.Info("an app's torrent link couldn't be fetched", "error", err)
			res.FailureCount++
			continue
		}
		tryAdd(got.Torrent, got.Magnet)
	}
	if res.SuccessCount == 0 {
		text(w, http.StatusConflict, "Conflict")
		return
	}
	writeJSON(w, res)
}

func readFile(fh *multipart.FileHeader) ([]byte, error) {
	f, err := fh.Open()
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

func isTorrent(b []byte) bool {
	mi, err := metainfo.Load(bytes.NewReader(b))
	if err != nil {
		return false
	}
	_, err = mi.UnmarshalInfo()
	return err == nil
}

// addLimits reads the limits torrents/add may carry: ratioLimit,
// seedingTimeLimit and inactiveSeedingTimeLimit (minutes), upLimit and
// dlLimit (bytes per second). nil when none is given.
func addLimits(r *http.Request) *engine.Limits {
	l := engine.GlobalLimits()
	given := false
	if v, err := strconv.ParseFloat(param(r, "ratioLimit"), 64); err == nil {
		l.Ratio, given = shareLimit(v), true
	}
	for name, to := range map[string]*int64{"seedingTimeLimit": &l.SeedingMinutes, "inactiveSeedingTimeLimit": &l.InactiveMinutes} {
		if v, err := strconv.ParseInt(param(r, name), 10, 64); err == nil {
			*to, given = int64(shareLimit(float64(v))), true
		}
	}
	for name, to := range map[string]*int64{"dlLimit": &l.Down, "upLimit": &l.Up} {
		if v, err := strconv.ParseInt(param(r, name), 10, 64); err == nil {
			*to, given = max(v, 0), true
		}
	}
	if !given {
		return nil
	}
	return &l
}

// shareLimit keeps a share limit to its meaningful values: the limit, or
// "global" (-2) or "none" (-1); anything below -2 is global.
func shareLimit(v float64) float64 {
	if v < engine.LimitNone {
		return engine.LimitGlobal
	}
	if v < 0 {
		return engine.LimitNone
	}
	return v
}

// ---- simple actions

func (h *handlers) del(w http.ResponseWriter, r *http.Request) {
	if !required(w, r, "hashes", "deleteFiles") {
		return
	}
	e, ok2 := h.engineOr503(w)
	if !ok2 {
		return
	}
	hashes, files := h.known(e, r), truthy(r, "deleteFiles")
	if len(hashes) > 0 {
		if err := e.Remove(hashes, files); err != nil {
			h.conflict(w, r, err)
			return
		}
		h.Logger.Info("torrents removed by an app", "count", len(hashes), "deleteFiles", files, "client", client(r).IP)
	}
	ok(w)
}

func (h *handlers) stop() http.HandlerFunc {
	return h.onTorrents(func(e *engine.Engine, _ *http.Request, hs []string) error { return e.Stop(hs) })
}

func (h *handlers) start() http.HandlerFunc {
	return h.onTorrents(func(e *engine.Engine, _ *http.Request, hs []string) error { return e.Start(hs) })
}

func (h *handlers) recheck() http.HandlerFunc {
	return h.onTorrents(func(e *engine.Engine, _ *http.Request, hs []string) error {
		for _, hash := range hs {
			if err := e.Recheck(hash); err != nil && !errors.Is(err, engine.ErrNoDetails) {
				return err
			}
		}
		return nil
	})
}

func (h *handlers) reannounce() http.HandlerFunc {
	return h.onTorrents(func(e *engine.Engine, _ *http.Request, hs []string) error { return e.Reannounce(hs) })
}

func (h *handlers) forceStart() http.HandlerFunc {
	return h.onTorrents(func(e *engine.Engine, r *http.Request, hs []string) error {
		return e.ForceStart(hs, truthy(r, "value"))
	})
}

// queue moves torrents in the queue: topPrio, bottomPrio, increasePrio,
// decreasePrio. Umbra always queues, so never qBittorrent's "queueing is
// off" 409.
func (h *handlers) queue(move func(*engine.Engine, []string) error) http.HandlerFunc {
	return h.onTorrents(func(e *engine.Engine, _ *http.Request, hs []string) error { return move(e, hs) })
}

// ---- categories

func (h *handlers) setCategory(w http.ResponseWriter, r *http.Request) {
	if !required(w, r, "hashes", "category") {
		return
	}
	category := strings.TrimSpace(param(r, "category"))
	if category != "" && !h.Torrents.HasCategory(category) {
		text(w, http.StatusConflict, "Incorrect category name")
		return
	}
	e, ok2 := h.engineOr503(w)
	if !ok2 {
		return
	}
	if hashes := h.known(e, r); len(hashes) > 0 {
		if err := h.Torrents.SetCategory(hashes, category); err != nil {
			h.conflict(w, r, err)
			return
		}
	}
	ok(w)
}

// categoryFolder is a category's folder as qBittorrent takes it: a full
// path, or one relative to the default folder; "" for the default one.
func (h *handlers) categoryFolder(r *http.Request) string {
	p := strings.TrimSpace(param(r, "savePath"))
	if p == "" || filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(h.Torrents.CategoryFolder(""), p)
}

func (h *handlers) createCategory(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(param(r, "category"))
	if name == "" {
		text(w, http.StatusBadRequest, "Category cannot be empty")
		return
	}
	switch err := h.Torrents.CreateCategory(r.Context(), name, h.categoryFolder(r)); {
	case errors.Is(err, torrents.ErrBadCategoryName):
		text(w, http.StatusConflict, "Incorrect category name")
	case err != nil:
		// Already there, or its folder can't be used.
		h.Logger.Info("an app's category wasn't created", "category", name, "error", err)
		text(w, http.StatusConflict, "Unable to create category")
	default:
		h.Logger.Info("an app created a category", "category", name)
		ok(w)
	}
}

func (h *handlers) editCategory(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(param(r, "category"))
	if name == "" {
		text(w, http.StatusBadRequest, "Category cannot be empty")
		return
	}
	switch err := h.Torrents.EditCategory(r.Context(), name, h.categoryFolder(r)); {
	case errors.Is(err, torrents.ErrNoSuchCategory):
		text(w, http.StatusNotFound, "Category does not exist")
	case err != nil:
		h.Logger.Info("an app's category wasn't changed", "category", name, "error", err)
		text(w, http.StatusConflict, "Unable to edit category")
	default:
		ok(w)
	}
}

func (h *handlers) removeCategories(w http.ResponseWriter, r *http.Request) {
	if !required(w, r, "categories") {
		return
	}
	var names []string
	for _, n := range strings.Split(param(r, "categories"), "\n") {
		if n = strings.TrimSpace(n); n != "" {
			names = append(names, n)
		}
	}
	if err := h.Torrents.RemoveCategories(r.Context(), names); err != nil {
		h.conflict(w, r, err)
		return
	}
	ok(w)
}

// ---- tags

// tagsParam reads a comma-separated list of tags.
func tagsParam(r *http.Request) []string {
	return torrents.CleanTags(strings.Split(param(r, "tags"), ","))
}

func (h *handlers) addTags(w http.ResponseWriter, r *http.Request) {
	if !required(w, r, "hashes", "tags") {
		return
	}
	h.onTorrents(func(e *engine.Engine, r *http.Request, hs []string) error {
		return e.SetTags(hs, tagsParam(r), nil)
	})(w, r)
}

// removeTags takes the tags given off the torrents, or all of their tags
// when none is given, as qBittorrent does.
func (h *handlers) removeTags(w http.ResponseWriter, r *http.Request) {
	h.onTorrents(func(e *engine.Engine, r *http.Request, hs []string) error {
		tags := tagsParam(r)
		if len(tags) == 0 {
			for _, s := range e.List() {
				if slices.Contains(hs, s.Hash) {
					tags = append(tags, s.Tags...)
				}
			}
		}
		return e.SetTags(hs, nil, tags)
	})(w, r)
}

// createTags notes tags to list before any torrent has them (cross-seed
// makes its tag, then adds with it). Umbra's tags live on torrents, so
// these are kept in memory only, until a torrent has them.
func (h *handlers) createTags(w http.ResponseWriter, r *http.Request) {
	if !required(w, r, "tags") {
		return
	}
	h.madeTags.add(tagsParam(r))
	ok(w)
}

// deleteTags takes tags off every torrent.
func (h *handlers) deleteTags(w http.ResponseWriter, r *http.Request) {
	if !required(w, r, "tags") {
		return
	}
	tags := tagsParam(r)
	h.madeTags.remove(tags)
	e, ok2 := h.engineOr503(w)
	if !ok2 {
		return
	}
	var on []string
	for _, s := range e.List() {
		if slices.ContainsFunc(s.Tags, func(t string) bool { return slices.Contains(tags, t) }) {
			on = append(on, s.Hash)
		}
	}
	if len(on) > 0 {
		if err := e.SetTags(on, nil, tags); err != nil {
			h.conflict(w, r, err)
			return
		}
	}
	ok(w)
}

// tagSet is the tags apps made before using them.
type tagSet struct {
	mu   sync.Mutex
	tags []string
}

func (s *tagSet) add(tags []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range tags {
		if !slices.Contains(s.tags, t) && len(s.tags) < 1000 {
			s.tags = append(s.tags, t)
		}
	}
}

func (s *tagSet) remove(tags []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tags = slices.DeleteFunc(s.tags, func(t string) bool { return slices.Contains(tags, t) })
}

func (s *tagSet) list() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.tags)
}

// ---- folder, trackers, files

// setLocation moves torrents' files, by the same rules as the web UI's
// Move (a full path Umbra can write to).
func (h *handlers) setLocation(w http.ResponseWriter, r *http.Request) {
	if !required(w, r, "hashes", "location") {
		return
	}
	location := strings.TrimSpace(param(r, "location"))
	if location == "" {
		text(w, http.StatusBadRequest, "Save path cannot be empty")
		return
	}
	e, ok2 := h.engineOr503(w)
	if !ok2 {
		return
	}
	hashes := h.known(e, r)
	if len(hashes) == 0 {
		ok(w)
		return
	}
	if _, err := h.Torrents.Move(hashes, location); err != nil {
		if _, isInput := validation.As(err); isInput {
			text(w, http.StatusConflict, "Cannot make save path")
			return
		}
		h.conflict(w, r, err)
		return
	}
	h.Logger.Info("an app is moving torrents", "count", len(hashes), "folder", location, "client", client(r).IP)
	ok(w)
}

func (h *handlers) addTrackers(w http.ResponseWriter, r *http.Request) {
	e, hash, ok2 := h.oneTorrent(w, r)
	if !ok2 {
		return
	}
	var urls []string
	for _, u := range strings.Split(param(r, "urls"), "\n") {
		if u = strings.TrimSpace(u); u != "" {
			urls = append(urls, u)
		}
	}
	if len(urls) > 0 {
		if err := e.AddTrackers(hash, urls); err != nil {
			h.trackerError(w, r, err)
			return
		}
	}
	ok(w)
}

// editTracker replaces one tracker's address. qBittorrent 5.3 names the
// parameters url and newUrl; older ones origUrl and newUrl.
func (h *handlers) editTracker(w http.ResponseWriter, r *http.Request) {
	e, hash, ok2 := h.oneTorrent(w, r)
	if !ok2 {
		return
	}
	from := strings.TrimSpace(param(r, "url"))
	if from == "" {
		from = strings.TrimSpace(param(r, "origUrl"))
	}
	to := strings.TrimSpace(param(r, "newUrl"))
	if from == "" || to == "" {
		missing(w, "url, newUrl")
		return
	}
	tiers, found := trackerTiers(e, hash), false
	for _, tier := range tiers {
		for i, u := range tier {
			if u == from {
				tier[i], found = to, true
			}
		}
	}
	if !found {
		text(w, http.StatusConflict, "Tracker not found")
		return
	}
	if err := e.SetTrackers(hash, tiers); err != nil {
		h.trackerError(w, r, err)
		return
	}
	ok(w)
}

func (h *handlers) removeTrackers(w http.ResponseWriter, r *http.Request) {
	e, hash, ok2 := h.oneTorrent(w, r)
	if !ok2 {
		return
	}
	gone := strings.Split(param(r, "urls"), "|")
	var tiers [][]string
	for _, tier := range trackerTiers(e, hash) {
		if tier = slices.DeleteFunc(tier, func(u string) bool { return slices.Contains(gone, u) }); len(tier) > 0 {
			tiers = append(tiers, tier)
		}
	}
	if err := e.SetTrackers(hash, tiers); err != nil {
		h.trackerError(w, r, err)
		return
	}
	ok(w)
}

// trackerTiers is a torrent's trackers grouped by tier.
func trackerTiers(e *engine.Engine, hash string) [][]string {
	trs, _ := e.Trackers(hash)
	var tiers [][]string
	for _, tr := range trs {
		for len(tiers) <= tr.Tier {
			tiers = append(tiers, nil)
		}
		tiers[tr.Tier] = append(tiers[tr.Tier], tr.URL)
	}
	return slices.DeleteFunc(tiers, func(t []string) bool { return len(t) == 0 })
}

func (h *handlers) trackerError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, engine.ErrBadTracker) {
		text(w, http.StatusBadRequest, "That isn't a tracker address")
		return
	}
	h.conflict(w, r, err)
}

// filePrio sets files' priorities: qBittorrent's 0 skip, 1 normal, 6 high
// and 7 maximum (high in Umbra).
func (h *handlers) filePrio(w http.ResponseWriter, r *http.Request) {
	if !required(w, r, "hash", "id", "priority") {
		return
	}
	var p engine.Priority
	switch param(r, "priority") {
	case "0":
		p = engine.PrioritySkip
	case "1":
		p = engine.PriorityNormal
	case "6", "7":
		p = engine.PriorityHigh
	default:
		text(w, http.StatusBadRequest, "Priority is not valid")
		return
	}
	e, hash, ok2 := h.oneTorrent(w, r)
	if !ok2 {
		return
	}
	files, err := e.Files(hash)
	if err != nil || len(files) == 0 {
		text(w, http.StatusConflict, "Torrent's metadata has not yet downloaded")
		return
	}
	change := map[int]engine.Priority{}
	for _, s := range strings.Split(param(r, "id"), "|") {
		i, err := strconv.Atoi(strings.TrimSpace(s))
		if err != nil || i < 0 || i >= len(files) {
			text(w, http.StatusConflict, "File ID is not valid")
			return
		}
		change[i] = p
	}
	if err := e.SetFilePriorities(hash, change); err != nil {
		h.conflict(w, r, err)
		return
	}
	ok(w)
}

// ---- limits (kept and reported; acted on from M4)

// setShareLimits sets torrents' own share limits. qBittorrent 5.3 also
// requires shareLimitAction and shareLimitsMode; older callers don't send
// them, so Umbra takes it either way (and ignores them).
func (h *handlers) setShareLimits(w http.ResponseWriter, r *http.Request) {
	if !required(w, r, "hashes", "ratioLimit", "seedingTimeLimit") {
		return
	}
	ratio, err1 := strconv.ParseFloat(param(r, "ratioLimit"), 64)
	seeding, err2 := strconv.ParseInt(param(r, "seedingTimeLimit"), 10, 64)
	if err1 != nil || err2 != nil {
		text(w, http.StatusBadRequest, "Bad Request")
		return
	}
	inactive, err := strconv.ParseInt(param(r, "inactiveSeedingTimeLimit"), 10, 64)
	if err != nil {
		inactive = engine.LimitGlobal
	}
	// At a goal Umbra only ever stops a torrent (Dan, 2026-10-30): an app
	// asking for it to be removed there (with its files or not) gets it
	// stopped, still listed, and removes it itself when it's done with it.
	switch param(r, "shareLimitAction") {
	case "Remove", "RemoveWithContent":
		h.noteOnce("removing torrents at their seed goal (they're stopped there instead)")
	case "EnableSuperSeeding":
		h.noteOnce("super seeding at the seed goal (the torrent is stopped there instead)")
	}
	h.onTorrents(func(e *engine.Engine, _ *http.Request, hs []string) error {
		return e.ChangeLimits(hs, func(l *engine.Limits) {
			l.Ratio = shareLimit(ratio)
			l.SeedingMinutes = int64(shareLimit(float64(seeding)))
			l.InactiveMinutes = int64(shareLimit(float64(inactive)))
		})
	})(w, r)
}

// setSpeedLimit sets torrents' own download or upload limit, bytes per
// second (0 or less: none).
func (h *handlers) setSpeedLimit(up bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !required(w, r, "hashes", "limit") {
			return
		}
		limit, err := strconv.ParseInt(param(r, "limit"), 10, 64)
		if err != nil {
			text(w, http.StatusBadRequest, "Bad Request")
			return
		}
		h.onTorrents(func(e *engine.Engine, _ *http.Request, hs []string) error {
			return e.ChangeLimits(hs, func(l *engine.Limits) {
				if up {
					l.Up = max(limit, 0)
				} else {
					l.Down = max(limit, 0)
				}
			})
		})(w, r)
	}
}

// speedLimits answers torrents/downloadLimit and uploadLimit: each
// torrent's own limit by hash.
func (h *handlers) speedLimits(up bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !required(w, r, "hashes") {
			return
		}
		e, ok2 := h.engineOr503(w)
		if !ok2 {
			return
		}
		hashes := h.known(e, r)
		out := map[string]int64{}
		for _, s := range e.List() {
			if slices.Contains(hashes, s.Hash) {
				out[s.Hash] = s.Limits.Down
				if up {
					out[s.Hash] = s.Limits.Up
				}
			}
		}
		writeJSON(w, out)
	}
}

// ---- more about one torrent

// export sends the .torrent file.
func (h *handlers) export(w http.ResponseWriter, r *http.Request) {
	e, hash, ok2 := h.oneTorrent(w, r)
	if !ok2 {
		return
	}
	src, err := e.Source(hash)
	if err != nil || len(src.Torrent) == 0 {
		text(w, http.StatusConflict, "Torrent's metadata has not yet downloaded")
		return
	}
	w.Header().Set("Content-Type", "application/x-bittorrent")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": hash + ".torrent"}))
	_, _ = w.Write(src.Torrent)
}

// webseeds: Umbra uses no web seeds (they'd reach outside the swarm).
func (h *handlers) webseeds(w http.ResponseWriter, r *http.Request) {
	if _, _, ok2 := h.oneTorrent(w, r); ok2 {
		writeJSON(w, []any{})
	}
}

func (h *handlers) count(w http.ResponseWriter, _ *http.Request) {
	e, ok2 := h.engineOr503(w)
	if !ok2 {
		return
	}
	text(w, http.StatusOK, strconv.Itoa(len(e.List())))
}

// ---- what Umbra doesn't do

// notOffered answers a call for a feature Umbra doesn't have (sequential
// download, super seeding, renaming, ...) as done, with no effect, and
// says so in the log once.
func (h *handlers) notOffered(what string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		h.noteOnce(what)
		ok(w)
	}
}

// ignored notes once that a call asked for something Umbra doesn't do,
// unless it asked for the default (usual) value.
func (h *handlers) ignored(r *http.Request, name, usual, what string) {
	if v := strings.TrimSpace(param(r, name)); v != "" && !strings.EqualFold(v, usual) {
		h.noteOnce(what)
	}
}

func (h *handlers) noteOnce(what string) {
	if _, seen := h.noted.LoadOrStore(what, true); !seen {
		h.Logger.Info("an app asked for something Umbra doesn't do; it was ignored (noted once)", "feature", what)
	}
}
