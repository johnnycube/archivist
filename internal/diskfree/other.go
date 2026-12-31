//go:build !(linux || darwin || freebsd || dragonfly)

package diskfree

// Bytes is unknown on this platform: callers skip their check. (OpenBSD is
// here too: its Statfs_t names the fields differently, and the unix variant
// never compiled there.)
func Bytes(string) (uint64, bool) { return 0, false }
