package engine

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// The .torrent files are read for a backup after the engine's lock is let
// go, so a torrent can be removed while a backup is made. It must then be
// left out of the backup altogether: a record with its details but no
// .torrent file would restore as a torrent that can't run.
func TestATorrentRemovedDuringABackupIsLeftOutOfIt(t *testing.T) {
	a := makeContent(t, "Kept.2020", contentOpts{})
	b := makeContent(t, "Removed.2020", contentOpts{})
	e, _ := openEngine(t, &loopbackNet{}, engineOpts{})
	for _, c := range []*content{a, b} {
		hash, err := e.Add(AddRequest{Torrent: c.torrent, Category: cat, SavePath: c.parent})
		if err != nil {
			t.Fatal(err)
		}
		waitFor(t, e, hash, "being finished", 20*time.Second, func(s Status) bool { return s.Progress >= 1 })
	}

	files := map[string][]byte{}
	removed := ""
	err := e.Backup(func(name string, data []byte) error {
		// After the first .torrent file, remove whichever torrent it wasn't.
		if removed == "" && strings.HasPrefix(name, backupTorrents) {
			removed = b.hash
			if strings.Contains(name, b.hash) {
				removed = a.hash
			}
			if err := e.Remove([]string{removed}, false); err != nil {
				t.Fatal(err)
			}
		}
		files[name] = data
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if removed == "" {
		t.Fatal("the backup had no .torrent files")
	}
	kept := a.hash
	if removed == a.hash {
		kept = b.hash
	}

	var recs []record
	if err := json.Unmarshal(files[BackupRecords], &recs); err != nil {
		t.Fatal(err)
	}
	if len(recs) != 1 || recs[0].Hash != kept {
		t.Errorf("records: %d, want only %s", len(recs), kept)
	}
	var pieces map[string]string
	if err := json.Unmarshal(files[BackupPieces], &pieces); err != nil {
		t.Fatal(err)
	}
	if _, ok := pieces[removed]; ok {
		t.Error("the removed torrent's pieces are in the backup")
	}
	if _, ok := files[backupTorrents+kept+".torrent"]; !ok {
		t.Error("the kept torrent's .torrent file isn't in the backup")
	}
	if _, ok := files[backupTorrents+removed+".torrent"]; ok {
		t.Error("the removed torrent's .torrent file is in the backup")
	}
}
