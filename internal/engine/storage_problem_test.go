package engine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// The error a torrent shows when its files can't be written names the
// folder and the cause in plain words, not the raw error anacrolix gives.
func TestStorageProblemSaysWhyInPlainWords(t *testing.T) {
	dir := t.TempDir()
	// What anacrolix reported for a read-only folder in the demo.
	raw := &fs.PathError{Op: "chmod", Path: filepath.Join(dir, "x.mkv"), Err: syscall.ENOENT}

	t.Run("a missing folder", func(t *testing.T) {
		missing := filepath.Join(dir, "gone")
		got := storageProblem(raw, missing)
		if got != missing+" doesn't exist. Create it (or, in Docker, mount it), then resume the torrent." {
			t.Fatalf("got %q", got)
		}
	})

	t.Run("a full disk", func(t *testing.T) {
		got := storageProblem(fmt.Errorf("write: %w", syscall.ENOSPC), dir)
		if got != "The disk holding "+dir+" is full. Free some space, then resume the torrent." {
			t.Fatalf("got %q", got)
		}
	})

	t.Run("a file where the folder should be", func(t *testing.T) {
		file := filepath.Join(dir, "a-file")
		if err := os.WriteFile(file, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if got := storageProblem(raw, file); !strings.HasPrefix(got, file+" isn't a folder.") {
			t.Fatalf("got %q", got)
		}
	})

	t.Run("a folder Umbra may not write in", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root can write in a read-only folder")
		}
		ro := filepath.Join(dir, "read-only")
		if err := os.Mkdir(ro, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(ro, 0o700) }) //nolint:gosec // a test folder, made writable again so it can be removed
		got := storageProblem(raw, ro)
		if got != "Umbra can't write to "+ro+". Check the folder's permissions for the user Umbra runs as, then resume the torrent." {
			t.Fatalf("got %q", got)
		}
		if strings.Contains(got, "chmod") {
			t.Fatalf("the raw error leaked into %q", got)
		}
	})

	t.Run("a folder that looks fine keeps the reported error", func(t *testing.T) {
		got := storageProblem(errors.New("something odd"), dir)
		if got != "its files can't be written: something odd" {
			t.Fatalf("got %q", got)
		}
	})
}
