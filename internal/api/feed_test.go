package api

import (
	"testing"
	"time"

	"github.com/saltglass/umbra/internal/api/gen"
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
