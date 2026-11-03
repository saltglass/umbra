package engine

import "time"

// Seed goals (share limits): a finished torrent is stopped when it reaches
// its seed ratio, its seeding time, or a time seeding with nothing
// uploaded (M4, docs/m4-plan.md step 2). It's never removed at a goal (Dan,
// 2026-10-30): a torrent leaves Umbra only when the person removes it, or
// an app does, which takes its files over. A stopped one stays listed and
// says which goal it reached, so nothing is left on disk unknown.
//
// Each limit comes from the torrent's own limits (what an app sent, or what
// the person set), else its category's, else the global ones (Settings →
// Seeding). Someone who starts a torrent again after it stopped at a goal
// wants it to seed on, so its goals aren't acted on again until they change
// (qBittorrent would stop it again at once).

// Goal names a seed goal.
type Goal string

// The seed goals: the ratio, the seeding time, and the time seeding with
// nothing uploaded.
const (
	GoalRatio       Goal = "ratio"
	GoalSeedingTime Goal = "seedingTime"
	GoalInactive    Goal = "inactive"
)

// LimitSource says where a limit in force comes from.
type LimitSource string

// Where a limit comes from: the torrent's own, its category's, the global
// one (Settings → Seeding), or nowhere (FromNone: there's no such limit).
const (
	FromTorrent  LimitSource = "torrent"
	FromCategory LimitSource = "category"
	FromGlobal   LimitSource = "global"
	FromNone     LimitSource = ""
)

// InForce are the limits a torrent works to, each resolved: Ratio,
// SeedingMinutes and InactiveMinutes are LimitNone or the goal, Down and Up
// 0 or bytes a second. The ...From fields say where each comes from.
type InForce struct {
	Limits
	RatioFrom, SeedingFrom, InactiveFrom, DownFrom, UpFrom LimitSource
}

// inForceLocked resolves a torrent's limits. Caller holds e.mu.
func (e *Engine) inForceLocked(en *entry) InForce {
	cfg := e.settings()
	own := en.rec.limits()
	cat, haveCat := cfg.Categories[en.rec.Category]
	if !haveCat || en.rec.Category == "" {
		cat = GlobalLimits()
	}
	global := Limits{Ratio: LimitNone, SeedingMinutes: LimitNone, InactiveMinutes: LimitNone}
	if cfg.Goals != nil {
		global = *cfg.Goals
	}
	var f InForce
	goal := func(own, cat, global float64) (float64, LimitSource) {
		switch {
		case own != LimitGlobal:
			return own, sourceUnlessNone(own, FromTorrent)
		case cat != LimitGlobal:
			return cat, sourceUnlessNone(cat, FromCategory)
		case global >= 0:
			return global, FromGlobal
		}
		return LimitNone, FromNone
	}
	f.Ratio, f.RatioFrom = goal(own.Ratio, cat.Ratio, global.Ratio)
	var m float64
	m, f.SeedingFrom = goal(float64(own.SeedingMinutes), float64(cat.SeedingMinutes), float64(global.SeedingMinutes))
	f.SeedingMinutes = int64(m)
	m, f.InactiveFrom = goal(float64(own.InactiveMinutes), float64(cat.InactiveMinutes), float64(global.InactiveMinutes))
	f.InactiveMinutes = int64(m)
	speed := func(own, cat int64) (int64, LimitSource) {
		switch {
		case own > 0:
			return own, FromTorrent
		case cat > 0:
			return cat, FromCategory
		}
		return 0, FromNone
	}
	f.Down, f.DownFrom = speed(own.Down, cat.Down)
	f.Up, f.UpFrom = speed(own.Up, cat.Up)
	return f
}

func sourceUnlessNone(v float64, s LimitSource) LimitSource {
	if v < 0 {
		return FromNone
	}
	return s
}

// reachedLocked is the first goal a torrent has reached, or "" for none.
func (e *Engine) reachedLocked(en *entry, f InForce, now time.Time) Goal {
	if f.Ratio >= 0 && en.ratio() >= f.Ratio {
		return GoalRatio
	}
	if f.SeedingMinutes >= 0 && en.rec.SeedSeconds >= f.SeedingMinutes*60 {
		return GoalSeedingTime
	}
	if f.InactiveMinutes >= 0 && en.running() {
		idleSince := en.started
		if en.lastSent.After(idleSince) {
			idleSince = en.lastSent
		}
		if now.Sub(idleSince) >= time.Duration(f.InactiveMinutes)*time.Minute {
			return GoalInactive
		}
	}
	return ""
}

// seedGoalsLocked stops the finished torrents that have reached a goal.
// Caller holds e.mu.
func (e *Engine) seedGoalsLocked(now time.Time) {
	stopped := false
	for _, en := range e.ents {
		if !en.done() || !en.rec.HaveInfo || en.rec.Stopped || en.rec.PastGoal || en.rec.Pending ||
			en.busy != "" || en.verifying || en.problem != "" || en.missing {
			continue
		}
		g := e.reachedLocked(en, e.inForceLocked(en), now)
		if g == "" {
			continue
		}
		en.rec.Stopped, en.rec.AtGoal = true, g
		en.dirty = true
		stopped = true
		e.logger.Info("stopped a torrent at its seed goal", "torrent", en.rec.Name, "goal", g)
	}
	if stopped {
		e.reconcile(now)
		if err := e.saveDirtyLocked(); err != nil {
			e.logger.Warn("couldn't save Umbra's records", "error", err)
		}
	}
}

// startedPastGoal notes that someone started a torrent stopped at a seed
// goal: it seeds on, and its goals aren't acted on until they change.
func startedPastGoal(en *entry) {
	if en.rec.AtGoal != "" {
		en.rec.AtGoal, en.rec.PastGoal = "", true
	}
}

// ratio is uploaded over what was downloaded, or over its size for a
// torrent that arrived finished.
func (en *entry) ratio() float64 {
	denom := en.downloaded()
	if denom == 0 {
		denom = en.have
	}
	if denom <= 0 {
		return 0
	}
	return float64(en.uploaded()) / float64(denom)
}
