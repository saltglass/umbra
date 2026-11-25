//go:build !wasm

package storage

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// Umbra (PATCHES.md, change 10, now upstream's #1062): closing a torrent's
// file storage lets go of the files its io mapped. In v1.61.0 they stayed
// mapped and open for the life of the process, so a removed torrent's
// deleted files kept their disk space (on a network share, a hidden .nfs
// file) until it exited. Upstream's Close waits for a read still under way
// on a file, and a read after Close fails; Umbra reads finished files from
// disk itself, not through the torrent's storage.
func TestClosingATorrentLetsGoOfItsFiles(t *testing.T) {
	dir := t.TempDir()
	fio := &mmapFileIo{}
	fts := &fileTorrentImpl{io: fio}

	written := filepath.Join(dir, "film.mkv")
	w, err := fio.openForWrite(written, 4)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.WriteAt([]byte("data"), 0); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	read := filepath.Join(dir, "other.mkv")
	if err := os.WriteFile(read, []byte("more"), 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := fio.openForRead(read)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	held := map[string]*fileMmap{written: fio.paths[written], read: fio.paths[read]}
	for name, m := range held {
		if m == nil {
			t.Fatalf("%s not mapped", name)
		}
		// Every handle is closed, but the io keeps the file mapped and open.
		if _, err := m.f.Stat(); err != nil {
			t.Fatalf("%s closed too soon: %v", name, err)
		}
	}

	if err := fts.Close(); err != nil {
		t.Fatal(err)
	}
	for name, m := range held {
		if _, err := m.f.Stat(); !errors.Is(err, os.ErrClosed) {
			t.Errorf("%s still open after Close: %v", name, err)
		}
	}
	if len(fio.paths) != 0 {
		t.Errorf("still listed: %d", len(fio.paths))
	}
}
