//go:build !unix

package torrents

import "testing"

// inode is a file's number on its disk (inode_unix_test.go). Windows has
// file numbers too, but reading them needs an open handle; until Umbra's
// tests run on Windows (umbra-desktop M3), tests that compare them skip.
func inode(t *testing.T, _ string) uint64 {
	t.Helper()
	t.Skip("file numbers are only compared on Unix for now")
	return 0
}
