// Package zipstream sends files as a zip while it's made, without writing
// anything to disk, and says its exact size before the first byte (M10:
// "Download files" for a torrent of several files, docs/m10-plan.md).
//
// Files are stored, not compressed: torrents are mostly video and archives,
// which don't shrink, and storing costs the server nothing. Storing is also
// what makes the size knowable up front: it's the files' sizes plus the
// headers Go's archive/zip writes around them, which Size works out the
// same way. The test checks Size against what Write sends, across zip64's
// thresholds; a Go upgrade that changes archive/zip's layout fails it.
package zipstream

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"time"
)

// Entry is one file to put in the zip.
type Entry struct {
	// Name is its name inside the zip, "/"-separated ("Album/01.flac").
	Name string
	// Path is the file on disk.
	Path string
	// Size is what the file must hold: Write stops with an error if it
	// holds anything else, rather than send a zip that doesn't match Size.
	Size     int64
	Modified time.Time
}

// What archive/zip writes (its struct.go), and when it switches to zip64.
const (
	localHeader    = 30 // + name + extra
	centralHeader  = 46 // + name + extra
	dataDescriptor = 16 // after each file's data
	descriptor64   = 24 // instead, for a file over 4 GiB - 1
	timeExtra      = 9  // the modification time, when one is set
	end            = 22
	end64          = 56 + 20 // zip64's end record and its locator
	max32          = math.MaxUint32
	max16          = math.MaxUint16
)

// Size is the exact number of bytes Write sends for these entries.
func Size(entries []Entry) int64 {
	var offset, central int64
	zip64 := false
	for _, e := range entries {
		extra := int64(0)
		if !e.Modified.IsZero() {
			extra = timeExtra
		}
		n := int64(len(e.Name))
		// The central record carries zip64 sizes from 4 GiB - 1 (both
		// sizes: stored, they're the same) and the offset from there too.
		z := int64(0)
		if e.Size >= max32 || offset >= max32 {
			zip64 = true
			z = 4
			if e.Size >= max32 {
				z += 16
			}
			if offset >= max32 {
				z += 8
			}
		}
		central += centralHeader + n + extra + z
		desc := int64(dataDescriptor)
		if e.Size > max32 {
			desc = descriptor64
		}
		offset += localHeader + n + extra + e.Size + desc
	}
	total := offset + central + end
	if zip64 || len(entries) >= max16 || central >= max32 || offset >= max32 {
		total += end64
	}
	return total
}

// ErrChanged is a file that didn't hold the size it was given.
var ErrChanged = errors.New("a file changed while it was being sent")

// Write sends the entries to w as a zip, in order.
func Write(w io.Writer, entries []Entry) error {
	z := zip.NewWriter(w)
	for _, e := range entries {
		if err := add(z, e); err != nil {
			return err
		}
	}
	return z.Close()
}

func add(z *zip.Writer, e Entry) error {
	f, err := os.Open(e.Path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := &zip.FileHeader{Name: e.Name, Method: zip.Store, Modified: e.Modified}
	fw, err := z.CreateHeader(h)
	if err != nil {
		return err
	}
	n, err := io.CopyN(fw, f, e.Size)
	if err != nil {
		if errors.Is(err, io.EOF) {
			return fmt.Errorf("%w: %s is %d bytes, not %d", ErrChanged, e.Name, n, e.Size)
		}
		return err
	}
	// Longer than it was is also a change.
	var one [1]byte
	if k, _ := f.Read(one[:]); k > 0 {
		return fmt.Errorf("%w: %s is longer than %d bytes", ErrChanged, e.Name, e.Size)
	}
	return nil
}
