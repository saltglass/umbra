package api

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/saltglass/umbra/internal/api/gen"
	"github.com/saltglass/umbra/internal/engine"
	"github.com/saltglass/umbra/internal/events"
	"github.com/saltglass/umbra/internal/secrets"
	"github.com/saltglass/umbra/internal/settings"
	"github.com/saltglass/umbra/internal/store/storetest"
	"github.com/saltglass/umbra/internal/torrents"
)

func TestJustFinished(t *testing.T) {
	at := time.Now()
	row := func(state gen.TorrentState, done bool) gen.Torrent {
		r := gen.Torrent{State: state}
		if done {
			r.CompletedAt = &at
		}
		return r
	}
	for _, c := range []struct {
		what        string
		before, now gen.Torrent
		want        bool
	}{
		{"a download finishing", row(gen.TorrentStateDownloading, false), row(gen.TorrentStateSeeding, true), true},
		{"still downloading", row(gen.TorrentStateDownloading, false), row(gen.TorrentStateDownloading, false), false},
		{"files already there, checked", row(gen.TorrentStateChecking, false), row(gen.TorrentStateSeeding, true), false},
		{"seeding all along", row(gen.TorrentStateSeeding, true), row(gen.TorrentStateSeeding, true), false},
		{"finished while paused (a recheck)", row(gen.TorrentStatePaused, false), row(gen.TorrentStatePaused, true), false},
	} {
		if got := justFinished(c.before, c.now); got != c.want {
			t.Errorf("%s: %v", c.what, got)
		}
	}
}

// A browser asking for the whole list (GET /torrents, or a new stream) must
// not take a change the open streams haven't been sent: they'd never get it
// while nothing else changed (a stopped torrent added just before, say).
// No beat runs here, so only the snapshot can send it.
func TestASnapshotSendsTheChangeItTakesToOpenStreams(t *testing.T) {
	svc := feedService(t)
	broker := events.NewBroker()
	feed := NewFeed(svc, broker)

	open, stop := broker.Subscribe() // a browser already showing the list
	defer stop()
	first, err := feed.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	file, hash := makeTorrent(t, "added-stopped.bin")
	if _, _, err := svc.Add(torrents.AddRequest{Torrent: file, Stopped: true}); err != nil {
		t.Fatal(err)
	}
	second, err := feed.Snapshot() // another browser opens the list
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Torrents) != 1 || second.Rev != first.Rev+1 {
		t.Fatalf("second snapshot: rev %d (first %d), %d torrents", second.Rev, first.Rev, len(second.Torrents))
	}
	select {
	case ev := <-open:
		d, ok := ev.Data.(gen.TorrentsDelta)
		if ev.Type != events.TorrentsDelta || !ok || d.From != first.Rev || d.Rev != second.Rev || len(d.Changed) != 1 || d.Changed[0].Hash != hash {
			t.Fatalf("the open stream got %s %+v", ev.Type, ev.Data)
		}
	default:
		t.Fatal("the open stream was sent nothing: the added torrent never reaches it")
	}
	// Asking again with nothing changed sends nothing more.
	if _, err := feed.Snapshot(); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-open:
		t.Fatalf("nothing changed, but the stream got %s", ev.Type)
	default:
	}
}

// feedService is a torrents.Service on loopback with nothing running.
func feedService(t *testing.T) *torrents.Service {
	t.Helper()
	db := storetest.New(t)
	box, err := secrets.New("test-secret-key-0123456789")
	if err != nil {
		t.Fatal(err)
	}
	st, err := settings.New(context.Background(), db, box, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	svc := torrents.NewService(t.TempDir(), st, slog.New(slog.DiscardHandler))
	svc.SetTune(func(c *engine.Config) {
		c.ListenPort, c.ListenHost = 0, "127.0.0.1"
		c.DHT, c.PEX = false, false
	})
	svc.Apply(torrents.WantedFrom(st))
	t.Cleanup(svc.Close)
	return svc
}

// The list of torrents being made goes out when it changes, not every beat.
func TestTheCreationsListIsSentWhenItChanges(t *testing.T) {
	svc := feedService(t)
	broker := events.NewBroker()
	feed := NewFeed(svc, broker)
	stream, stop := broker.Subscribe()
	defer stop()
	sent := func() []gen.Creation {
		t.Helper()
		select {
		case ev := <-stream:
			l, ok := ev.Data.([]gen.Creation)
			if ev.Type != events.Creations || !ok {
				t.Fatalf("got %s %+v", ev.Type, ev.Data)
			}
			return l
		default:
			return nil
		}
	}

	feed.sendCreations() // nothing being made: an empty list, once
	if l := sent(); l == nil || len(l) != 0 {
		t.Fatalf("first: %+v", l)
	}
	feed.sendCreations()
	if l := sent(); l != nil {
		t.Fatalf("unchanged, sent again: %+v", l)
	}
	l, _ := svc.ListFolder("")
	file := filepath.Join(l.Entries[0].Path, "a.txt")
	if err := os.WriteFile(file, []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := svc.Create(torrents.CreateRequest{Path: file})
	if err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); ; {
		if cs := svc.Creations(); len(cs) == 1 && cs[0].State == torrents.CreationDone {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("never made")
		}
		time.Sleep(10 * time.Millisecond)
	}
	feed.sendCreations()
	if l := sent(); len(l) != 1 || l[0].Id != c.ID || l[0].State != gen.CreationStateDone {
		t.Fatalf("made: %+v", l)
	}
	feed.sendCreations()
	if l := sent(); l != nil {
		t.Fatalf("unchanged, sent again: %+v", l)
	}
}
