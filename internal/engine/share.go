package engine

import (
	"math"
	"slices"

	"golang.org/x/time/rate"
)

// Sharing the speed limits fairly (M4, docs/m4-plan.md step 1).
//
// anacrolix draws every connection's data from one limiter for the whole
// client, so a torrent with fast peers could take nearly all of a limit
// for many seconds while another crawled. anacrolix also checks a limiter
// per torrent (Torrent.SetRateLimiters, since v1.64.0; Umbra wrote it and
// carried it as a patch until then), and each beat the engine shares the global limit out
// between the torrents that want it:
//
//   - a torrent that used clearly less than its part last beat, and has
//     allowance left, is given a little more than it used (so it can speed
//     up), and never less than a quarter of an even part;
//   - the rest is split evenly among the torrents that used all of theirs;
//   - whatever is left over is spread among them all, so a lull costs
//     nothing;
//   - a torrent's own limit (or its category's) caps its part, with or
//     without a global one.
//
// The torrents' parts add up to the global limit, so the client's own
// limiters are left unlimited (see Open). With no limits at all, no torrent
// is limited.

// share is a torrent's own pair of limiters, handed to anacrolix once for
// as long as the torrent is in the client; changing their limits takes
// effect at once.
type share struct {
	down, up *rate.Limiter
	// downNow and upNow are its speeds over the last beat, bytes a second.
	downNow, upNow float64
}

func newShare() *share {
	return &share{down: rate.NewLimiter(unlimited, unlimitedBurst), up: rate.NewLimiter(unlimited, unlimitedBurst)}
}

// unlimited is a torrent's limit when it has none: far beyond any network,
// but not rate.Inf. golang.org/x/time/rate works out a limiter's tokens as
// the time passed times its limit; going from rate.Inf to a number at the
// same instant as its last change makes that 0 × ∞, NaN, and a limiter
// whose tokens are NaN never limits again. unlimitedBurst is what a read
// may take at once (anacrolix cuts reads to the burst).
const (
	unlimited      = rate.Limit(1 << 40)
	unlimitedBurst = 1 << 20
)

// The sharing's knobs.
const (
	// A torrent using less than satisfiedBelow of its part is satisfied, and
	// is given growBy times what it used.
	satisfiedBelow = 0.8
	growBy         = 1.5
	// minPart is the least part of an even split a torrent is given.
	minPart = 0.25
)

// claim is one torrent's say in sharing a limit.
type claim struct {
	en *entry
	// own is its own cap (bytes a second; +Inf for none); used and had are
	// what it used and was allowed last beat.
	own, used, had float64
	// spare: it has allowance left over now. One that used little but has
	// none left was held back (it's paying off a burst), not satisfied.
	spare bool
}

// spareIn says a limiter has at least half its burst left.
func spareIn(l *rate.Limiter) bool { return l.Tokens() >= float64(l.Burst())/2 }

// shareLimitsLocked sets every running torrent's limiters for the beat
// ahead. Caller holds e.mu.
func (e *Engine) shareLimitsLocked() {
	cfg := e.settings()
	var downs, ups []claim
	for _, en := range e.ents {
		if !en.running() || en.share == nil {
			continue
		}
		l := e.inForceLocked(en) // its own speed limits, else its category's
		up := claim{en: en, own: capOf(l.Up), used: en.share.upNow, had: limitNow(en.share.up), spare: spareIn(en.share.up)}
		ups = append(ups, up)
		if en.done() {
			// A finished torrent downloads nothing; its own cap still holds.
			setLimit(en.share.down, capOf(l.Down))
			continue
		}
		downs = append(downs, claim{en: en, own: capOf(l.Down), used: en.share.downNow, had: limitNow(en.share.down), spare: spareIn(en.share.down)})
	}
	for _, c := range shareOut(globalOf(cfg.DownloadLimitKBs), downs) {
		setLimit(c.en.share.down, c.had)
	}
	for _, c := range shareOut(globalOf(cfg.UploadLimitKBs), ups) {
		setLimit(c.en.share.up, c.had)
	}
}

// shareOut decides each claim's part of the limit global (bytes a second;
// +Inf for none) and returns the claims with had set to it.
func shareOut(global float64, cs []claim) []claim {
	if len(cs) == 0 {
		return cs
	}
	if math.IsInf(global, 1) {
		for i := range cs {
			cs[i].had = cs[i].own
		}
		return cs
	}
	even := global / float64(len(cs))
	// What each would take: a satisfied torrent a bit more than it used, any
	// other as much as it can get; never more than its own cap.
	wants := make([]float64, len(cs))
	for i, c := range cs {
		w := math.Inf(1)
		if c.spare && !math.IsInf(c.had, 1) && c.had > 0 && c.used < satisfiedBelow*c.had {
			w = max(c.used*growBy, even*minPart)
		}
		wants[i] = min(w, c.own)
	}
	// Water-filling: the smallest wants are met first, and what they leave
	// is split among the rest.
	order := make([]int, len(cs))
	for i := range order {
		order[i] = i
	}
	slices.SortFunc(order, func(a, b int) int {
		switch {
		case wants[a] < wants[b]:
			return -1
		case wants[a] > wants[b]:
			return 1
		}
		return 0
	})
	left := global
	for n, i := range order {
		part := min(wants[i], left/float64(len(order)-n))
		cs[i].had = part
		left -= part
	}
	// What nobody wanted is spread among them all, within their own caps.
	for left > 1 {
		open := 0
		for _, c := range cs {
			if c.had < c.own {
				open++
			}
		}
		if open == 0 {
			break
		}
		extra := left / float64(open)
		for i, c := range cs {
			if c.had < c.own {
				add := min(extra, c.own-c.had)
				cs[i].had += add
				left -= add
			}
		}
	}
	return cs
}

// limitNow is a torrent's limiter's limit, bytes a second (+Inf for none).
func limitNow(l *rate.Limiter) float64 {
	if l.Limit() >= unlimited {
		return math.Inf(1)
	}
	return float64(l.Limit())
}

// capOf is a torrent's own limit (bytes a second; 0 is none) as a cap.
func capOf(bytesPerSecond int64) float64 {
	if bytesPerSecond <= 0 {
		return math.Inf(1)
	}
	return float64(bytesPerSecond)
}

// globalOf is a global limit in KB/s (0 is none) as a cap.
func globalOf(kbs int) float64 {
	if kbs <= 0 {
		return math.Inf(1)
	}
	return float64(kbs) * 1024
}

// setLimit sets a torrent's limiter to bytesPerSecond (+Inf for none). The
// burst is a quarter of a second's worth, at least a whole chunk (16 KiB,
// which an upload needs) and at most 256 KiB. anacrolix cuts reads to the
// burst and charges them afterwards, so the burst is also the most a
// torrent can be in debt: kept small, a torrent whose part shrinks isn't
// left with nothing for seconds.
func setLimit(l *rate.Limiter, bytesPerSecond float64) {
	if math.IsInf(bytesPerSecond, 1) {
		l.SetLimit(unlimited)
		l.SetBurst(unlimitedBurst)
		return
	}
	bytesPerSecond = max(bytesPerSecond, 1)
	l.SetLimit(rate.Limit(bytesPerSecond))
	l.SetBurst(min(max(int(bytesPerSecond/4), 16<<10), 256<<10))
}
