package zipstream

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

var when = time.Date(2026, 11, 9, 10, 30, 0, 0, time.UTC)

func file(t *testing.T, dir, name string, data []byte) Entry {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return Entry{Name: name, Path: p, Size: int64(len(data)), Modified: when}
}

// sparse is a file of size bytes that takes no room on disk.
func sparse(t *testing.T, dir, name string, size int64) Entry {
	t.Helper()
	p := filepath.Join(dir, name)
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(size); err != nil {
		t.Fatal(err)
	}
	f.Close()
	return Entry{Name: name, Path: p, Size: size, Modified: when}
}

type counter struct{ n int64 }

func (c *counter) Write(p []byte) (int, error) { c.n += int64(len(p)); return len(p), nil }

// The size worked out first is the size sent, and the zip opens with every
// file as it was: small, empty, nested, unicode, no time.
func TestTheSizeIsKnownBeforeAndTheZipOpens(t *testing.T) {
	dir := t.TempDir()
	entries := []Entry{
		file(t, dir, "Album/01 Intro.flac", bytes.Repeat([]byte("la"), 50_000)),
		file(t, dir, "Album/empty.nfo", nil),
		file(t, dir, "Album/Scans/Côté face – 表紙.jpg", []byte("a picture")),
	}
	noTime := file(t, dir, "Album/notes.txt", []byte("no time"))
	noTime.Modified = time.Time{}
	entries = append(entries, noTime)

	var buf bytes.Buffer
	if err := Write(&buf, entries); err != nil {
		t.Fatal(err)
	}
	if got, want := int64(buf.Len()), Size(entries); got != want {
		t.Fatalf("sent %d bytes, said %d", got, want)
	}
	r, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	if len(r.File) != len(entries) {
		t.Fatalf("%d files", len(r.File))
	}
	for i, f := range r.File {
		want, _ := os.ReadFile(entries[i].Path)
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		got, _ := io.ReadAll(rc)
		rc.Close()
		if f.Name != entries[i].Name || !bytes.Equal(got, want) || f.Method != zip.Store {
			t.Errorf("%s: %d bytes, method %d", f.Name, len(got), f.Method)
		}
	}
	if !r.File[0].Modified.Equal(when) {
		t.Errorf("time: %v", r.File[0].Modified)
	}
	if Size(nil) != 22 {
		t.Errorf("an empty zip: %d", Size(nil))
	}
}

// Across zip64's thresholds: a file of exactly 4 GiB - 1 (zip64 in the
// directory, not after the data), one over it, and a file that starts past
// 4 GiB. Sparse files, so nothing real is written to disk.
func TestTheSizeIsRightPastFourGigabytes(t *testing.T) {
	if testing.Short() {
		t.Skip("reads 8 GB of (sparse) files")
	}
	// The self-hosted Forgejo runner (about 1.5 slow cores) took four
	// minutes over this; .forgejo/workflows/ci.yml sets this variable so
	// it skips there. GitHub's faster runner still runs it on every push.
	if os.Getenv("UMBRA_SKIP_SLOW_TESTS") != "" {
		t.Skip("reads 8 GB of (sparse) files; UMBRA_SKIP_SLOW_TESTS is set (a slow runner)")
	}
	dir := t.TempDir()
	cases := map[string][]Entry{
		"exactly 4 GiB - 1": {sparse(t, dir, "edge.bin", math.MaxUint32)},
		"over 4 GiB, then another": {
			sparse(t, dir, "big.bin", math.MaxUint32+10),
			file(t, dir, "after.txt", []byte("starts past 4 GiB")),
		},
	}
	for name, entries := range cases {
		var c counter
		if err := Write(&c, entries); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if want := Size(entries); c.n != want {
			t.Errorf("%s: sent %d bytes, said %d (off by %d)", name, c.n, want, c.n-want)
		}
	}
}

// A file that isn't the size it was given stops the zip with an error.
func TestAChangedFileStopsTheZip(t *testing.T) {
	dir := t.TempDir()
	e := file(t, dir, "a.bin", []byte("12345"))
	for _, size := range []int64{4, 6} {
		e.Size = size
		if err := Write(io.Discard, []Entry{e}); !errors.Is(err, ErrChanged) {
			t.Errorf("given %d: %v", size, err)
		}
	}
}
