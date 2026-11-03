package engine

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

// Editing a running torrent's trackers switches them in place: the torrent
// isn't dropped (which would interrupt it, and a re-added torrent used to
// go tracker-blind), the new tracker is asked at once, and the removed one
// stops being asked.
func TestEditingTrackersInPlace(t *testing.T) {
	old, replacement := startTracker(t), startTracker(t)
	c := makeContent(t, "Edit.Trackers.2020", contentOpts{announce: old.url()})
	e, _ := openEngine(t, &loopbackNet{}, engineOpts{})
	hash, err := e.Add(AddRequest{Torrent: c.torrent})
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "the first tracker to be asked", func() bool { return old.called(c.hash) > 0 })
	handle := engineTorrent(e, hash)()

	if err := e.SetTrackers(hash, [][]string{{replacement.url()}}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the new tracker to be asked", func() bool { return replacement.called(c.hash) > 0 })
	if engineTorrent(e, hash)() != handle {
		t.Error("the torrent was dropped and added again to change its trackers")
	}
	if trs, _ := e.Trackers(hash); len(trs) != 1 || trs[0].URL != replacement.url() {
		t.Errorf("trackers = %+v", trs)
	}
	// The old one asks for a 1 s interval; once removed it may hear
	// "stopped", then nothing.
	before := old.called(c.hash)
	time.Sleep(3 * time.Second)
	if n := old.called(c.hash) - before; n > 1 {
		t.Errorf("the removed tracker was asked %d more times", n)
	}
}

// A removed tracker's "Unregistered torrent" stops counting at once, so the
// torrent leaves the Error state when the bad tracker is removed.
func TestRemovingATrackerForgetsWhatItSaid(t *testing.T) {
	bad, good := startTracker(t), startTracker(t)
	c := makeContent(t, "Forget.Failure.2020", contentOpts{announce: bad.url()})
	bad.set(c.hash, "Unregistered torrent")
	e, _ := openEngine(t, &loopbackNet{}, engineOpts{})
	hash, err := e.Add(AddRequest{Torrent: c.torrent})
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "the failure", func() bool { m, _ := e.TrackerMessages(hash); return len(m) > 0 })
	if err := e.SetTrackers(hash, [][]string{{good.url()}}); err != nil {
		t.Fatal(err)
	}
	if m, _ := e.TrackerMessages(hash); len(m) != 0 {
		t.Errorf("messages after removing the tracker: %q", m)
	}
}

// Reannounce asks again now, though the tracker asked for an hour.
func TestReannounceAsksNow(t *testing.T) {
	tr := startTracker(t)
	tr.setInterval(3600)
	c := makeContent(t, "Reannounce.2020", contentOpts{announce: tr.url()})
	e, _ := openEngine(t, &loopbackNet{}, engineOpts{})
	hash, err := e.Add(AddRequest{Torrent: c.torrent})
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "the first announce", func() bool { return tr.called(c.hash) > 0 })
	before := tr.called(c.hash)
	if err := e.Reannounce([]string{hash}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "a second announce", func() bool { return tr.called(c.hash) > before })

	// A paused torrent is skipped, and an unknown one is an error.
	if err := e.Stop([]string{hash}); err != nil {
		t.Fatal(err)
	}
	if err := e.Reannounce([]string{hash}); err != nil {
		t.Errorf("reannouncing a paused torrent: %v", err)
	}
	if err := e.Reannounce([]string{strings.Repeat("0", 40)}); !errors.Is(err, ErrNotFound) {
		t.Errorf("an unknown torrent: %v", err)
	}
}

// A paused torrent's trackers change in its record, kept for when it runs;
// AddTrackers adds the new ones each in a tier of its own.
func TestEditingAPausedTorrentsTrackers(t *testing.T) {
	c := makeContent(t, "Paused.Edit.2020", contentOpts{announce: "http://127.0.0.1:1/announce"})
	dir := t.TempDir()
	e, _ := openEngine(t, &loopbackNet{}, engineOpts{dir: dir})
	hash, err := e.Add(AddRequest{Torrent: c.torrent, Stopped: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.AddTrackers(hash, []string{"udp://127.0.0.1:2/announce", "http://127.0.0.1:1/announce"}); err != nil {
		t.Fatal(err)
	}
	urls := func(e *Engine) (out []string) {
		trs, _ := e.Trackers(hash)
		for _, tr := range trs {
			out = append(out, tr.URL)
		}
		return out
	}
	want := []string{"http://127.0.0.1:1/announce", "udp://127.0.0.1:2/announce"}
	if got := urls(e); !slices.Equal(got, want) {
		t.Errorf("after adding: %q", got)
	}
	if trs, _ := e.Trackers(hash); trs[1].Tier != 1 {
		t.Errorf("the added tracker is in tier %d", trs[1].Tier)
	}
	// Kept across a restart.
	closeEngine(t, e)
	e2, _ := openEngine(t, &loopbackNet{}, engineOpts{dir: dir})
	if got := urls(e2); !slices.Equal(got, want) {
		t.Errorf("after a restart: %q", got)
	}
}

func TestCleanTiers(t *testing.T) {
	got, err := cleanTiers([][]string{{" http://a/announce ", ""}, {}, {"udp://b:1", "http://a/announce"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || !slices.Equal(got[0], []string{"http://a/announce"}) || !slices.Equal(got[1], []string{"udp://b:1"}) {
		t.Errorf("cleaned = %q", got)
	}
	for _, bad := range []string{"wss://a/announce", "not a url", "http:///no-host", "magnet:?xt=urn:btih:00"} {
		if _, err := cleanTiers([][]string{{bad}}); !errors.Is(err, ErrBadTracker) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}
