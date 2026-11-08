//go:build !wasm

package storage

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// Umbra (PATCHES.md, change 10): closing a torrent's file storage lets go of
// the files its io mapped. They used to stay mapped and open for the life of
// the process, so a removed torrent's deleted files kept their disk space
// (on a network share, a hidden .nfs file) until it exited.
func TestClosingATorrentLetsGoOfItsFiles(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "film.mkv")
	fio := &mmapFileIo{}
	fts := &fileTorrentImpl{io: fio}

	w, err := fio.openForWrite(name, 4)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.WriteAt([]byte("data"), 0); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	held := fio.paths[name]
	if held == nil {
		t.Fatal("not mapped")
	}
	// Every handle is closed, but the io keeps the file mapped and open.
	if _, err := held.f.Stat(); err != nil {
		t.Fatalf("closed too soon: %v", err)
	}

	// A handle still reading when the torrent closes keeps it until it's done.
	other := filepath.Join(dir, "other.mkv")
	if err := os.WriteFile(other, []byte("more"), 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := fio.openForRead(other)
	if err != nil {
		t.Fatal(err)
	}
	reading := fio.paths[other]

	if err := fts.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := held.f.Stat(); !errors.Is(err, os.ErrClosed) {
		t.Errorf("film.mkv still open after Close: %v", err)
	}
	if len(fio.paths) != 0 {
		t.Errorf("still listed: %d", len(fio.paths))
	}
	buf := make([]byte, 4)
	if n, err := r.Read(buf); n != 4 || (err != nil && !errors.Is(err, io.EOF)) {
		t.Errorf("the open handle couldn't read: %q %v", buf, err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := reading.f.Stat(); !errors.Is(err, os.ErrClosed) {
		t.Errorf("other.mkv still open after its last handle: %v", err)
	}
}
