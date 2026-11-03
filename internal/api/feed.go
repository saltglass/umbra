package api

import (
	"context"
	"reflect"
	"sync"
	"time"

	"github.com/saltglass/umbra/internal/api/gen"
	"github.com/saltglass/umbra/internal/events"
	"github.com/saltglass/umbra/internal/torrents"
)

// feedEvery is how often open browsers get what changed.
const feedEvery = time.Second

// Feed keeps open browsers' torrent lists and totals up to date over the
// live-update stream: the whole list when a browser connects, then about
// once a second only the torrents that changed. While no browser is
// connected it does nothing.
type Feed struct {
	torrents *torrents.Service
	broker   *events.Broker
	wake     chan struct{}

	mu   sync.Mutex
	rev  int64
	last map[string]gen.Torrent
}

// NewFeed makes a Feed and has the broker send its snapshot to every new
// stream.
func NewFeed(t *torrents.Service, b *events.Broker) *Feed {
	f := &Feed{torrents: t, broker: b, wake: make(chan struct{}, 1), last: map[string]gen.Torrent{}}
	b.OnConnect(func() []events.Event {
		evs := []events.Event{{Type: events.Transfer, Data: toTransfer(t.Transfer())}}
		if snap, err := f.Snapshot(); err == nil {
			evs = append([]events.Event{{Type: events.TorrentsSnapshot, Data: snap}}, evs...)
		}
		return evs
	})
	return f
}

// Poke sends what changed now, rather than at the next beat (after an
// action, so the list answers at once).
func (f *Feed) Poke() {
	select {
	case f.wake <- struct{}{}:
	default:
	}
}

// Run sends updates until ctx ends.
func (f *Feed) Run(ctx context.Context) {
	tick := time.NewTicker(feedEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-f.wake:
		}
		if f.broker.Subscribers() == 0 {
			continue
		}
		if d, finished, ok := f.delta(); ok {
			f.broker.Publish(events.Event{Type: events.TorrentsDelta, Data: d})
			for _, t := range finished {
				f.broker.Publish(events.Event{Type: events.TorrentFinished, Data: gen.TorrentFinished{Hash: t.Hash, Name: t.Name, Size: t.Size}})
			}
		}
		f.broker.Publish(events.Event{Type: events.Transfer, Data: toTransfer(f.torrents.Transfer())})
	}
}

// current is every torrent now.
func (f *Feed) current() (map[string]gen.Torrent, []gen.Torrent, error) {
	e, err := f.torrents.Engine()
	if err != nil {
		return nil, nil, err
	}
	list := toTorrents(e)
	m := make(map[string]gen.Torrent, len(list))
	for _, t := range list {
		m[t.Hash] = t
	}
	return m, list, nil
}

// Snapshot is the whole list, at the current rev.
func (f *Feed) Snapshot() (gen.TorrentsSnapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	m, list, err := f.current()
	if err != nil {
		return gen.TorrentsSnapshot{}, err
	}
	// A snapshot that differs from what the feed last sent moves rev on,
	// so a browser holding it ignores a delta made from the older list.
	if !reflect.DeepEqual(m, f.last) {
		f.rev++
		f.last = m
	}
	return gen.TorrentsSnapshot{Rev: f.rev, Torrents: list}, nil
}

// delta is what changed since the last snapshot or delta, and the
// torrents among them that have just finished; ok is false when nothing
// changed (or the engine isn't running).
func (f *Feed) delta() (d gen.TorrentsDelta, finished []gen.Torrent, ok bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	m, list, err := f.current()
	if err != nil {
		return gen.TorrentsDelta{}, nil, false
	}
	d = gen.TorrentsDelta{From: f.rev, Changed: []gen.Torrent{}, Removed: []string{}}
	for _, t := range list {
		old, known := f.last[t.Hash]
		if !known || !reflect.DeepEqual(old, t) {
			d.Changed = append(d.Changed, t)
		}
		if known && justFinished(old, t) {
			finished = append(finished, t)
		}
	}
	for hash := range f.last {
		if _, ok := m[hash]; !ok {
			d.Removed = append(d.Removed, hash)
		}
	}
	if len(d.Changed) == 0 && len(d.Removed) == 0 {
		return d, nil, false
	}
	f.rev++
	f.last = m
	d.Rev = f.rev
	return d, finished, true
}

// justFinished says a torrent the browsers last saw downloading has
// finished. One whose files were already there (added, or checked again)
// finishes after its check, not a download: no "Download finished" for it.
func justFinished(before, now gen.Torrent) bool {
	return before.CompletedAt == nil && now.CompletedAt != nil && before.State == gen.TorrentStateDownloading
}
