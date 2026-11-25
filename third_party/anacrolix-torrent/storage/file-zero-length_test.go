package storage

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	g "github.com/anacrolix/generics"

	"github.com/anacrolix/torrent/metainfo"
)

// Umbra (PATCHES.md, change 9, now upstream's #1248): a piece with an empty
// file inside it is read and written whole. The default file io maps files
// into memory, and an empty file can't be mapped, so in v1.61.0 the piece
// stopped at the empty file: it never checked as good, and the torrent
// never finished.
func TestAPieceWithAnEmptyFileInsideIt(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "T")
	first, last := bytes.Repeat([]byte("a"), 10_000), bytes.Repeat([]byte("b"), 30_000)
	for name, data := range map[string][]byte{"1.bin": first, "2.empty": nil, "3.bin": last} {
		if err := os.MkdirAll(root, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	info := metainfo.Info{PieceLength: 32 << 10}
	if err := info.BuildFromFilePath(root); err != nil {
		t.Fatal(err)
	}
	if len(info.Files) != 3 || info.Files[1].Length != 0 {
		t.Fatalf("files %+v", info.Files)
	}
	cl := NewFileOpts(NewFileClientOpts{ClientBaseDir: dir})
	defer cl.Close()
	ts, err := cl.OpenTorrent(context.Background(), &info, metainfo.HashBytes(info.Pieces))
	if err != nil {
		t.Fatal(err)
	}
	defer ts.Close()

	p := info.Piece(0)
	got, err := io.ReadAll(io.NewSectionReader(ts.Piece(p), 0, p.Length()))
	if err != nil || int64(len(got)) != p.Length() || !bytes.Equal(got, append(first, last[:p.Length()-10_000]...)) {
		t.Fatalf("read %d of %d bytes: %v", len(got), p.Length(), err)
	}

	// Writing it, as a download does, into a folder with nothing yet, goes
	// through the empty file too.
	fresh := t.TempDir()
	cl2 := NewFileOpts(NewFileClientOpts{ClientBaseDir: fresh, UsePartFiles: g.Some(false)}) // as Umbra has it
	defer cl2.Close()
	ts2, err := cl2.OpenTorrent(context.Background(), &info, metainfo.HashBytes(info.Pieces))
	if err != nil {
		t.Fatal(err)
	}
	defer ts2.Close()
	n, err := ts2.Piece(p).WriteAt(got, 0)
	if err != nil || int64(n) != p.Length() {
		t.Fatalf("wrote %d of %d bytes: %v", n, p.Length(), err)
	}
	if err := ts2.Close(); err != nil {
		t.Fatal(err)
	}
	one, _ := os.ReadFile(filepath.Join(fresh, "T", "1.bin"))
	three, _ := os.ReadFile(filepath.Join(fresh, "T", "3.bin"))
	if !bytes.Equal(one, first) || !bytes.Equal(three[:p.Length()-10_000], last[:p.Length()-10_000]) {
		t.Errorf("written: %d bytes of 1.bin, %d of 3.bin", len(one), len(three))
	}
}
