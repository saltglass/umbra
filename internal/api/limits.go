package api

import (
	"encoding/json"
	"net/http"

	"github.com/saltglass/umbra/internal/api/gen"
	"github.com/saltglass/umbra/internal/engine"
	"github.com/saltglass/umbra/internal/validation"
)

// A torrent's limits (M4): its own, set in its Limits dialog or sent by an
// app, and the ones in force, resolved from its own, its category's and
// Settings → Seeding (engine/goals.go).

// The bounds of what a torrent's own limits may be, as for Settings.
const (
	maxRatio    = 10_000
	maxMinutes  = 10 * 365 * 24 * 60
	maxSpeedKBs = 10_000_000
)

// GetTorrentLimits returns a torrent's own limits and the ones in force.
func (h *Handlers) GetTorrentLimits(w http.ResponseWriter, r *http.Request, hash gen.Hash) {
	e, ok := h.engineFor(w, r)
	if !ok {
		return
	}
	for _, s := range e.List() {
		if s.Hash == hash {
			writeJSON(w, http.StatusOK, gen.TorrentLimits{Own: ownOut(s.Limits), InForce: inForceOut(s.InForce), Category: s.Category})
			return
		}
	}
	writeTorrentNotFound(w)
}

func ownOut(l engine.Limits) gen.OwnLimits {
	goal := func(v float64) *float64 {
		switch v {
		case engine.LimitGlobal:
			return nil
		case engine.LimitNone:
			v = -1
		}
		return &v
	}
	minutes := func(v int64) *int {
		g := goal(float64(v))
		if g == nil {
			return nil
		}
		n := int(*g)
		return &n
	}
	return gen.OwnLimits{
		Ratio: goal(l.Ratio), SeedingMinutes: minutes(l.SeedingMinutes), InactiveMinutes: minutes(l.InactiveMinutes),
		DownloadLimitKBs: int((l.Down + 1023) >> 10), UploadLimitKBs: int((l.Up + 1023) >> 10),
	}
}

func inForceOut(f engine.InForce) gen.LimitsInForce {
	goal := func(v float64) *float64 {
		if v < 0 {
			return nil
		}
		return &v
	}
	minutes := func(v int64) *int {
		if v < 0 {
			return nil
		}
		n := int(v)
		return &n
	}
	from := func(s engine.LimitSource) gen.LimitSource {
		if s == engine.FromNone {
			return gen.LimitSourceNone
		}
		return gen.LimitSource(s)
	}
	out := gen.LimitsInForce{
		Ratio: goal(f.Ratio), SeedingMinutes: minutes(f.SeedingMinutes), InactiveMinutes: minutes(f.InactiveMinutes),
		DownloadLimitKBs: int((f.Down + 1023) >> 10), UploadLimitKBs: int((f.Up + 1023) >> 10),
	}
	out.From.Ratio, out.From.SeedingMinutes, out.From.InactiveMinutes = from(f.RatioFrom), from(f.SeedingFrom), from(f.InactiveFrom)
	out.From.DownloadLimitKBs, out.From.UploadLimitKBs = from(f.DownFrom), from(f.UpFrom)
	return out
}

// SetTorrentsLimits changes the fields given of torrents' own limits. A
// field left out isn't touched (so several torrents keep their own values
// for it), where null means "follow the category": the body is read as
// raw fields to tell the two apart.
func (h *Handlers) SetTorrentsLimits(w http.ResponseWriter, r *http.Request) {
	var raw map[string]json.RawMessage
	if !decode(w, r, &raw) {
		return
	}
	var errs validation.Errors
	var hashes []string
	if err := json.Unmarshal(raw["hashes"], &hashes); err != nil || len(hashes) == 0 {
		errs.Add("hashes", "Choose at least one torrent.")
	}
	var changes []func(*engine.Limits)
	// A goal: null follows the category, negative is none.
	goal := func(field string, max float64, set func(*engine.Limits, float64)) {
		b, given := raw[field]
		if !given {
			return
		}
		var v *float64
		if err := json.Unmarshal(b, &v); err != nil || (v != nil && *v > max) {
			errs.Add(field, "Enter a number, or leave it to follow the category.")
			return
		}
		to := float64(engine.LimitGlobal)
		switch {
		case v == nil:
		case *v < 0:
			to = engine.LimitNone
		default:
			to = *v
		}
		changes = append(changes, func(l *engine.Limits) { set(l, to) })
	}
	goal("ratio", maxRatio, func(l *engine.Limits, v float64) { l.Ratio = v })
	goal("seedingMinutes", maxMinutes, func(l *engine.Limits, v float64) { l.SeedingMinutes = int64(v) })
	goal("inactiveMinutes", maxMinutes, func(l *engine.Limits, v float64) { l.InactiveMinutes = int64(v) })
	speed := func(field string, set func(*engine.Limits, int64)) {
		b, given := raw[field]
		if !given {
			return
		}
		var v int64
		if err := json.Unmarshal(b, &v); err != nil || v < 0 || v > maxSpeedKBs {
			errs.Add(field, "Enter a speed, or leave it empty for none of its own.")
			return
		}
		changes = append(changes, func(l *engine.Limits) { set(l, v<<10) })
	}
	speed("downloadLimitKBs", func(l *engine.Limits, v int64) { l.Down = v })
	speed("uploadLimitKBs", func(l *engine.Limits, v int64) { l.Up = v })
	if err := errs.Err(); err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	e, ok := h.engineFor(w, r)
	if !ok {
		return
	}
	if err := e.ChangeLimits(hashes, func(l *engine.Limits) {
		for _, c := range changes {
			c(l)
		}
	}); err != nil {
		h.writeEngineError(w, r, err)
		return
	}
	h.Feed.Poke()
	w.WriteHeader(http.StatusNoContent)
}
