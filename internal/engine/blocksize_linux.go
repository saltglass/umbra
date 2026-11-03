package engine

import "syscall"

// blockSize is the size of the blocks a filesystem counts its free space
// in. On Linux that's Frsize; Bsize is only the size it likes to be read
// and written in, and can be far larger: a Mac's folder shared into
// Docker (Colima, virtiofs) says 1 MB against 4 KB blocks, so free space
// showed 256 times too much (17.8 TB on a disk with 71 GB free).
func blockSize(st *syscall.Statfs_t) int64 {
	if st.Frsize > 0 {
		return st.Frsize
	}
	return st.Bsize // a filesystem that leaves Frsize unset
}
