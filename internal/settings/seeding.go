package settings

import (
	"context"
	"fmt"

	"github.com/saltglass/umbra/internal/validation"
)

// GroupSeeding is Settings → Seeding (M4).
const GroupSeeding = "seeding"

// Seeding holds Settings → Seeding: the seed goals for every finished
// torrent. A category's goals, or a torrent's own (what an app sent, or the
// person set), come first. At a goal a torrent is stopped, never removed
// (Dan, 2026-10-30): it leaves Umbra only when the person removes it, or
// an app does, taking its files over.
type Seeding struct {
	// Ratio (uploaded over downloaded), SeedingMinutes and
	// InactiveMinutes (seeding with nothing uploaded) are the goals; nil is
	// none. There are none on a new install (Dan, 2026-10-30): torrents
	// seed until someone, or an app, stops them.
	Ratio           *float64 `json:"ratio"`
	SeedingMinutes  *int     `json:"seedingMinutes"`
	InactiveMinutes *int     `json:"inactiveMinutes"`
}

// The goals' bounds.
const (
	maxRatio   = 10_000
	maxMinutes = 10 * 365 * 24 * 60 // ten years
)

var seedingGroup = group[Seeding]{
	key:      GroupSeeding,
	defaults: func() Seeding { return Seeding{} },
	check: func(s *Seeding, errs *validation.Errors) {
		checkGoals("", s.Ratio, s.SeedingMinutes, s.InactiveMinutes, false, errs)
	},
}

// checkGoals checks seed goals; prefix names their fields ("" or
// "categories.0."). A category's goal may also be negative, for "none
// for this category" where Settings → Seeding has one.
func checkGoals(prefix string, ratio *float64, seeding, inactive *int, mayBeNone bool, errs *validation.Errors) {
	low := 0.0
	if mayBeNone {
		low = -1
	}
	if ratio != nil && (*ratio < low || *ratio > maxRatio) {
		errs.Add(prefix+"ratio", fmt.Sprintf("Enter a ratio from 0 to %d, or leave it empty.", maxRatio))
	}
	for field, v := range map[string]*int{"seedingMinutes": seeding, "inactiveMinutes": inactive} {
		if v != nil && (float64(*v) < low || *v > maxMinutes) {
			errs.Add(prefix+field, "Enter a number of minutes (up to ten years), or leave it empty.")
		}
	}
}

// Seeding returns Settings → Seeding.
func (s *Service) Seeding() Seeding { return read(s, &s.seeding) }

// SaveSeeding checks and stores Settings → Seeding.
func (s *Service) SaveSeeding(ctx context.Context, v Seeding) (Seeding, error) {
	return saveGroup(ctx, s, seedingGroup, &s.seeding, v)
}
