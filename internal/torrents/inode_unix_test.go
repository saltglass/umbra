//go:build unix

package torrents

import (
	"os"
	"syscall"
	"testing"
)

// inode is a file's number on its disk: the same file has the same one,
// so a file copied or moved to another disk would not.
func inode(t *testing.T, p string) uint64 {
	t.Helper()
	st, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		t.Skip("this system doesn't give file numbers")
	}
	return sys.Ino
}
