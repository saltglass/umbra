package qbt

import (
	"maps"
	"net/http"
	"slices"
	"strconv"
	"sync"

	"github.com/saltglass/umbra/internal/engine"
)

// sync/maindata: a caller's live view. Asked with rid=0 it gets everything
// (full_update); asked with the rid of an earlier answer, only what has
// changed since: the fields that changed on each torrent, and lists of
// what was removed.
//
// qBittorrent keeps the earlier answers per session, but Radarr and
// friends sign every request with Basic and have no session. So Umbra
// keeps the last few views for everyone, and makes a new one only when
// something changed: callers polling together share them. A caller whose
// rid is too old (or unknown, after a restart) gets everything again, as
// qBittorrent does.

// keptViews is how many recent views are kept. Each holds every torrent
// (about 1 KB each), so few: a caller polls every second or two and asks
// with the rid it got last.
const keptViews = 8

type view struct {
	rid        int64
	torrents   map[string]torrent
	categories map[string]category
	tags       []string
	trackers   map[string][]string
	server     map[string]any
}

type syncState struct {
	mu    sync.Mutex
	views []*view // oldest first
	next  int64
}

func newSyncState() *syncState { return &syncState{next: 1} }

// current is the latest view, made anew when something changed since it.
func (s *syncState) current(v *view) *view {
	s.mu.Lock()
	defer s.mu.Unlock()
	if n := len(s.views); n > 0 && sameView(s.views[n-1], v) {
		return s.views[n-1]
	}
	v.rid = s.next
	s.next++
	s.views = append(s.views, v)
	if len(s.views) > keptViews {
		s.views = s.views[1:]
	}
	return v
}

// at is the kept view with this rid, or nil.
func (s *syncState) at(rid int64) *view {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, v := range s.views {
		if v.rid == rid {
			return v
		}
	}
	return nil
}

func sameView(a, b *view) bool {
	if len(a.torrents) != len(b.torrents) || !slices.Equal(a.tags, b.tags) || len(a.categories) != len(b.categories) {
		return false
	}
	for h, t := range b.torrents {
		if old, ok := a.torrents[h]; !ok || len(changed(old, t)) > 0 {
			return false
		}
	}
	for n, c := range b.categories {
		if old, ok := a.categories[n]; !ok || old != c {
			return false
		}
	}
	for k, v := range b.server {
		if a.server[k] != v {
			return false
		}
	}
	return maps.EqualFunc(a.trackers, b.trackers, slices.Equal[[]string])
}

// makeView gathers everything maindata reports, now.
func (h *handlers) makeView(e *engine.Engine) *view {
	v := &view{torrents: map[string]torrent{}, categories: h.categoryMap(), tags: h.tagList(e), trackers: map[string][]string{}}
	for _, t := range h.torrentList(e) {
		v.torrents[t.Hash] = t
	}
	for _, s := range e.List() {
		trs, _ := e.Trackers(s.Hash)
		for _, tr := range trs {
			v.trackers[tr.URL] = append(v.trackers[tr.URL], s.Hash)
		}
	}
	v.server = h.serverState(v)
	return v
}

// serverState is maindata's server_state: transfer/info's totals and the
// rest qBittorrent reports, with libtorrent's cache figures at 0.
func (h *handlers) serverState(v *view) map[string]any {
	st := h.transfer()
	tr := h.Torrents.Transfer()
	peers := 0
	for _, t := range v.torrents {
		peers += t.ConnectionsCount
	}
	ratio := "0.00"
	if tr.SessionDown > 0 {
		ratio = strconv.FormatFloat(float64(tr.SessionUp)/float64(tr.SessionDown), 'f', 2, 64)
	}
	for k, x := range map[string]any{
		// Umbra counts since it started, not all time.
		"alltime_dl": tr.SessionDown, "alltime_ul": tr.SessionUp, //nolint:misspell // qBittorrent's names
		"average_time_queue": 0, "free_space_on_disk": max(tr.FreeSpace, 0), "global_ratio": ratio,
		"queued_io_jobs": 0, "queued_tracker_announces": 0, "queueing": true,
		"read_cache_hits": "0", "read_cache_overload": "0", "write_cache_overload": "0",
		"refresh_interval": 1500, "request_latency": 0, "total_buffers_size": 0,
		"total_peer_connections": peers, "total_queued_size": 0, "total_wasted_session": 0,
		"use_alt_speed_limits": tr.SlowMode,
		// qBittorrent 5 can pause its whole session; Umbra can't.
		"session_state": false,
	} {
		st[k] = x
	}
	return st
}

func (h *handlers) maindata(w http.ResponseWriter, r *http.Request) {
	e, ok := h.engineOr503(w)
	if !ok {
		return
	}
	now := h.sync.current(h.makeView(e))
	rid, _ := strconv.ParseInt(param(r, "rid"), 10, 64)
	var before *view
	if rid > 0 {
		before = h.sync.at(rid)
	}
	if before == nil {
		writeJSON(w, fullUpdate(now))
		return
	}
	writeJSON(w, delta(before, now))
}

func fullUpdate(v *view) map[string]any {
	ts := make(map[string]map[string]any, len(v.torrents))
	for hash, t := range v.torrents {
		ts[hash] = asMap(t)
	}
	return map[string]any{
		"rid": v.rid, "full_update": true, "torrents": ts, "categories": v.categories,
		"tags": v.tags, "trackers": v.trackers, "server_state": v.server,
	}
}

// delta is what changed from before to now, leaving out what didn't.
func delta(before, now *view) map[string]any {
	out := map[string]any{"rid": now.rid}
	ts := map[string]map[string]any{}
	for hash, t := range now.torrents {
		old, ok := before.torrents[hash]
		switch {
		case !ok:
			ts[hash] = asMap(t)
		default:
			if c := changed(old, t); len(c) > 0 {
				ts[hash] = c
			}
		}
	}
	if len(ts) > 0 {
		out["torrents"] = ts
	}
	if gone := removed(before.torrents, now.torrents); len(gone) > 0 {
		out["torrents_removed"] = gone
	}
	cs := map[string]category{}
	for n, c := range now.categories {
		if old, ok := before.categories[n]; !ok || old != c {
			cs[n] = c
		}
	}
	if len(cs) > 0 {
		out["categories"] = cs
	}
	if gone := removed(before.categories, now.categories); len(gone) > 0 {
		out["categories_removed"] = gone
	}
	var added, dropped []string
	for _, t := range now.tags {
		if !slices.Contains(before.tags, t) {
			added = append(added, t)
		}
	}
	for _, t := range before.tags {
		if !slices.Contains(now.tags, t) {
			dropped = append(dropped, t)
		}
	}
	if len(added) > 0 {
		out["tags"] = added
	}
	if len(dropped) > 0 {
		out["tags_removed"] = dropped
	}
	trs := map[string][]string{}
	for u, hashes := range now.trackers {
		if !slices.Equal(before.trackers[u], hashes) {
			trs[u] = hashes
		}
	}
	if len(trs) > 0 {
		out["trackers"] = trs
	}
	if gone := removed(before.trackers, now.trackers); len(gone) > 0 {
		out["trackers_removed"] = gone
	}
	st := map[string]any{}
	for k, v := range now.server {
		if before.server[k] != v {
			st[k] = v
		}
	}
	if len(st) > 0 {
		out["server_state"] = st
	}
	return out
}

// removed is the keys of before that aren't in now, sorted.
func removed[V any](before, now map[string]V) []string {
	var out []string
	for k := range before {
		if _, ok := now[k]; !ok {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return out
}
