package telemetry

import "golang.org/x/sys/unix"

// monoNow is the OS's monotonic clock in ms since boot, sleep included (CLOCK_MONOTONIC on macOS): `mono` and
// `sent_mono`.
func monoNow() int64 {
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_MONOTONIC, &ts); err != nil {
		return 0
	}
	return ts.Nano() / 1e6
}
