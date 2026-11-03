//go:build !unix

package engine

import "errors"

// sameFilesystem can't tell on this system; renameOrCopy copies when the
// rename fails.
var sameFilesystem = func(string, string) bool { return true }

// diskSpace can't tell on this system, so no disk holds a download back.
var diskSpace = func(string) (disk, error) { return disk{free: -1}, errNoDiskSpace }

var errNoDiskSpace = errors.New("free space isn't known on this system")
