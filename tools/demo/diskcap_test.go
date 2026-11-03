package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// A file's length isn't what it takes on disk: Umbra's half-downloaded
// files can be sparse, and the cap counts only what's really used.
func TestDiskUsedCountsSpaceNotLength(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "written"), make([]byte, 1<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, "sparse"))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(1 << 30); err != nil { // 1 GB long, nothing written
		t.Fatal(err)
	}
	_ = f.Close()

	used := diskUsed(dir)
	if used < 1<<20 {
		t.Fatalf("the written megabyte isn't counted: %d bytes", used)
	}
	if runtime.GOOS != "windows" && used > 64<<20 {
		t.Fatalf("the sparse file counts at its length: %d bytes", used)
	}
}
