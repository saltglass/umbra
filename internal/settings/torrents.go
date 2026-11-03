package settings

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/saltglass/umbra/internal/validation"
)

// The torrent settings groups. Their pages are Settings → Downloads, Speed,
// Queue and Connection (M2); VPN is in vpn.go.
const (
	GroupDownloads  = "downloads"
	GroupSpeed      = "speed"
	GroupQueue      = "queue"
	GroupConnection = "connection"
)

// Downloads holds Settings → Downloads.
type Downloads struct {
	// Folder is where torrents are saved unless their category or the add
	// says otherwise. Empty means "downloads" inside the data folder.
	Folder string `json:"folder"`
	// IncompleteFolder, when set, holds downloads until they finish; they
	// are then moved to their real folder. Empty means off.
	IncompleteFolder string `json:"incompleteFolder"`
	// Categories, each with the folder its torrents are saved in. Changing a
	// torrent's category never moves its files (Dan, 2026-10-28); moving is
	// its own action.
	Categories []Category `json:"categories"`
	// LowSpaceWarningGB: below this many GB free on the download disk, a
	// banner warns (Dan, 2026-10-29: the person chooses), and downloads
	// that would go below it wait (Dan, 2026-10-30: one level for both;
	// engine/space.go). 0 is off.
	LowSpaceWarningGB int `json:"lowSpaceWarningGB"`
	// WatchFolder, when set, is looked in for .torrent and .magnet files to
	// add (torrents/watch.go); a subfolder named after a category gives its
	// files that category. Empty means off.
	WatchFolder string `json:"watchFolder"`
}

// Category is a name for grouping torrents, the folder they're saved in,
// and limits of its own for them (M4).
type Category struct {
	Name string `json:"name"`
	// Folder is empty for "the default folder".
	Folder string `json:"folder"`
	// Its own seed goals (see Seeding): nil follows Settings → Seeding, a
	// negative number is none for this category. A torrent's own come first.
	Ratio           *float64 `json:"ratio,omitempty"`
	SeedingMinutes  *int     `json:"seedingMinutes,omitempty"`
	InactiveMinutes *int     `json:"inactiveMinutes,omitempty"`
	// Its torrents' speed limits, each torrent's own, in KB/s; 0 is none.
	DownloadLimitKBs int `json:"downloadLimitKBs,omitempty"`
	UploadLimitKBs   int `json:"uploadLimitKBs,omitempty"`
}

// CategoryFolder returns where a torrent in category name is saved: the
// category's folder, else the default one. defaultFolder is Folder resolved
// against the data folder.
func (d Downloads) CategoryFolder(name, defaultFolder string) string {
	for _, c := range d.Categories {
		if c.Name == name && c.Folder != "" {
			return c.Folder
		}
	}
	return defaultFolder
}

// Speed holds Settings → Speed. Speeds are KB/s; 0 is no limit.
type Speed struct {
	DownloadLimitKBs int `json:"downloadLimitKBs"`
	UploadLimitKBs   int `json:"uploadLimitKBs"`
	// Slow mode: a second, lower pair of limits, switched on by hand (the
	// turtle) or by the schedule.
	SlowMode         bool         `json:"slowMode"`
	SlowDownloadKBs  int          `json:"slowDownloadKBs"`
	SlowUploadKBs    int          `json:"slowUploadKBs"`
	SlowModeSchedule SlowSchedule `json:"slowModeSchedule"`
}

// SlowSchedule turns slow mode on during set hours on set days.
type SlowSchedule struct {
	Enabled bool `json:"enabled"`
	// Days are 0 (Sunday) to 6 (Saturday).
	Days []int `json:"days"`
	// From and To are "HH:MM", local time. To earlier than From runs past
	// midnight.
	From string `json:"from"`
	To   string `json:"to"`
}

// Queue holds Settings → Queue.
type Queue struct {
	// MaxActiveDownloads is how many unfinished torrents download at once.
	MaxActiveDownloads int `json:"maxActiveDownloads"`
	// MaxActiveSeeds is how many finished torrents upload at once; 0 is no
	// limit. The others stay announced to their trackers but take no
	// connections.
	MaxActiveSeeds int `json:"maxActiveSeeds"`
}

// Connection holds Settings → Connection.
type Connection struct {
	// ListenPort is the port peers connect to, TCP and UDP. Not used behind
	// the VPN (the provider decides).
	ListenPort int `json:"listenPort"`
	// DHT and PEX find peers through the DHT and through other peers;
	// public torrents only, whatever these say.
	DHT bool `json:"dht"`
	PEX bool `json:"pex"`
}

// Limits for the numbers above.
const (
	MaxMaxActiveDownloads = 50
	MaxMaxActiveSeeds     = 10000
	maxLimitKBs           = 10_000_000
)

var hhmm = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)

var downloadsGroup = group[Downloads]{
	key:      GroupDownloads,
	defaults: func() Downloads { return Downloads{Categories: []Category{}, LowSpaceWarningGB: 5} },
	check: func(d *Downloads, errs *validation.Errors) {
		d.Folder = cleanFolder(d.Folder)
		d.IncompleteFolder = cleanFolder(d.IncompleteFolder)
		if d.Folder != "" {
			checkFolder("folder", d.Folder, errs)
		}
		if d.IncompleteFolder != "" {
			checkFolder("incompleteFolder", d.IncompleteFolder, errs)
			if d.IncompleteFolder == d.Folder {
				errs.Add("incompleteFolder", "Use a different folder from the download folder, or leave it empty.")
			}
		}
		if d.Categories == nil {
			d.Categories = []Category{}
		}
		d.WatchFolder = cleanFolder(d.WatchFolder)
		if d.WatchFolder != "" {
			checkFolder("watchFolder", d.WatchFolder, errs)
			// A download folder holds torrents' own files, and some torrents
			// carry .torrent files of their own: those must never be added.
			busy := slices.ContainsFunc(d.Categories, func(c Category) bool { return cleanFolder(c.Folder) == d.WatchFolder })
			if d.WatchFolder == d.Folder || d.WatchFolder == d.IncompleteFolder || busy {
				errs.Add("watchFolder", "Use a folder of its own, not one torrents download into.")
			}
		}
		if d.LowSpaceWarningGB < 0 || d.LowSpaceWarningGB > 100000 {
			errs.Add("lowSpaceWarningGB", "Enter a number of GB, or 0 for no warning.")
		}
		var seen []string
		for i := range d.Categories {
			c := &d.Categories[i]
			c.Name = strings.TrimSpace(c.Name)
			c.Folder = cleanFolder(c.Folder)
			field := fmt.Sprintf("categories.%d", i)
			switch {
			case c.Name == "":
				errs.Add(field+".name", "Enter a name.")
			case len(c.Name) > 64 || strings.ContainsAny(c.Name, "\\/\x00"):
				errs.Add(field+".name", "Use up to 64 characters, without slashes.")
			case slices.Contains(seen, strings.ToLower(c.Name)):
				errs.Add(field+".name", "There's already a category with this name.")
			}
			seen = append(seen, strings.ToLower(c.Name))
			if c.Folder != "" {
				checkFolder(field+".folder", c.Folder, errs)
			}
			checkGoals(field+".", c.Ratio, c.SeedingMinutes, c.InactiveMinutes, true, errs)
			for name, v := range map[string]int{"downloadLimitKBs": c.DownloadLimitKBs, "uploadLimitKBs": c.UploadLimitKBs} {
				if v < 0 || v > maxLimitKBs {
					errs.Add(field+"."+name, "Enter a speed, or leave it empty for no limit.")
				}
			}
		}
	},
}

var speedGroup = group[Speed]{
	key: GroupSpeed,
	defaults: func() Speed {
		return Speed{
			SlowDownloadKBs: 5 << 10, SlowUploadKBs: 1 << 10,
			SlowModeSchedule: SlowSchedule{Days: []int{1, 2, 3, 4, 5}, From: "08:00", To: "23:00"},
		}
	},
	check: func(s *Speed, errs *validation.Errors) {
		for field, v := range map[string]int{
			"downloadLimitKBs": s.DownloadLimitKBs, "uploadLimitKBs": s.UploadLimitKBs,
			"slowDownloadKBs": s.SlowDownloadKBs, "slowUploadKBs": s.SlowUploadKBs,
		} {
			if v < 0 || v > maxLimitKBs {
				errs.Add(field, "Enter a speed, or leave it empty for no limit.")
			}
		}
		sc := &s.SlowModeSchedule
		if sc.Days == nil {
			sc.Days = []int{}
		}
		slices.Sort(sc.Days)
		sc.Days = slices.Compact(sc.Days)
		for _, d := range sc.Days {
			if d < 0 || d > 6 {
				errs.Add("slowModeSchedule.days", "Days are 0 (Sunday) to 6 (Saturday).")
			}
		}
		if !hhmm.MatchString(sc.From) {
			errs.Add("slowModeSchedule.from", "Use a time like 08:00.")
		}
		if !hhmm.MatchString(sc.To) {
			errs.Add("slowModeSchedule.to", "Use a time like 23:00.")
		}
		if sc.Enabled && len(sc.Days) == 0 {
			errs.Add("slowModeSchedule.days", "Choose at least one day.")
		}
	},
}

var queueGroup = group[Queue]{
	key:      GroupQueue,
	defaults: func() Queue { return Queue{MaxActiveDownloads: 3, MaxActiveSeeds: 25} },
	check: func(q *Queue, errs *validation.Errors) {
		if q.MaxActiveDownloads < 1 || q.MaxActiveDownloads > MaxMaxActiveDownloads {
			errs.Add("maxActiveDownloads", fmt.Sprintf("Enter a number from 1 to %d.", MaxMaxActiveDownloads))
		}
		if q.MaxActiveSeeds < 0 || q.MaxActiveSeeds > MaxMaxActiveSeeds {
			errs.Add("maxActiveSeeds", fmt.Sprintf("Enter a number from 0 (no limit) to %d.", MaxMaxActiveSeeds))
		}
	},
}

var connectionGroup = group[Connection]{
	key:      GroupConnection,
	defaults: func() Connection { return Connection{ListenPort: 6881, DHT: true, PEX: true} },
	check: func(c *Connection, errs *validation.Errors) {
		if c.ListenPort < 1024 || c.ListenPort > 65535 {
			errs.Add("listenPort", "Enter a port from 1024 to 65535.")
		}
	},
}

// Downloads returns Settings → Downloads.
func (s *Service) Downloads() Downloads { return read(s, &s.downloads) }

// SaveDownloads checks and stores Settings → Downloads.
func (s *Service) SaveDownloads(ctx context.Context, d Downloads) (Downloads, error) {
	return saveGroup(ctx, s, downloadsGroup, &s.downloads, d)
}

// Speed returns Settings → Speed.
func (s *Service) Speed() Speed { return read(s, &s.speed) }

// SaveSpeed checks and stores Settings → Speed.
func (s *Service) SaveSpeed(ctx context.Context, v Speed) (Speed, error) {
	return saveGroup(ctx, s, speedGroup, &s.speed, v)
}

// Queue returns Settings → Queue.
func (s *Service) Queue() Queue { return read(s, &s.queue) }

// SaveQueue checks and stores Settings → Queue.
func (s *Service) SaveQueue(ctx context.Context, q Queue) (Queue, error) {
	return saveGroup(ctx, s, queueGroup, &s.queue, q)
}

// Connection returns Settings → Connection.
func (s *Service) Connection() Connection { return read(s, &s.connection) }

// SaveConnection checks and stores Settings → Connection.
func (s *Service) SaveConnection(ctx context.Context, c Connection) (Connection, error) {
	return saveGroup(ctx, s, connectionGroup, &s.connection, c)
}

// loadTorrentGroups loads the groups above. Called from New.
func (s *Service) loadTorrentGroups(ctx context.Context) error {
	var err error
	if s.downloads, err = loadGroup(ctx, s, downloadsGroup); err != nil {
		return err
	}
	if s.speed, err = loadGroup(ctx, s, speedGroup); err != nil {
		return err
	}
	if s.queue, err = loadGroup(ctx, s, queueGroup); err != nil {
		return err
	}
	if s.connection, err = loadGroup(ctx, s, connectionGroup); err != nil {
		return err
	}
	s.seeding, err = loadGroup(ctx, s, seedingGroup)
	return err
}

func cleanFolder(f string) string {
	f = strings.TrimSpace(f)
	if f == "" {
		return ""
	}
	return filepath.Clean(f)
}

// checkFolder requires a full path to a folder Umbra can write to.
func checkFolder(field, folder string, errs *validation.Errors) {
	if !filepath.IsAbs(folder) {
		errs.Add(field, "Enter a full path, like /downloads.")
		return
	}
	if err := CheckWritableFolder(folder); err != nil {
		errs.Add(field, err.Error())
	}
}

// CheckWritableFolder says, in words for the person, why folder can't be
// used, or nil if Umbra can write there.
func CheckWritableFolder(folder string) error {
	st, err := os.Stat(folder)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("%s doesn't exist. Create it (or, in Docker, mount it) first.", folder) //nolint:staticcheck // shown to the person as a sentence
	case err != nil:
		return fmt.Errorf("Umbra can't look at %s (%w).", folder, err) //nolint:staticcheck // see above
	case !st.IsDir():
		return fmt.Errorf("%s isn't a folder.", folder) //nolint:staticcheck // see above
	}
	f, err := os.CreateTemp(folder, ".umbra-write-test-*")
	if err != nil {
		return fmt.Errorf("Umbra can't write to %s (%w). Check the folder's permissions for the user Umbra runs as.", folder, errors.Unwrap(err)) //nolint:staticcheck // see above
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return nil
}
