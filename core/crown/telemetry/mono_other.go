//go:build !windows && !linux && !darwin

package telemetry

import "time"

var processStart = time.Now()

// monoNow: without a boot clock, the ms since the process started.
func monoNow() int64 { return time.Since(processStart).Milliseconds() }
