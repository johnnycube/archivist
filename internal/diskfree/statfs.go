//go:build linux || darwin || freebsd || openbsd || dragonfly

// Package diskfree reports the free space of a filesystem, where the
// platform can tell.
package diskfree

import "golang.org/x/sys/unix"

// Bytes reports the space available to unprivileged writers on the
// filesystem holding dir; ok is false when it cannot be told.
func Bytes(dir string) (uint64, bool) {
	var st unix.Statfs_t
	if err := unix.Statfs(dir, &st); err != nil {
		return 0, false
	}
	if st.Bsize <= 0 {
		return 0, false
	}
	return uint64(st.Bavail) * uint64(st.Bsize), true
}
