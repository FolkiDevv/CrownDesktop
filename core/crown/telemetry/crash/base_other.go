//go:build !windows && !linux

package crash

// moduleBase is unknown on macOS without cgo (dyld's image list): a core crash there has no frames and no
// fault_rel_pc, only its kind, panic text and build ID.
func moduleBase() (uintptr, bool) { return 0, false }
