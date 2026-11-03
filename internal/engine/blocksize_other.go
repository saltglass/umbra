//go:build unix && !linux

package engine

import "syscall"

// blockSize is the size of the blocks a filesystem counts its free space
// in. On macOS and the BSDs that's Bsize (Linux differs: blocksize_linux.go).
func blockSize(st *syscall.Statfs_t) int64 {
	return int64(st.Bsize) //nolint:unconvert // Bsize's type differs by OS
}
