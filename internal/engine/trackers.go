package engine

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/anacrolix/torrent/tracker"
)

// trackerLog remembers what each tracker last said to each torrent. anacrolix
// doesn't offer that (it keeps the last announce's error to itself), but it
// logs every announce with its address, info hash and error, so the engine
// reads them from its log (capture).
type trackerLog struct {
	mu sync.Mutex
	// last is the latest announce per torrent and tracker.
	last map[string]map[string]announce
	// names maps a tracker address the engine looked up back to the name.
	names map[string]string
	now   func() time.Time
}

// announce is what one tracker last said about one torrent.
type announce struct {
	at time.Time
	// failure is set when it failed; a later good announce clears it.
	failure string
	// From the last good announce: the swarm as the tracker counts it, and
	// how long it asked to wait before the next announce.
	ok                bool
	seeders, leechers int
	interval          time.Duration
}

func newTrackerLog() *trackerLog {
	return &trackerLog{last: map[string]map[string]announce{}, names: map[string]string{}, now: time.Now}
}

func (l *trackerLog) alias(addr, name string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.names[addr] = name
}

// trackerKey makes the forms anacrolix uses for one tracker the same:
// it announces to udp:// trackers as udp4:// and udp6://.
func trackerKey(url string) string {
	for _, p := range []string{"udp4://", "udp6://"} {
		if rest, ok := strings.CutPrefix(url, p); ok {
			return "udp://" + rest
		}
	}
	return url
}

func (l *trackerLog) record(hash, url string, resp *tracker.AnnounceResponse, err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if n, ok := l.names[url]; ok {
		url = n
	}
	url = trackerKey(url)
	if l.last[hash] == nil {
		l.last[hash] = map[string]announce{}
	}
	prev := l.last[hash][url]
	a := announce{at: l.now()}
	switch {
	case err != nil:
		a.failure = failureText(err)
	case resp != nil:
		a.ok, a.seeders, a.leechers = true, int(resp.Seeders), int(resp.Leechers)
		a.interval = time.Duration(resp.Interval) * time.Second
	default:
		// A good announce without an answer to read: keep the counts.
		a.ok, a.seeders, a.leechers, a.interval = true, prev.seeders, prev.leechers, prev.interval
	}
	l.last[hash][url] = a
}

// get is what a tracker last said about a torrent, if anything.
func (l *trackerLog) get(hash, url string) (announce, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	a, ok := l.last[hash][trackerKey(url)]
	return a, ok
}

// failureText is what a tracker said, without anacrolix's wrapping:
// `tracker gave failure reason: "Unregistered torrent"` becomes
// `Unregistered torrent`.
func failureText(err error) string {
	s := err.Error()
	if rest, ok := strings.CutPrefix(s, "tracker gave failure reason: "); ok {
		if u, uerr := strconv.Unquote(rest); uerr == nil {
			return u
		}
		return rest
	}
	return s
}

// messages are the trackers' current failures, such as "Unregistered
// torrent".
func (l *trackerLog) messages(hash string) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []string
	for _, a := range l.last[hash] {
		if a.failure != "" {
			out = append(out, a.failure)
		}
	}
	sort.Strings(out)
	return out
}

// swarmSeeds and swarmPeers are the biggest swarm any tracker reports.
func (l *trackerLog) swarmSeeds(hash string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, a := range l.last[hash] {
		if a.ok {
			n = max(n, a.seeders)
		}
	}
	return n
}

func (l *trackerLog) swarmPeers(hash string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, a := range l.last[hash] {
		if a.ok {
			n = max(n, a.leechers)
		}
	}
	return n
}

func (l *trackerLog) forget(hash string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.last, hash)
}

// keepOnly forgets what trackers no longer in a torrent's list said, so a
// removed tracker's "unregistered" or swarm count stops counting.
func (l *trackerLog) keepOnly(hash string, tiers [][]string) {
	keep := map[string]bool{}
	for _, tier := range tiers {
		for _, u := range tier {
			keep[trackerKey(u)] = true
		}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for u := range l.last[hash] {
		if !keep[u] {
			delete(l.last[hash], u)
		}
	}
}

// capture is the log handler given to anacrolix. It picks the "announced"
// lines out for the trackerLog, and passes warnings on at debug level (the
// library is chatty and most of it is normal peer-to-peer weather).
type capture struct {
	trk   *trackerLog
	out   *slog.Logger
	attrs []slog.Attr
}

func (c *capture) Enabled(context.Context, slog.Level) bool { return true }

func (c *capture) Handle(ctx context.Context, r slog.Record) error {
	if r.Message == "announced" {
		var hash, url string
		var resp *tracker.AnnounceResponse
		var err error
		visit := func(a slog.Attr) bool {
			switch a.Key {
			case "short infohash":
				hash = strings.ToLower(fmt.Sprint(a.Value.Any()))
			case "url":
				url = fmt.Sprint(a.Value.Any())
			case "resp":
				switch v := a.Value.Any().(type) {
				case tracker.AnnounceResponse:
					resp = &v
				case *tracker.AnnounceResponse:
					resp = v
				}
			case "err":
				if e, ok := a.Value.Any().(error); ok {
					err = e
				}
			}
			return true
		}
		for _, a := range c.attrs {
			visit(a)
		}
		r.Attrs(visit)
		if hash != "" && url != "" {
			c.trk.record(hash, url, resp, err)
		}
		return nil
	}
	if r.Level >= slog.LevelWarn {
		c.out.Log(ctx, slog.LevelDebug, r.Message, "component", "anacrolix")
	}
	return nil
}

func (c *capture) WithAttrs(attrs []slog.Attr) slog.Handler {
	n := *c
	n.attrs = append(append([]slog.Attr(nil), c.attrs...), attrs...)
	return &n
}

func (c *capture) WithGroup(string) slog.Handler { return c }
