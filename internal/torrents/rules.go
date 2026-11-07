package torrents

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/saltglass/umbra/internal/engine"
	"github.com/saltglass/umbra/internal/settings"
	"github.com/saltglass/umbra/internal/validation"
)

// The rules both of Umbra's APIs follow: the native one the web UI uses
// and the qBittorrent-compatible one the apps use. They live here so the
// APIs only translate, and the two can't drift apart. A problem with the
// input comes back as validation.Errors, its fields named as in the
// native API.

// AddRequest is a torrent to add, as either API receives it.
type AddRequest struct {
	Magnet  string
	Torrent []byte
	// Category must already exist (Settings → Downloads); empty is none.
	Category string
	Tags     []string
	// SavePath is a full path; empty means the category's folder, else
	// the default one.
	SavePath   string
	Stopped    bool
	Priorities []engine.Priority
	// Limits are its own share and speed limits; nil for the global ones.
	Limits *engine.Limits
	// built is set for a torrent Umbra has just made (create.go): its files
	// as they were when read, so it seeds without reading them again.
	built []engine.FileStamp
}

// Add checks a torrent to add and adds it. alreadyAdded says Umbra had it
// already (its hash is still returned, and nothing changed). Any other
// error from the engine is about the input ("that isn't a torrent file").
func (s *Service) Add(req AddRequest) (hash string, alreadyAdded bool, err error) {
	req.Magnet, req.SavePath, req.Category = strings.TrimSpace(req.Magnet), strings.TrimSpace(req.SavePath), strings.TrimSpace(req.Category)
	var errs validation.Errors
	if (req.Magnet == "") == (len(req.Torrent) == 0) {
		errs.Add("magnet", "Give a magnet link or a .torrent file (one of them).")
	}
	if req.SavePath != "" && !filepath.IsAbs(req.SavePath) {
		errs.Add("savePath", "Enter a full path, like /downloads/linux.")
	}
	if req.Category != "" && !s.HasCategory(req.Category) {
		errs.Add("category", "There's no category called "+req.Category+". Add it in Settings → Downloads first.")
	}
	if err := errs.Err(); err != nil {
		return "", false, err
	}
	if req.SavePath == "" {
		req.SavePath = s.CategoryFolder(req.Category)
	}
	e, err := s.Engine()
	if err != nil {
		return "", false, err
	}
	hash, err = e.Add(engine.AddRequest{
		Magnet: req.Magnet, Torrent: req.Torrent, Category: req.Category, Tags: CleanTags(req.Tags),
		SavePath: req.SavePath, Stopped: req.Stopped, Priorities: req.Priorities, Limits: req.Limits,
		Built: req.built,
	})
	if errors.Is(err, engine.ErrAlreadyAdded) {
		return hash, true, nil
	}
	return hash, false, err
}

// CategoryFolder is where a torrent in the category is saved: the
// category's own folder, else the default one ("" is no category).
func (s *Service) CategoryFolder(category string) string {
	d := s.settings.Downloads()
	return d.CategoryFolder(category, s.DefaultFolder(d))
}

// HasCategory says Settings → Downloads has the category.
func (s *Service) HasCategory(name string) bool {
	for _, c := range s.settings.Downloads().Categories {
		if c.Name == name {
			return true
		}
	}
	return false
}

// Category errors, for the API to put in its own words.
var (
	ErrCategoryExists  = errors.New("there's already a category with that name")
	ErrNoSuchCategory  = errors.New("there's no category with that name")
	ErrBadCategoryName = errors.New("a category's name is up to 64 characters, without slashes")
)

// CreateCategory adds a category to Settings → Downloads, as apps do
// (Radarr makes its own). folder is a full path, or "" for the default
// folder. Names are compared without regard to case, as Settings does.
func (s *Service) CreateCategory(ctx context.Context, name, folder string) error {
	s.categoryMu.Lock()
	defer s.categoryMu.Unlock()
	name = strings.TrimSpace(name)
	d := s.settings.Downloads()
	if slices.ContainsFunc(d.Categories, func(c settings.Category) bool { return strings.EqualFold(c.Name, name) }) {
		return ErrCategoryExists
	}
	d.Categories = append(d.Categories, settings.Category{Name: name, Folder: folder})
	return s.saveCategories(ctx, d, len(d.Categories)-1)
}

// EditCategory changes a category's folder. Torrents already in it stay
// where they are, as when it's changed in Settings.
func (s *Service) EditCategory(ctx context.Context, name, folder string) error {
	s.categoryMu.Lock()
	defer s.categoryMu.Unlock()
	d := s.settings.Downloads()
	i := slices.IndexFunc(d.Categories, func(c settings.Category) bool { return c.Name == name })
	if i < 0 {
		return ErrNoSuchCategory
	}
	d.Categories[i].Folder = folder
	return s.saveCategories(ctx, d, i)
}

// RemoveCategories removes categories from Settings → Downloads; their
// torrents are left with none (their files stay where they are).
func (s *Service) RemoveCategories(ctx context.Context, names []string) error {
	s.categoryMu.Lock()
	defer s.categoryMu.Unlock()
	d := s.settings.Downloads()
	d.Categories = slices.DeleteFunc(d.Categories, func(c settings.Category) bool { return slices.Contains(names, c.Name) })
	if _, err := s.settings.SaveDownloads(ctx, d); err != nil {
		return err
	}
	e, err := s.Engine()
	if err != nil {
		return nil // nothing to clear until the engine runs; Settings no longer lists them
	}
	var in []string
	for _, t := range e.List() {
		if t.Category != "" && slices.Contains(names, t.Category) {
			in = append(in, t.Hash)
		}
	}
	if len(in) == 0 {
		return nil
	}
	return e.SetCategory(in, "")
}

// saveCategories saves d, telling a bad name (category i's) apart from
// other problems (a folder that can't be used).
func (s *Service) saveCategories(ctx context.Context, d settings.Downloads, i int) error {
	_, err := s.settings.SaveDownloads(ctx, d)
	if errs, ok := validation.As(err); ok {
		if _, bad := errs[fmt.Sprintf("categories.%d.name", i)]; bad {
			return ErrBadCategoryName
		}
	}
	return err
}

// SetCategory sets torrents' category ("" for none); their files stay
// put (Dan, 2026-10-28).
func (s *Service) SetCategory(hashes []string, category string) error {
	category = strings.TrimSpace(category)
	var errs validation.Errors
	if len(hashes) == 0 {
		errs.Add("hashes", "Choose at least one torrent.")
	}
	if category != "" && !s.HasCategory(category) {
		errs.Add("category", "There's no category called "+category+". Add it in Settings → Downloads first.")
	}
	if err := errs.Err(); err != nil {
		return err
	}
	e, err := s.Engine()
	if err != nil {
		return err
	}
	return e.SetCategory(hashes, category)
}

// Move starts moving torrents' files to folder, a full path that must be
// writable (the same check as the folders in Settings). Every torrent is
// looked up first, so an unknown one moves nothing. It returns the folder
// as cleaned.
func (s *Service) Move(hashes []string, folder string) (string, error) {
	folder = strings.TrimSpace(folder)
	var errs validation.Errors
	if len(hashes) == 0 {
		errs.Add("hashes", "Choose at least one torrent.")
	}
	if !filepath.IsAbs(folder) {
		errs.Add("folder", "Enter a full path, like /downloads/linux.")
	} else {
		folder = filepath.Clean(folder)
		if err := settings.CheckWritableFolder(folder); err != nil {
			errs.Add("folder", err.Error())
		}
	}
	if err := errs.Err(); err != nil {
		return "", err
	}
	e, err := s.Engine()
	if err != nil {
		return "", err
	}
	for _, hash := range hashes {
		if _, err := e.Layout(hash); err != nil {
			return "", err
		}
	}
	for _, hash := range hashes {
		if err := e.SetFolder(hash, folder); err != nil {
			return "", err
		}
	}
	return folder, nil
}

// CleanTags trims tags and drops empty and repeated ones. It never
// returns nil.
func CleanTags(in []string) []string {
	out := []string{}
	for _, t := range in {
		if t = strings.TrimSpace(t); t != "" && !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out
}

// State is what a torrent is doing, in the words both APIs start from.
// The engine's own states are finer in places (seeding stalled) and
// coarser in others (it doesn't know a tracker has dropped the torrent).
type State string

// The States, in the order StateOf decides them.
const (
	StateError           State = "error"        // Message says why
	StateMissingFiles    State = "missingFiles" // Message says where
	StateChecking        State = "checking"
	StateMoving          State = "moving"
	StatePaused          State = "paused"
	StateWaitingForVPN   State = "waitingForVpn"
	StateUnregistered    State = "unregistered" // every tracker refuses it; Message says so
	StateFetchingDetails State = "fetchingDetails"
	StateWaitingForSpace State = "waitingForSpace" // Status.Space says how much it needs
	StateQueued          State = "queued"
	StateSeeding         State = "seeding"
	StateDownloading     State = "downloading"
)

// Row is one torrent as the APIs list it: the engine's status, its
// trackers, its State, and its place in the queue.
type Row struct {
	engine.Status
	Trackers []engine.TrackerStatus
	State    State
	// Message explains an error, missing files or an unregistered torrent,
	// as a sentence for the person.
	Message string
	// QueuePosition is its place among the queued torrents (1 runs next);
	// 0 when it isn't queued.
	QueuePosition int
}

// Rows is every torrent in e, in the engine's order.
func Rows(e *engine.Engine) []Row {
	list := e.List()
	out := make([]Row, len(list))
	var queued []int
	for i, s := range list {
		trs, _ := e.Trackers(s.Hash)
		st, msg := StateOf(s, trs)
		out[i] = Row{Status: s, Trackers: trs, State: st, Message: msg}
		if st == StateQueued {
			queued = append(queued, i)
		}
	}
	sort.SliceStable(queued, func(a, b int) bool { return list[queued[a]].Position < list[queued[b]].Position })
	for n, i := range queued {
		out[i].QueuePosition = n + 1
	}
	return out
}

// StateOf works out a torrent's State from the engine's status and its
// trackers. Stopping, checking and moving come first; then a torrent held
// by the VPN; then one every tracker has dropped.
func StateOf(s engine.Status, trs []engine.TrackerStatus) (State, string) {
	switch s.State {
	case engine.StateError:
		return StateError, capitalize(s.Message)
	case engine.StateMissingFiles:
		return StateMissingFiles, "The files aren't in " + s.SavePath + " any more: they were moved or deleted outside Umbra."
	case engine.StateChecking:
		return StateChecking, ""
	case engine.StateMoving:
		return StateMoving, ""
	case engine.StatePaused, engine.StateSeedingPaused:
		return StatePaused, goalMessage(s)
	}
	if s.Held {
		return StateWaitingForVPN, ""
	}
	if Unregistered(trs) {
		return StateUnregistered, "Tracker says this torrent is no longer registered"
	}
	switch s.State {
	case engine.StateMetadata:
		return StateFetchingDetails, ""
	case engine.StateQueued:
		if s.Space != nil {
			return StateWaitingForSpace, ""
		}
		return StateQueued, ""
	case engine.StateSeeding, engine.StateSeedingStalled:
		return StateSeeding, ""
	}
	return StateDownloading, ""
}

// Unregistered says no tracker works and one says the torrent isn't
// registered with it, as a private tracker does for a torrent it has
// removed (the words trackers use vary).
func Unregistered(trs []engine.TrackerStatus) bool {
	found := false
	for _, tr := range trs {
		if tr.State == engine.TrackerWorking {
			return false
		}
		m := strings.ToLower(tr.Message)
		if strings.Contains(m, "unregistered") || strings.Contains(m, "not registered") || strings.Contains(m, "torrent not found") {
			found = true
		}
	}
	return found
}

// goalMessage says which seed goal stopped a torrent, or "" if none did.
func goalMessage(s engine.Status) string {
	f := s.InForce
	switch s.AtGoal {
	case engine.GoalRatio:
		return "Stopped at its seed ratio of " + strconv.FormatFloat(f.Ratio, 'f', -1, 64)
	case engine.GoalSeedingTime:
		return "Stopped after seeding for " + spanOf(f.SeedingMinutes)
	case engine.GoalInactive:
		return "Stopped after " + spanOf(f.InactiveMinutes) + " with nothing uploaded"
	}
	return ""
}

// spanOf says a number of minutes the way people do: "45 min", "3 h",
// "1 h 30 min", "2 days".
func spanOf(m int64) string {
	switch {
	case m < 60:
		return fmt.Sprintf("%d min", m)
	case m%(24*60) == 0:
		if m == 24*60 {
			return "1 day"
		}
		return fmt.Sprintf("%d days", m/(24*60))
	case m%60 == 0:
		return fmt.Sprintf("%d h", m/60)
	}
	return fmt.Sprintf("%d h %d min", m/60, m%60)
}

// capitalize makes an engine message start like a sentence.
func capitalize(s string) string {
	if s == "" || s[0] < 'a' || s[0] > 'z' {
		return s
	}
	return string(s[0]-32) + s[1:]
}
