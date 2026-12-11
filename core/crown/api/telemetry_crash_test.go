package api

import (
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"strings"
	"testing"

	"ThroneCore/crown/telemetry"
	"ThroneCore/crown/telemetry/crash"
)

const crashRecord = `{"v":1,"id":"3f2a1b4c-5d6e-4f70-8a9b-0c1d2e3f4a5b","t":%d,"uptime_s":3600,"vn":"1.0.0-pre.2",
	"win_exception":"0xC0000005","frames":[{"module":"Crown.exe","rel_pc":"0x4d5e6f"}],"message":"dropped"}`

// useCrashTelemetry gives the handler a telemetry with the backend's address, on with an own subscription unless off.
func useCrashTelemetry(t *testing.T, on bool) *telemetry.Telemetry {
	t.Helper()
	values, err := telemetry.ParseBuildValues("https://t.example.org", "example.org", "")
	if err != nil {
		t.Fatal(err)
	}
	tm := telemetry.New(telemetry.ParseConfig(values.URL, values.Domains, values.Keys))
	url := "https://foreign.net/BBBB2222"
	if on {
		url = "https://example.org/AAAA1111"
	}
	tm.SetDevice([]telemetry.Subscription{{URL: url, HWID: "TESTHWID00000001"}}, telemetry.Device{AppVersion: "1.0.0-pre.3"})
	old := crashTelemetry
	crashTelemetry = func() *telemetry.Telemetry { return tm }
	t.Cleanup(func() { crashTelemetry = old })
	return tm
}

func reportCrash(t *testing.T, request *TelemetryReportCrashRequest) (string, error) {
	t.Helper()
	response := &TelemetryReportCrashResponse{}
	err := call(t, "CrownTelemetryReportCrash", request, response)
	return response.EventId, err
}

func queuedBodies(tm *telemetry.Telemetry) []map[string]any {
	var out []map[string]any
	for _, e := range tm.Pending(100, 1<<20) {
		var body map[string]any
		_ = json.Unmarshal(e.Body, &body)
		out = append(out, body)
	}
	return out
}

// The client's record becomes a crash event in the queue; the same record reported again (after a restart) is not
// queued twice.
func TestAReportedCrashIsQueuedOnce(t *testing.T) {
	tm := useCrashTelemetry(t, true)
	record := []byte(strings.Replace(crashRecord, "%d", "32503680000000", 1)) // after the switch-on
	id, err := reportCrash(t, &TelemetryReportCrashRequest{Source: "native_record", Payload: record})
	if err != nil || !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(id) {
		t.Fatal(id, err)
	}
	again, err := reportCrash(t, &TelemetryReportCrashRequest{Source: "native_record", Payload: record})
	if err != nil || again != "" {
		t.Fatal(again, err)
	}
	bodies := queuedBodies(tm)
	if len(bodies) != 1 {
		t.Fatalf("%d events queued", len(bodies))
	}
	e := bodies[0]
	if e["id"] != id || e["type"] != "crash" || e["kind"] != "native" || e["process"] != "ui" || e["exit_process"] != "ui" ||
		e["win_exception"] != "0xC0000005" || e["core"] != "1.0.0-pre.2" || e["vc"] != float64(10000002) || e["message"] != nil {
		t.Fatalf("%v", e)
	}

	// The core's panic: process core, the running version.
	tail, err := os.ReadFile("testdata/core_panic.stderr")
	if err != nil {
		t.Fatal(err)
	}
	core := &TelemetryReportCrashRequest{Source: "core_stderr", Payload: tail, ExitCode: 2, UptimeS: 321}
	coreID, err := reportCrash(t, core)
	if err != nil || coreID == "" || coreID == id {
		t.Fatal(coreID, err)
	}
	if again, err := reportCrash(t, core); err != nil || again != "" {
		t.Fatal(again, err)
	}
	bodies = queuedBodies(tm)
	if len(bodies) != 2 {
		t.Fatalf("%d events queued", len(bodies))
	}
	e = bodies[1]
	if e["id"] != coreID || e["kind"] != "go_panic" || e["process"] != "core" || e["exit_process"] != "core" ||
		e["core"] != "1.0.0-pre.3" || e["vc"] != float64(10000003) || e["uptime_s"] != float64(321) ||
		e["panic"] != "runtime error: invalid memory address or nil pointer dereference" {
		t.Fatalf("%v", e)
	}
}

// Telemetry off: success without an event, the client deletes the record. A stderr without a crash is no event; a
// broken record and an unknown source are errors.
func TestACrashWithTelemetryOffOrWithoutACrashIsNoEvent(t *testing.T) {
	record := []byte(strings.Replace(crashRecord, "%d", "32503680000000", 1))
	tm := useCrashTelemetry(t, false)
	if id, err := reportCrash(t, &TelemetryReportCrashRequest{Source: "native_record", Payload: record}); err != nil || id != "" {
		t.Fatal(id, err)
	}
	if tm.Status().PendingEvents != 0 {
		t.Fatal(tm.Status())
	}

	tm = useCrashTelemetry(t, true)
	if id, err := reportCrash(t, &TelemetryReportCrashRequest{Source: "core_stderr", Payload: []byte("exit status 1\n")}); err != nil || id != "" {
		t.Fatal(id, err)
	}
	// A crash from before the switch-on is not queued.
	early := []byte(strings.Replace(crashRecord, "%d", "1000", 1))
	if id, err := reportCrash(t, &TelemetryReportCrashRequest{Source: "native_record", Payload: early}); err != nil || id != "" {
		t.Fatal(id, err)
	}
	if _, err := reportCrash(t, &TelemetryReportCrashRequest{Source: "native_record", Payload: []byte(`{"v":2}`)}); !errors.Is(err, crash.ErrBadRecord) {
		t.Fatal(err)
	}
	if _, err := reportCrash(t, &TelemetryReportCrashRequest{Source: "tombstone"}); !errors.Is(err, errBadCrashSource) {
		t.Fatal(err)
	}
	if tm.Status().PendingEvents != 0 {
		t.Fatal(tm.Status())
	}
}
