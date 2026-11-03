// Package logs keeps Umbra's recent log lines in memory for the Logs page
// (System → Logs): a slog handler that passes every line on to the normal
// output and keeps the last few thousand at Info and above, with what's
// secret in them hidden first (for both).
package logs

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"
)

// Size is how many lines the buffer keeps.
const Size = 5000

// Entry is one log line.
type Entry struct {
	// Seq numbers the lines, from 1, in the order they were written.
	Seq   uint64
	Time  time.Time
	Level slog.Level
	// Message and Attrs have had secrets hidden (see redact.go).
	Message string
	// Torrent is the torrent the line is about (its "torrent" attribute),
	// or empty for Umbra itself.
	Torrent string
	Attrs   []Attr
}

// Attr is one key=value of a line, its value as text.
type Attr struct {
	Key, Value string
}

// subscriberBuffer is how far a live feed may fall behind before it is
// closed (the page reconnects and catches up from the buffer).
const subscriberBuffer = 256

// Buffer is the last Size lines.
type Buffer struct {
	mu      sync.Mutex
	entries []Entry // a ring: next is where the next line goes
	next    int
	full    bool
	seq     uint64
	subs    map[chan Entry]struct{}
}

// NewBuffer makes an empty buffer.
func NewBuffer() *Buffer {
	return &Buffer{entries: make([]Entry, Size), subs: map[chan Entry]struct{}{}}
}

func (b *Buffer) add(e Entry) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.seq++
	e.Seq = b.seq
	b.entries[b.next] = e
	b.next = (b.next + 1) % len(b.entries)
	if b.next == 0 {
		b.full = true
	}
	for ch := range b.subs {
		select {
		case ch <- e:
		default:
			delete(b.subs, ch)
			close(ch)
		}
	}
}

// all is every kept line, oldest first. The caller holds mu.
func (b *Buffer) allLocked() []Entry {
	if !b.full {
		return slices.Clone(b.entries[:b.next])
	}
	return append(slices.Clone(b.entries[b.next:]), b.entries[:b.next]...)
}

// Query picks lines.
type Query struct {
	// Levels to include: slog.LevelInfo, LevelWarn, LevelError. Empty
	// includes all.
	Levels []slog.Level
	// Torrent keeps only the lines about this torrent (by name or hash).
	Torrent string
	// Text keeps lines containing it, in the message, the torrent or an
	// attribute, any case.
	Text string
	// Before keeps lines older than this Seq (0: up to the newest); After
	// newer than this one.
	Before, After uint64
	// Limit is the most lines given, the newest of those that match (0:
	// all).
	Limit int
}

// Page is what a query found.
type Page struct {
	// Entries are oldest first.
	Entries []Entry
	// More says older lines match too (ask again with Before).
	More bool
	// Counts are the lines at each level that match everything but
	// Levels and Before/After/Limit: the Logs page's counts.
	Counts map[slog.Level]int
	// Torrents are the torrents the buffer has lines about, by name.
	Torrents []string
}

// Find answers a query.
func (b *Buffer) Find(q Query) Page {
	b.mu.Lock()
	all := b.allLocked()
	b.mu.Unlock()
	text := strings.ToLower(q.Text)
	p := Page{Counts: map[slog.Level]int{slog.LevelInfo: 0, slog.LevelWarn: 0, slog.LevelError: 0}}
	seen := map[string]bool{}
	var hits []Entry
	for _, e := range all {
		if e.Torrent != "" && !seen[e.Torrent] {
			seen[e.Torrent] = true
			p.Torrents = append(p.Torrents, e.Torrent)
		}
		if (q.Torrent != "" && !e.about(q.Torrent)) || (text != "" && !e.contains(text)) {
			continue
		}
		p.Counts[bucket(e.Level)]++
		if len(q.Levels) > 0 && !slices.Contains(q.Levels, bucket(e.Level)) {
			continue
		}
		if (q.Before != 0 && e.Seq >= q.Before) || e.Seq <= q.After {
			continue
		}
		hits = append(hits, e)
	}
	if q.Limit > 0 && len(hits) > q.Limit {
		hits, p.More = hits[len(hits)-q.Limit:], true
	}
	p.Entries = hits
	slices.Sort(p.Torrents)
	return p
}

// bucket puts a level in one of the three the page shows.
func bucket(l slog.Level) slog.Level {
	switch {
	case l >= slog.LevelError:
		return slog.LevelError
	case l >= slog.LevelWarn:
		return slog.LevelWarn
	}
	return slog.LevelInfo
}

func (e Entry) about(torrent string) bool {
	if strings.EqualFold(e.Torrent, torrent) {
		return true
	}
	for _, a := range e.Attrs {
		if a.Key == "hash" && strings.EqualFold(a.Value, torrent) {
			return true
		}
	}
	return false
}

func (e Entry) contains(lower string) bool {
	if strings.Contains(strings.ToLower(e.Message), lower) || strings.Contains(strings.ToLower(e.Torrent), lower) {
		return true
	}
	for _, a := range e.Attrs {
		if strings.Contains(strings.ToLower(a.Value), lower) {
			return true
		}
	}
	return false
}

// Subscribe gives each new line as it is written, and a function to stop.
// The channel is closed if its reader falls far behind.
func (b *Buffer) Subscribe() (<-chan Entry, func()) {
	ch := make(chan Entry, subscriberBuffer)
	b.mu.Lock()
	b.subs[ch] = struct{}{}
	b.mu.Unlock()
	return ch, func() {
		b.mu.Lock()
		if _, ok := b.subs[ch]; ok {
			delete(b.subs, ch)
			close(ch)
		}
		b.mu.Unlock()
	}
}

// Handler is a slog.Handler that hides secrets, keeps the line (at Info
// and above, and not a successful web request), and passes it on to next.
func (b *Buffer) Handler(next slog.Handler) slog.Handler {
	return &handler{buf: b, next: next}
}

type handler struct {
	buf   *Buffer
	next  slog.Handler
	attrs []slog.Attr // from WithAttrs, keys already prefixed by groups
	group string      // the open groups, "a.b."
}

func (h *handler) Enabled(ctx context.Context, l slog.Level) bool {
	return l >= slog.LevelInfo || h.next.Enabled(ctx, l)
}

func (h *handler) Handle(ctx context.Context, r slog.Record) error {
	// The same record with secrets hidden, for both outputs.
	clean := slog.NewRecord(r.Time, r.Level, redactText(r.Message), r.PC)
	var flat []Attr
	for _, a := range h.attrs {
		flat = appendFlat(flat, "", a)
	}
	r.Attrs(func(a slog.Attr) bool {
		a = redactAttr(a)
		clean.AddAttrs(a)
		flat = appendFlat(flat, h.group, a)
		return true
	})
	if r.Level >= slog.LevelInfo && keep(r.Level, flat) {
		e := Entry{Time: r.Time, Level: r.Level, Message: clean.Message}
		for _, a := range flat {
			if a.Key == "torrent" {
				e.Torrent = a.Value
				continue
			}
			e.Attrs = append(e.Attrs, a)
		}
		h.buf.add(e)
	}
	if h.next.Enabled(ctx, r.Level) {
		return h.next.Handle(ctx, clean)
	}
	return nil
}

// keep leaves out successful web requests (every page load and poll would
// otherwise push the torrents' lines out of the buffer).
func keep(l slog.Level, attrs []Attr) bool {
	return l >= slog.LevelWarn || !slices.Contains(attrs, Attr{Key: "component", Value: "http"})
}

func (h *handler) WithAttrs(as []slog.Attr) slog.Handler {
	clean := make([]slog.Attr, len(as))
	prefixed := slices.Clone(h.attrs)
	for i, a := range as {
		clean[i] = redactAttr(a)
		prefixed = append(prefixed, slog.Attr{Key: h.group + clean[i].Key, Value: clean[i].Value})
	}
	return &handler{buf: h.buf, next: h.next.WithAttrs(clean), attrs: prefixed, group: h.group}
}

func (h *handler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	return &handler{buf: h.buf, next: h.next.WithGroup(name), attrs: h.attrs, group: h.group + name + "."}
}

// appendFlat adds an attribute as text, a group's members as "group.key".
func appendFlat(out []Attr, prefix string, a slog.Attr) []Attr {
	v := a.Value.Resolve()
	if v.Kind() == slog.KindGroup {
		p := prefix
		if a.Key != "" {
			p += a.Key + "."
		}
		for _, m := range v.Group() {
			out = appendFlat(out, p, m)
		}
		return out
	}
	if a.Key == "" {
		return out
	}
	return append(out, Attr{Key: prefix + a.Key, Value: v.String()})
}
