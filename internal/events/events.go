// Package events broadcasts live updates to connected browsers over
// Server-Sent Events, so pages refresh when something changes instead of
// polling.
package events

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"
)

// Event types. Keep in step with GET /events in api/openapi.yaml.
const (
	SettingsChanged  = "settings.changed"
	TorrentsSnapshot = "torrents.snapshot"
	TorrentsDelta    = "torrents.delta"
	Transfer         = "transfer"
	TorrentFinished  = "torrent.finished"
	Creations        = "creations"
)

// Event is one update. Data is encoded as JSON.
type Event struct {
	Type string
	Data any
}

// subscriberBuffer is how many events a slow browser may fall behind
// before it is disconnected. Dropping events quietly would leave its pages
// stale, so instead its stream ends: the browser reconnects by itself and
// refetches everything on reconnect.
const subscriberBuffer = 32

// keepAlive is how often a comment line is sent on an idle stream so
// proxies don't close it.
const keepAlive = 25 * time.Second

// Broker fans events out to every connected stream.
type Broker struct {
	mu   sync.Mutex
	subs map[chan Event]struct{}
	// initial gives a new stream its first events (the full torrent list),
	// after it has subscribed, so nothing published meanwhile is missed.
	initial func() []Event
}

// OnConnect sets what every new stream is sent first.
func (b *Broker) OnConnect(fn func() []Event) {
	b.mu.Lock()
	b.initial = fn
	b.mu.Unlock()
}

// NewBroker returns an empty Broker.
func NewBroker() *Broker {
	return &Broker{subs: map[chan Event]struct{}{}}
}

// Publish sends ev to every subscriber without waiting for slow ones. A
// subscriber whose buffer is full has fallen too far behind: it is dropped
// and its channel closed, which ends its stream so the browser reconnects
// and catches up.
func (b *Broker) Publish(ev Event) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for ch := range b.subs {
		select {
		case ch <- ev:
		default:
			// Only Publish closes, and only while holding mu and removing
			// ch from subs, so nothing sends on a closed channel and no
			// channel is closed twice.
			delete(b.subs, ch)
			close(ch)
		}
	}
}

// Subscribe returns a channel of events and a function to stop receiving.
// The channel is closed if the subscriber falls too far behind (see
// Publish); calling stop afterwards is still safe.
func (b *Broker) Subscribe() (<-chan Event, func()) {
	ch := make(chan Event, subscriberBuffer)
	b.mu.Lock()
	b.subs[ch] = struct{}{}
	b.mu.Unlock()
	return ch, func() {
		b.mu.Lock()
		delete(b.subs, ch)
		b.mu.Unlock()
	}
}

// Subscribers returns the number of connected streams.
func (b *Broker) Subscribers() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.subs)
}

// ServeHTTP streams events until the client disconnects.
func (b *Broker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ch, cancel := b.Subscribe()
	defer cancel()
	b.mu.Lock()
	initial := b.initial
	b.mu.Unlock()
	var first []Event
	if initial != nil {
		first = initial()
	}
	Stream(w, r, first, ch, func(ev Event) (Event, bool) { return ev, true })
}

// Stream writes a Server-Sent Events stream: first, then whatever arrives
// on ch (as event converts it; false skips it), until the client goes or
// ch is closed (a subscriber that fell behind: the browser reconnects and
// catches up).
func Stream[T any](w http.ResponseWriter, r *http.Request, first []Event, ch <-chan T, event func(T) (Event, bool)) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("Connection", "keep-alive")
	// Tell nginx-style proxies not to buffer the stream.
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprint(w, "retry: 5000\n\n")
	for _, ev := range first {
		if !write(w, ev) {
			return
		}
	}
	flusher.Flush()
	tick := time.NewTicker(keepAlive)
	defer tick.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-tick.C:
			if _, err := fmt.Fprint(w, ": keep-alive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case v, ok := <-ch:
			if !ok {
				return
			}
			ev, send := event(v)
			if !send {
				continue
			}
			if !write(w, ev) {
				return
			}
			flusher.Flush()
		}
	}
}

// write sends one event; false means the stream is gone.
func write(w http.ResponseWriter, ev Event) bool {
	data, err := json.Marshal(ev.Data)
	if err != nil {
		return true // skip what can't be encoded
	}
	_, err = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Type, data)
	return err == nil
}
