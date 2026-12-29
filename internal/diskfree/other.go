//go:build !(linux || darwin || freebsd || openbsd || dragonfly)

package diskfree

// Bytes is unknown on this platform: callers skip their check.
func Bytes(string) (uint64, bool) { return 0, false }
