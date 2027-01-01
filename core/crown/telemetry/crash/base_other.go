//go:build !windows && !linux && !darwin

package crash

// moduleBase is unknown on other systems: a core crash there has no frames and no fault_rel_pc, only its kind, panic
// text and build ID.
func moduleBase() (uintptr, bool) { return 0, false }
