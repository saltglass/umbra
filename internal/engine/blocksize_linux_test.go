package engine

import (
	"syscall"
	"testing"
)

// Free space counts in the filesystem's blocks (Frsize), not the size it
// likes to be read in (Bsize). Found in the local test: a Mac folder shared
// into Docker says Bsize 1 MB, Frsize 4 KB, and Umbra showed 17.8 TB free
// on a disk with 71 GB.
func TestFreeSpaceCountsInTheFilesystemsBlocks(t *testing.T) {
	st := syscall.Statfs_t{Bsize: 1 << 20, Frsize: 4096, Bavail: 18_600_000}
	if got, want := int64(st.Bavail)*blockSize(&st), int64(18_600_000*4096); got != want { //nolint:gosec // a made-up count
		t.Fatalf("free space = %d bytes, want %d", got, want)
	}
	st.Frsize = 0 // a filesystem that leaves it unset
	if got := blockSize(&st); got != 1<<20 {
		t.Fatalf("with no Frsize, block size = %d, want Bsize", got)
	}
}
