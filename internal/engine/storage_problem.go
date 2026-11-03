package engine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"syscall"
)

// storageProblem says, in words for the person, why a torrent's files in
// folder can't be written. The error anacrolix reports is often a step
// removed from the cause (a folder Umbra may not write in shows up as
// "chmod …: no such file or directory"), so the folder itself is looked at
// to find the cause. Each answer ends with what to do; resuming the
// torrent clears the error and tries again.
func storageProblem(err error, folder string) string {
	if errors.Is(err, syscall.ENOSPC) {
		return fmt.Sprintf("The disk holding %s is full. Free some space, then resume the torrent.", folder)
	}
	st, statErr := os.Stat(folder)
	switch {
	case errors.Is(statErr, fs.ErrNotExist):
		return fmt.Sprintf("%s doesn't exist. Create it (or, in Docker, mount it), then resume the torrent.", folder)
	case statErr == nil && !st.IsDir():
		return fmt.Sprintf("%s isn't a folder. Move the torrent to a folder, or resume it once %s is one.", folder, folder)
	}
	if statErr != nil || !canWriteIn(folder) {
		return fmt.Sprintf("Umbra can't write to %s. Check the folder's permissions for the user Umbra runs as, then resume the torrent.", folder)
	}
	// The folder looks fine: say what was reported.
	return "its files can't be written: " + err.Error()
}

// canWriteIn reports whether a new file can be made in folder.
func canWriteIn(folder string) bool {
	f, err := os.CreateTemp(folder, ".umbra-write-test-*")
	if err != nil {
		return false
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return true
}
