package telemetry

// ResetForTest starts the process's telemetry over with the build values rawURL and domains (as CROWN_TELEMETRY_URL
// and CROWN_TELEMETRY_DOMAINS give them; "" for a build without telemetry): an empty queue, the switch off, no device,
// the state not restored yet. It is for the tests of other packages, which cannot link build values; a bad value
// panics. Std stays the same object, so a server that runs meanwhile sees the new state.
func ResetForTest(rawURL, domains string) {
	values, err := ParseBuildValues(rawURL, domains, "")
	if err != nil {
		panic(err)
	}
	std.access.Lock()
	defer std.access.Unlock()
	std.config = ParseConfig(values.URL, values.Domains, values.Keys)
	std.device, std.sw, std.queue, std.restoreClosed, std.deviceSet = Device{}, switchState{}, queue{}, false, false
	std.bumpLocked()
}
