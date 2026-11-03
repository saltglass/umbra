package engine

// A torrent's own limits: share limits (ratio, seeding time) and speed
// limits. Kept with the torrent and reported back from M3, because the
// apps that drive qBittorrent send them on adding (Radarr, when its
// indexer asks for a seed ratio) and read them back to decide when a
// download may be removed. The speed limits are acted on in share.go,
// the share limits (seed goals) in goals.go.

// LimitGlobal and LimitNone are the share limits' special values, as
// qBittorrent writes them: follow the global limit, or no limit at all.
const (
	LimitGlobal = -2
	LimitNone   = -1
)

// Limits are one torrent's limits.
type Limits struct {
	// Ratio is uploaded over downloaded; SeedingMinutes is time seeding;
	// InactiveMinutes is time seeding with nothing uploaded. Each is
	// LimitGlobal, LimitNone, or the limit.
	Ratio           float64 `json:"ratio"`
	SeedingMinutes  int64   `json:"seedingMinutes"`
	InactiveMinutes int64   `json:"inactiveMinutes"`
	// Down and Up are bytes per second; 0 is no limit of its own.
	Down int64 `json:"down,omitempty"`
	Up   int64 `json:"up,omitempty"`
}

// GlobalLimits are a torrent's limits until it's given its own: the
// global share limits and no speed limit of its own.
func GlobalLimits() Limits {
	return Limits{Ratio: LimitGlobal, SeedingMinutes: LimitGlobal, InactiveMinutes: LimitGlobal}
}

func (r *record) limits() Limits {
	if r.Limits == nil {
		return GlobalLimits()
	}
	return *r.Limits
}

// ChangeLimits changes torrents' limits with change, which gets each
// torrent's current ones.
func (e *Engine) ChangeLimits(hashes []string, change func(*Limits)) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	ens, err := e.find(hashes)
	if err != nil {
		return err
	}
	for _, en := range ens {
		l := en.rec.limits()
		change(&l)
		en.rec.Limits = &l
		if l == GlobalLimits() {
			en.rec.Limits = nil
		}
		// New goals apply, even to one started again past its old goal.
		en.rec.PastGoal = false
		en.dirty = true
	}
	// New speed limits apply now, not at the next beat.
	e.shareLimitsLocked()
	return e.saveDirtyLocked()
}
