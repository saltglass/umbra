package api

import (
	"context"
	"encoding/json"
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

	// lastCreations is the list of torrents being made as last sent
	// (JSON), so it's sent again only when it changes.
	lastCreations string

	mu   sync.Mutex
	rev  int64
	last map[string]gen.Torrent // the list as at rev, by hash
	list []gen.Torrent          // the same, in the engine's order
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
		// A page opened while a torrent is being made shows it at once.
		if c := t.Creations(); len(c) > 0 {
			evs = append(evs, events.Event{Type: events.Creations, Data: toCreations(c)})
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
		f.mu.Lock()
		_ = f.stepLocked() // the engine isn't running: nothing to send
		f.mu.Unlock()
		f.sendCreations()
		f.broker.Publish(events.Event{Type: events.Transfer, Data: toTransfer(f.torrents.Transfer())})
	}
}

// PokeCreations sends the list of torrents being made now (after one is
// added or removed), with the rest of the beat.
func (f *Feed) PokeCreations() { f.Poke() }

// sendCreations sends the list of torrents being made when it has changed
// since it was last sent: about once a second while one is read (its
// progress moves), and once when one finishes or goes. Only Run calls it.
func (f *Feed) sendCreations() {
	list := toCreations(f.torrents.Creations())
	b, err := json.Marshal(list)
	if err != nil || string(b) == f.lastCreations {
		return
	}
	f.lastCreations = string(b)
	f.broker.Publish(events.Event{Type: events.Creations, Data: list})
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

// Snapshot is the whole list, at the current rev. When the list has
// changed since the feed last sent it, the change goes to every open
// stream first (as a beat would send it), so the rev the snapshot is at
// is one every browser already connected is brought to as well; a
// snapshot never takes a change without it being sent.
func (f *Feed) Snapshot() (gen.TorrentsSnapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.stepLocked(); err != nil {
		return gen.TorrentsSnapshot{}, err
	}
	return gen.TorrentsSnapshot{Rev: f.rev, Torrents: f.list}, nil
}

// stepLocked sends what changed since the last snapshot or delta, and the
// "finished" events among it, and moves rev on; it sends nothing when
// nothing changed (or when the engine isn't running: the error). It
// publishes while holding f.mu, so the deltas reach every stream in the
// order of their revs.
func (f *Feed) stepLocked() error {
	m, list, err := f.current()
	if err != nil {
		return err
	}
	var finished []gen.Torrent
	d := gen.TorrentsDelta{From: f.rev, Changed: []gen.Torrent{}, Removed: []string{}}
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
	f.list = list
	if len(d.Changed) == 0 && len(d.Removed) == 0 {
		return nil
	}
	f.rev++
	f.last = m
	d.Rev = f.rev
	f.broker.Publish(events.Event{Type: events.TorrentsDelta, Data: d})
	for _, t := range finished {
		f.broker.Publish(events.Event{Type: events.TorrentFinished, Data: gen.TorrentFinished{Hash: t.Hash, Name: t.Name, Size: t.Size}})
	}
	return nil
}

// justFinished says a torrent the browsers last saw downloading has
// finished. One whose files were already there (added, or checked again)
// finishes after its check, not a download: no "Download finished" for it.
func justFinished(before, now gen.Torrent) bool {
	return before.CompletedAt == nil && now.CompletedAt != nil && before.State == gen.TorrentStateDownloading
}
