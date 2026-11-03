//go:build unix

package main

import "syscall"

// Downloads must stay writable by their group (for example on a NAS that
// shares the download folder with a media server or *arr app), so other
// apps can move or delete them. Containers start with a umask of 022, which
// would make them owner-only; 002 keeps group write.
func init() { syscall.Umask(0o002) }
