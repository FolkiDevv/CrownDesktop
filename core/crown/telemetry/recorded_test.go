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

// A lost acknowledgement can leave an earlier raw-form report in the
// folder while its event is already durable in the core's saved queue.
func TestRecordedCoreMigration(t *testing.T) {
	raw := []byte("panic: original value")
	old, ok := crash.FromCoreStderr(raw, 2, time.Minute)
	next, valid := crash.FromCoreStderr(crash.SafeCoreTail(raw, 2, 60), 2, time.Minute)
	if !ok || !valid || old.ID != next.Fields.LegacyID() || old.ID == next.ID {
		t.Fatal("old and new identity")
	}
	tm, _ := testTelemetry(true)
	reconcile(tm, own1)
	if inserted, err := tm.EmitRecorded(old.ID, old.Process, "crash", old.Fields, time.Time{}); err != nil || !inserted {
		t.Fatal("legacy insert")
	}
	_, blob, err := tm.ExportState(t.Context(), -1, 0)
	if err != nil || len(blob) == 0 {
		t.Fatal("legacy export")
	}
	fresh, _ := testTelemetry(true)
	if fresh.RestoreState(blob) != nil {
		t.Fatal("restore")
	}
	reconcile(fresh, own1)
	if inserted, err := fresh.EmitRecorded(next.ID, next.Process, "crash", next.Fields, time.Time{}); err != nil || inserted {
		t.Fatal("migration duplicated crash")
	}
	other, ok := crash.FromCoreStderr(crash.SafeCoreTail([]byte("panic: different value"), 2, 60), 2, time.Minute)
	if !ok || other.ID == next.ID || other.Fields.Panic != next.Fields.Panic {
		t.Fatal("projection collision")
	}
	if inserted, err := fresh.EmitRecorded(other.ID, other.Process, "crash", &other.Fields, time.Time{}); err != nil || !inserted {
		t.Fatal("new crash suppressed")
	}
	if again, err := fresh.EmitRecorded(other.ID, other.Process, "crash", other.Fields, time.Time{}); err != nil || again {
		t.Fatal("replayed projected crash")
	}
	queued := fresh.Pending(10, 1<<20)
	if len(queued) != 2 || queued[0].ID != old.ID || queued[1].ID != other.ID {
		t.Fatal("unexpected events")
	}
}
