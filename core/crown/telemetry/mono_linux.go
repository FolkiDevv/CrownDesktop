package telemetry

import "golang.org/x/sys/unix"

// monoNow is the OS's monotonic clock in ms since boot, suspend included (CLOCK_BOOTTIME): `mono` and `sent_mono`.
func monoNow() int64 {
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_BOOTTIME, &ts); err != nil {
		return 0
	}
	return ts.Nano() / 1e6
}
