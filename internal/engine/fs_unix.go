//go:build unix

package engine

import (
	"os"
	"path/filepath"
	"syscall"
)

// sameFilesystem reports whether a file and a folder are on the same
// filesystem, so the file can be renamed there instead of copied.
// sameFilesystem is a variable so tests can make every move a copy.
var sameFilesystem = func(file, dir string) bool {
	a, err1 := os.Stat(file)
	b, err2 := os.Stat(dir)
	if err1 != nil || err2 != nil {
		return true // let the rename try, and copy if it can't
	}
	sa, ok1 := a.Sys().(*syscall.Stat_t)
	sb, ok2 := b.Sys().(*syscall.Stat_t)
	return !ok1 || !ok2 || sa.Dev == sb.Dev
}

// diskSpace tells which disk folder is on and how much is free there, or
// on the nearest folder above it that exists. A variable so tests can say
// how full a disk is.
var diskSpace = func(folder string) (disk, error) {
	for {
		var st syscall.Statfs_t
		err := syscall.Statfs(folder, &st)
		if err == nil {
			var id uint64
			if fi, err := os.Stat(folder); err == nil {
				if sys, ok := fi.Sys().(*syscall.Stat_t); ok {
					id = uint64(sys.Dev) //nolint:gosec,unconvert // Dev's type differs by OS
				}
			}
			return disk{id: id, free: int64(st.Bavail) * blockSize(&st)}, nil //nolint:gosec // block counts fit
		}
		parent := filepath.Dir(folder)
		if !os.IsNotExist(err) || parent == folder {
			return disk{free: -1}, err
		}
		folder = parent
	}
}
