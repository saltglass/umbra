package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A torrent removed with its files lets go of them: nothing in the process
// still has one open or mapped. anacrolix kept every file a torrent had read
// mapped until the process exited (the patch's change 10), so a deleted file
// kept its disk space; on a network share it became a hidden .nfs file.
// Linux only: it reads /proc/self (Intel CI runs it).
func TestARemovedTorrentLetsGoOfItsDeletedFiles(t *testing.T) {
	c := makeContent(t, "Held.2021", contentOpts{})
	e, _ := openEngine(t, &loopbackNet{}, engineOpts{})
	hash, err := e.Add(AddRequest{Torrent: c.torrent, Category: cat, SavePath: c.parent})
	if err != nil {
		t.Fatal(err)
	}
	// Checking it reads (maps) every file. Without the change, they stay
	// mapped through the removal ("mapped: …/movie.mkv (deleted)").
	waitFor(t, e, hash, "checked and seeding", 20*time.Second, func(s Status) bool { return s.Progress >= 1 })

	if err := e.Remove([]string{hash}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(c.root); !os.IsNotExist(err) {
		t.Fatalf("its folder is still there: %v", err)
	}
	if held := holding(t, c.root); len(held) > 0 {
		t.Errorf("deleted files still held open:\n%s", strings.Join(held, "\n"))
	}
}

// holding lists the files under root this process has open or mapped.
func holding(t *testing.T, root string) []string {
	t.Helper()
	var held []string
	fds, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Fatal(err)
	}
	for _, fd := range fds {
		if to, err := os.Readlink(filepath.Join("/proc/self/fd", fd.Name())); err == nil && strings.HasPrefix(to, root) {
			held = append(held, "open: "+to)
		}
	}
	maps, err := os.ReadFile("/proc/self/maps")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(maps), "\n") {
		if i := strings.Index(line, root); i >= 0 {
			held = append(held, "mapped: "+line[i:])
		}
	}
	return held
}
