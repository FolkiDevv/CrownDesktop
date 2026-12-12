package telemetry

import "golang.org/x/sys/windows"

var getTickCount64 = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetTickCount64")

// monoNow is the OS's monotonic clock in ms since boot, sleep included (GetTickCount64): `mono` and `sent_mono`. The
// core runs on 64-bit Windows only, where the result fits the return register.
func monoNow() int64 {
	ms, _, _ := getTickCount64.Call()
	return int64(ms)
}
