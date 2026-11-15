package backup

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/saltglass/umbra/internal/engine"
)

// replaced is what a restore with Replace swaps: Umbra's settings database
// (with SQLite's two side files) and the engine's folder (torrent records,
// good pieces, .torrent files). Everything else in the data folder stays
// where it is: the secret key (the restored passwords need it), the
// downloads folder, earlier database copies in backups/, and any files of
// the app that started Umbra.
var replaced = []string{databaseName, databaseName + "-wal", databaseName + "-shm", "engine"}

// Replaced is what Replace did.
type Replaced struct {
	Restored
	// KeptIn is the folder the data from before was moved into, inside the
	// data folder. Empty when there was nothing to keep (no Umbra there yet).
	KeptIn string
}

// KeptFolderName is the name of the folder Replace keeps the old data in,
// for a restore at t.
func KeptFolderName(t time.Time) string {
	return "before-restore-" + t.Format("2006-01-02-150405")
}

// Replace restores a backup over the Umbra in dataDir (`umbra restore
// --replace`, used by the Mac app). It is all or nothing:
//
//  1. It refuses while an Umbra is running on dataDir.
//  2. It restores the backup into a hidden folder inside dataDir first,
//     with all of Restore's checks (a damaged, cut-short or wrong file, or
//     one from a newer Umbra, is refused). Then accept, if given, looks at
//     that folder (the caller checks the secret key there). Up to here
//     nothing in dataDir has changed.
//  3. It moves the current settings database and engine folder into
//     dataDir/before-restore-<date and time>/, then moves the restored
//     ones into their place. If any move fails, the ones already made are
//     undone, so the old data is back where it was.
//
// The old data is never deleted; the person can remove the kept folder
// once they are happy with the restore.
func Replace(dataDir string, r io.Reader, version string, now time.Time, accept func(restoredDir string) error) (Replaced, error) {
	if err := engine.CheckNotInUse(dataDir); err != nil {
		return Replaced{}, err
	}
	if err := os.MkdirAll(dataDir, 0o750); err != nil {
		return Replaced{}, err
	}
	stamp := KeptFolderName(now)
	stage := filepath.Join(dataDir, "."+stamp+"-restoring")
	if _, err := os.Stat(stage); err == nil {
		return Replaced{}, fmt.Errorf("%s is left from another restore: remove it and try again", stage)
	}
	defer func() { _ = os.RemoveAll(stage) }()
	res, err := Restore(stage, r, version)
	if err != nil {
		return Replaced{}, err
	}
	if accept != nil {
		if err := accept(stage); err != nil {
			return Replaced{}, err
		}
	}

	kept := filepath.Join(dataDir, stamp)
	if _, err := os.Stat(kept); err == nil {
		return Replaced{}, fmt.Errorf("%s already exists: wait a second and try again", kept)
	}
	if err := os.Mkdir(kept, 0o700); err != nil {
		return Replaced{}, err
	}
	// Each move made, so it can be undone.
	type move struct{ from, to string }
	var done []move
	undo := func() {
		for i := len(done) - 1; i >= 0; i-- {
			_ = os.Rename(done[i].to, done[i].from)
		}
	}
	rename := func(from, to string) error {
		if err := os.Rename(from, to); err != nil {
			return err
		}
		done = append(done, move{from, to})
		return nil
	}

	// The old data aside.
	movedAny := false
	for _, name := range replaced {
		from := filepath.Join(dataDir, name)
		if _, err := os.Lstat(from); errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err := rename(from, filepath.Join(kept, name)); err != nil {
			undo()
			_ = os.Remove(kept)
			return Replaced{}, fmt.Errorf("the current data couldn't be moved aside (nothing was changed): %w", err)
		}
		movedAny = true
	}
	// The restored data in.
	for _, name := range []string{databaseName, "engine"} {
		from := filepath.Join(stage, name)
		if _, err := os.Lstat(from); errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err := rename(from, filepath.Join(dataDir, name)); err != nil {
			undo()
			_ = os.Remove(kept)
			return Replaced{}, fmt.Errorf("the restored data couldn't be put in place (the data from before is back): %w", err)
		}
	}
	if !movedAny {
		_ = os.Remove(kept)
		kept = ""
	}
	return Replaced{Restored: res, KeptIn: kept}, nil
}
