package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"ThroneCore/crown/api"
	store "ThroneCore/crown/desktop/telemetry"
	"ThroneCore/crown/desktop/telemetryclient"
	"ThroneCore/crown/telemetry"
	"ThroneCore/crown/telemetry/crash"
	"google.golang.org/protobuf/proto"
)

// Keep a connection open throughout both client exits. A waiting core
// observer must neither block the UI reports nor consume one as its own.
func TestStandClientFlow(t *testing.T) {
	w, p, q := watchSessionFixture(t)
	ctx := t.Context()
	w.offerStandCrashes()
	select {
	case <-q.done:
	case <-time.After(3 * time.Second):
		t.Fatal("initial drain")
	}
	consent := w.telemetry.RemoteConsent()
	if consent == nil || q.consent != consent || w.telemetry.CrashGrant() == nil {
		t.Fatal("missing saved registration")
	}
	life, cancel := context.WithCancel(ctx)
	defer cancel()
	watch := profileCrashWatch(w.crashSession(life), 1)
	if watch == nil {
		t.Fatal("missing connection watch")
	}
	watch.arm()
	defer watch.stop()
	held := q.done
	previous := q.clientDone
	original := &struct{ detail string }{"https://canary.invalid/path?token=CANARY"}
	var recovered any
	func() {
		defer func() { recovered = recover() }()
		defer w.coordinatorExit(ctx, time.Now().Add(-12*time.Second))
		panic(original)
	}()
	if recovered != original || q.clientDone != previous {
		t.Fatal("panic replaced or drain started during unwinding")
	}
	rows, ok := q.read(time.Now())
	if !ok || len(rows) != 1 {
		t.Fatal("coordinator report not saved synchronously")
	}
	var first api.TelemetryReportCrashRequest
	if proto.Unmarshal(rows[0][12:], &first) != nil {
		t.Fatal("invalid coordinator report")
	}
	checkClientExitRecord(t, &first, "coordinator_panic")

	// Publish a completed wait and closed renderer stream, without a child
	// process, handles or stderr. Only the opted-in panic code is observed.
	u := &ui{child: &child{done: make(chan struct{}), exitCode: 86}, closed: make(chan struct{}), exitReport: true}
	close(u.done)
	close(u.closed)
	w.finishRenderer(ctx, u, time.Now().Add(-7*time.Second), true, true)
	done := q.clientDone
	if done == nil || done == previous || held != q.done {
		t.Fatal("client drain not independent of connection")
	}
	var ids []string
	var exports int
	limit := time.After(5 * time.Second)
drain:
	for {
		select {
		case <-limit:
			t.Fatal("client drain stalled behind the live connection")
		case <-held:
			t.Fatal("connection ended during client drain")
		case <-done:
			break drain
		case f, open := <-p.frames:
			if !open {
				t.Fatal("private peer closed before delivery")
			}
			switch r := f.in.(type) {
			case *api.TelemetryReportCrashRequest:
				if len(ids) >= 2 || exports != len(ids) {
					t.Fatal("duplicate report or missing export")
				}
				pending, valid := q.read(time.Now())
				if !valid || len(pending) != 2-len(ids) {
					t.Fatal("client reports not queued in order")
				}
				var row api.TelemetryReportCrashRequest
				if proto.Unmarshal(pending[0][12:], &row) != nil || !proto.Equal(r, &row) {
					t.Fatal("changed stored report")
				}
				if len(ids) == 0 {
					if !proto.Equal(r, &first) {
						t.Fatal("renderer overtook coordinator")
					}
				} else {
					checkClientExitRecord(t, r, "abort")
				}
				id := acceptSyntheticCrash(t, p, r)
				if id == "" || slices.Contains(ids, id) {
					t.Fatal("missing or duplicate client crash ID")
				}
				ids = append(ids, id)
				p.reply(t, f.id, &api.TelemetryReportCrashResponse{EventId: id})
			case *api.TelemetryExportStateRequest:
				if r.KnownRevision == -1 && r.WaitMs == 0 {
					pending, valid := q.read(time.Now())
					if !valid || len(ids) != exports+1 || len(pending) != 2-exports {
						t.Fatal("retirement before durable export")
					}
					exports++
				}
				p.respond(t, f)
			default:
				p.respond(t, f)
			}
		}
	}
	if rows, ok = q.read(time.Now()); !ok || len(rows) != 0 || exports != 2 || len(ids) != 2 {
		t.Fatal("incomplete client drain")
	}
	data, err := q.files.Load(store.StateFile)
	if err != nil || bytes.Contains(data, []byte("CANARY")) || bytes.Contains(data, []byte("canary.invalid")) {
		t.Fatal("private panic content in saved telemetry")
	}
	restored := telemetry.NewAt(p.device.Config(), time.Now, func() int64 { return 123 }, func() telemetry.NetContext { return telemetry.NetContext{} })
	if restored.RestoreState(data) != nil {
		t.Fatal("unreadable saved telemetry")
	}
	checkClientExitEvents(t, p.device, ids)
	checkClientExitEvents(t, restored, ids)
	receipt, ok := w.telemetry.Receipt()
	v := w.telemetry.View()
	if !ok || receipt != (telemetryclient.Receipt{}) || v.Mode != "enabled" || v.Alert != nil || v.Send != "" ||
		w.telemetry.RemoteConsent() != consent || p.registrations != 1 || p.uploads != 0 || len(p.updates)+len(p.repairs)+len(p.scores) != 0 {
		t.Fatal("client crash changed consent or triggered unrelated work")
	}
	select {
	case <-held:
		t.Fatal("watch was released early")
	default:
	}
	cancel()
	select {
	case <-held:
	case <-time.After(3 * time.Second):
		t.Fatal("connection not released")
	}
	closeStandOwner(t, w, p)
}

func checkClientExitRecord(t *testing.T, r *api.TelemetryReportCrashRequest, marker string) {
	t.Helper()
	var fields map[string]json.RawMessage
	if r.Source != "native_record" || r.ExitCode != 0 || r.UptimeS <= 0 || json.Unmarshal(r.Payload, &fields) != nil ||
		string(fields[marker]) != "true" || len(fields) != 6 || bytes.Contains(r.Payload, []byte("CANARY")) || bytes.Contains(r.Payload, []byte("canary.invalid")) {
		t.Fatal("invalid or unredacted client record")
	}
	for _, key := range []string{"v", "id", "t", "vn", "uptime_s", marker} {
		if _, ok := fields[key]; !ok {
			t.Fatal("nonminimal client record")
		}
	}
}

func checkClientExitEvents(t *testing.T, device *telemetry.Telemetry, ids []string) {
	t.Helper()
	var got []string
	for _, queued := range device.Pending(64, 1<<20) {
		var e struct {
			Type, Process string
			crash.Fields
		}
		if json.Unmarshal(queued.Body, &e) != nil {
			t.Fatal("bad event")
		}
		if e.Type != "crash" {
			continue
		}
		if len(got) >= 2 || e.ExitProcess != crash.ProcessUI || e.Process != crash.ProcessUI ||
			e.Panic != "" || len(e.Frames) != 0 || e.Signal != "" || e.WinException != "" ||
			bytes.Contains(queued.Body, []byte("CANARY")) || bytes.Contains(queued.Body, []byte("canary.invalid")) ||
			bytes.Contains(queued.Body, []byte("coordinator_panic")) {
			t.Fatal("unexpected client evidence")
		}
		if len(got) == 0 && (e.Kind != crash.KindGoPanic || e.Abort != "") || len(got) == 1 && (e.Kind != crash.KindNative || e.Abort != "abort") {
			t.Fatal("wrong client event order or kind")
		}
		got = append(got, queued.ID)
	}
	if !slices.Equal(got, ids) {
		t.Fatal("incorrect client event identities")
	}
}
