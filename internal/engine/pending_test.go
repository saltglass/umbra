package engine

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// listed says whether List shows the torrent.
func listed(e *Engine, hash string) bool {
	for _, s := range e.List() {
		if s.Hash == hash {
			return true
		}
	}
	return false
}

// A magnet added to wait fetches its details and stops there: unlisted,
// nothing downloaded. Confirmed with a folder and a skipped file, it
// downloads the rest into that folder, without ever leaving the client.
func TestAWaitingMagnetFetchesItsDetailsThenWaits(t *testing.T) {
	// Subtitles big enough to have pieces of their own (a skipped file's
	// pieces shared with a wanted one are downloaded anyway).
	c := makeContent(t, "Waiting.Magnet.2020", contentOpts{small: 200 << 10})
	s := startSeeder(t, seederOpts{}, c)
	// One download slot, taken by another torrent: the waiting magnet
	// mustn't need one.
	e, _ := openEngine(t, &loopbackNet{}, engineOpts{cfg: func(c *Config) { c.MaxActiveDownloads = 1 }})
	other := makeContent(t, "Takes.The.Slot.2020", contentOpts{})
	ho, err := e.Add(AddRequest{Torrent: other.torrent, Category: cat})
	if err != nil {
		t.Fatal(err)
	}
	loaded := func() any {
		e.mu.Lock()
		defer e.mu.Unlock()
		return e.ents[strings.ToLower(c.hash)].loaded()
	}

	hash, err := e.Add(AddRequest{Magnet: c.magnet(), WaitForFiles: true})
	if err != nil {
		t.Fatal(err)
	}
	// It runs to fetch its details though the one slot is taken.
	eventually(t, "it to fetch its details", func() bool { return isRunning(e, hash) })
	if listed(e, hash) {
		t.Error("a waiting magnet is listed")
	}
	feed(t, e, hash, s)
	var layout Layout
	eventually(t, "the details", func() bool {
		_, layout, _ = e.Pending(hash)
		return len(layout.Files) == 3
	})
	handle := loaded()
	time.Sleep(time.Second) // time enough to download the lot, if it were asked to
	st, _, err := e.Pending(hash)
	if err != nil || st.Have != 0 || st.Downloaded != 0 {
		t.Errorf("while waiting: have %d, downloaded %d, %v", st.Have, st.Downloaded, err)
	}
	if listed(e, hash) {
		t.Error("listed once the details came")
	}

	// Add, skipping the subtitles, into a folder of its own.
	prios := make([]Priority, len(layout.Files))
	skip := -1
	for i, f := range layout.Files {
		if strings.HasSuffix(f.Name, "en.srt") {
			prios[i], skip = PrioritySkip, i
		}
	}
	folder := t.TempDir()
	if err := e.Confirm(hash, ConfirmRequest{Category: cat, Tags: []string{"chosen"}, SavePath: folder, Priorities: prios}); err != nil {
		t.Fatal(err)
	}
	if !listed(e, hash) {
		t.Fatal("not listed once confirmed")
	}
	if got := loaded(); got != handle {
		t.Error("confirming dropped the torrent and added it again")
	}
	// Added now, it queues like any download: the one slot is taken.
	if st := status(t, e, hash); st.State != StateQueued {
		t.Errorf("after confirming, with the slot taken: %s", st.State)
	}
	if err := e.Stop([]string{ho}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "it to take the slot", func() bool { return isRunning(e, hash) })
	feed(t, e, hash, s)
	done := waitFor(t, e, hash, "the chosen files", 30*time.Second, func(s Status) bool { return s.Progress >= 1 })
	if done.Category != cat || len(done.Tags) != 1 || done.SavePath != folder {
		t.Errorf("after confirming: %+v", done)
	}
	if b, err := os.ReadFile(filepath.Join(folder, c.name, "movie.mkv")); err != nil || len(b) != len(c.files["movie.mkv"]) {
		t.Errorf("the movie in the chosen folder: %d bytes, %v", len(b), err)
	}
	files, _ := e.Files(hash)
	if skip < 0 || files[skip].Priority != PrioritySkip || files[skip].Have == files[skip].Size {
		t.Errorf("the skipped file: %+v", files)
	}
	if _, _, err := e.Pending(hash); !errors.Is(err, ErrNotPending) {
		t.Errorf("still pending after confirming: %v", err)
	}
}

// "Add now": adding the same magnet again while it waits confirms it, even
// before its details arrive; then it downloads everything.
func TestAddNowConfirmsAWaitingMagnet(t *testing.T) {
	c := makeContent(t, "Add.Now.2020", contentOpts{})
	s := startSeeder(t, seederOpts{}, c)
	e, _ := openEngine(t, &loopbackNet{}, engineOpts{})
	hash, err := e.Add(AddRequest{Magnet: c.magnet(), WaitForFiles: true})
	if err != nil {
		t.Fatal(err)
	}
	if again, err := e.Add(AddRequest{Magnet: c.magnet(), WaitForFiles: true}); !errors.Is(err, ErrAlreadyAdded) || again != hash {
		t.Errorf("waiting on it twice: %s, %v", again, err)
	}
	if got, err := e.Add(AddRequest{Magnet: c.magnet(), Category: cat}); err != nil || got != hash {
		t.Fatalf("add now: %s, %v", got, err)
	}
	if !listed(e, hash) {
		t.Fatal("not listed after Add now")
	}
	feed(t, e, hash, s)
	waitFor(t, e, hash, "the download", 30*time.Second, func(s Status) bool { return s.Progress >= 1 })
}

// Closing the dialog drops the waiting magnet; CancelPending never removes
// a torrent that was really added.
func TestCancellingAWaitingMagnet(t *testing.T) {
	e, _ := openEngine(t, &loopbackNet{}, engineOpts{})
	waiting := makeContent(t, "Cancelled.2020", contentOpts{})
	added := makeContent(t, "Really.Added.2020", contentOpts{})
	hw, err := e.Add(AddRequest{Magnet: waiting.magnet(), WaitForFiles: true})
	if err != nil {
		t.Fatal(err)
	}
	ha, err := e.Add(AddRequest{Torrent: added.torrent, Category: cat, Stopped: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.CancelPending(hw); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.Pending(hw); !errors.Is(err, ErrNotPending) {
		t.Errorf("still waiting after cancelling: %v", err)
	}
	if err := e.CancelPending(ha); !errors.Is(err, ErrNotPending) || !listed(e, ha) {
		t.Errorf("cancelling a real torrent: %v, still listed %v", err, listed(e, ha))
	}
	if _, err := e.Add(AddRequest{Torrent: added.torrent, WaitForFiles: true}); err == nil {
		t.Error("a .torrent file was allowed to wait")
	}
}

// Nobody waits for a magnet across a restart, or for more than an hour.
func TestWaitingMagnetsAreForgotten(t *testing.T) {
	dir := t.TempDir()
	e, _ := openEngine(t, &loopbackNet{}, engineOpts{dir: dir})
	a := makeContent(t, "Restart.Forgets.2020", contentOpts{})
	b := makeContent(t, "Hour.Passes.2020", contentOpts{})
	ha, _ := e.Add(AddRequest{Magnet: a.magnet(), WaitForFiles: true})
	hb, _ := e.Add(AddRequest{Magnet: b.magnet(), WaitForFiles: true})

	e.mu.Lock()
	e.ents[hb].rec.Added = time.Now().Add(-pendingFor - time.Minute)
	e.mu.Unlock()
	eventually(t, "the old one to be dropped", func() bool { _, _, err := e.Pending(hb); return errors.Is(err, ErrNotPending) })
	if _, _, err := e.Pending(ha); err != nil {
		t.Errorf("the new one was dropped too: %v", err)
	}

	closeEngine(t, e)
	e2, _ := openEngine(t, &loopbackNet{}, engineOpts{dir: dir})
	if _, _, err := e2.Pending(ha); !errors.Is(err, ErrNotPending) {
		t.Errorf("waiting across a restart: %v", err)
	}
	if _, err := e2.Add(AddRequest{Magnet: a.magnet(), WaitForFiles: true}); err != nil {
		t.Errorf("waiting on it again after the restart: %v", err)
	}
}
