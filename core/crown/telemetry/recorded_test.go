package telemetry

import (
	"encoding/json"
	"os"
	"testing"
	"time"

	"ThroneCore/crown/telemetry/crash"
)

// A crash of the client and one of the core (#99) go into the queue as CrashEvent of the contract 1.3.0, each
// once however often it is reported.
func TestRecordedCrashesAreCrashEventsQueuedOnce(t *testing.T) {
	schemas := loadSchemas(t)
	tm, _ := testTelemetry(true)
	reconcile(tm, own1)

	record, err := os.ReadFile("crash/testdata/native_record.windows.json")
	if err != nil {
		t.Fatal(err)
	}
	native, err := crash.FromNativeRecord(record)
	if err != nil {
		t.Fatal(err)
	}
	tail, err := os.ReadFile("crash/testdata/windows_nil.stderr")
	if err != nil {
		t.Fatal(err)
	}
	core, ok := crash.FromCoreStderr(tail, 2, time.Minute)
	if !ok {
		t.Fatal("no crash")
	}
	for _, c := range []crash.Crash{native, core} {
		c.Fields.VC, c.Fields.Core = VersionCode("1.0.0-pre.3"), "1.0.0-pre.3"
		for range 2 {
			if _, err := tm.EmitRecorded(c.ID, c.Process, "crash", c.Fields, time.Time{}); err != nil {
				t.Fatal(err)
			}
		}
	}
	pending := tm.Pending(10, 1<<20)
	if len(pending) != 2 || pending[0].ID != native.ID || pending[1].ID != core.ID {
		t.Fatalf("%+v", pending)
	}
	for _, e := range pending {
		var body any
		if err := json.Unmarshal(e.Body, &body); err != nil {
			t.Fatal(err)
		}
		if failures := check(schemas, "CrashEvent", body); len(failures) > 0 {
			t.Fatalf("%s: %v", e.Body, failures)
		}
	}
}

func TestARecordedEventNeedsItsIDAndProcess(t *testing.T) {
	tm, _ := testTelemetry(true)
	reconcile(tm, own1)
	for _, bad := range [][2]string{{"", ProcessCore}, {"NOT-HEX-0000000000000000000000000", ProcessCore}, {NewID(), "bg"}} {
		if queued, err := tm.EmitRecorded(bad[0], bad[1], "crash", map[string]any{}, time.Time{}); queued || err == nil {
			t.Fatal(bad, queued, err)
		}
	}
	if tm.Status().PendingEvents != 0 {
		t.Fatal(tm.Status())
	}
}
