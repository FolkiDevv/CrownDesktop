package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"ThroneCore/crown/api"
	"ThroneCore/crown/desktop/connection"
	store "ThroneCore/crown/desktop/telemetry"
	"ThroneCore/crown/desktop/telemetryclient"
	"ThroneCore/crown/telemetry"
	"ThroneCore/crown/telemetry/crash"
)

// Exercise two independent, authenticated synthetic process lifetimes.
// No launcher, OS process, listener or external telemetry service is used.
func TestStandWatchFlow(t *testing.T) {
	w := clientFixture(t, telemetryOwnerDir(t))
	localSubscriptionFixture(t, w)
	writeStandSource(t, w)
	w.source.library.options.allowPlan = func(context.Context, []byte) bool {
		t.Error("watch attempted to launch a connection")
		return false
	}
	w.source.Probe = func(context.Context, connection.Listener) error {
		t.Error("watch attempted a host probe")
		return errTelemetryPipe
	}
	q := &standCrashFolder{epoch: 42}
	p := attachStandPeer(t, w, q)
	q.files, q.group, q.revision = w.stand.files, w.stand.group, w.list.generation
	if w.source.library.options.allowPlan == nil || w.list.system || w.list.protection.Tun || q.group <= 0 {
		t.Fatal("expected an isolated proxy-only source")
	}
	w.offerStandCrashes()
	if q.done != nil || w.telemetry.CrashGrant() != nil {
		t.Fatal("granted before registration")
	}
	p.until(t, w, func(v telemetryclient.View) bool { return v.Runner && p.parked != 0 })
	consent := w.telemetry.RemoteConsent()
	if consent == nil || w.telemetry.CrashGrant() == nil {
		t.Fatal("missing saved registration")
	}
	w.offerStandCrashes()
	select {
	case <-q.done:
	case <-time.After(3 * time.Second):
		t.Fatal("initial drain")
	}
	before, writes := w.list, reconnectWrites(t, w)
	var ids []string
	for _, label := range []string{"first", "runtime error: second"} {
		id := exerciseWatchFlow(t, w, p, q, label)
		if id == "" || slices.Contains(ids, id) {
			t.Fatal("missing or reused crash identity")
		}
		ids = append(ids, id)
		if rows, ok := q.read(time.Now()); !ok || len(rows) != 0 {
			t.Fatal("acknowledged crash still pending")
		}
		blob, err := q.files.Load(store.StateFile)
		if err != nil || bytes.Contains(blob, []byte("CANARY")) || bytes.Contains(blob, []byte("canary.invalid")) {
			t.Fatal("unreadable or unredacted saved telemetry")
		}
		restored := telemetry.NewAt(p.device.Config(), time.Now, func() int64 { return 123 }, func() telemetry.NetContext { return telemetry.NetContext{} })
		if restored.RestoreState(blob) != nil {
			t.Fatal("saved state cannot be restored")
		}
		checkWatchEvents(t, p.device, ids)
		checkWatchEvents(t, restored, ids)
		receipt, ok := w.telemetry.Receipt()
		view := w.telemetry.View()
		if !ok || receipt != (telemetryclient.Receipt{}) || view.Mode != "enabled" || view.Alert != nil || view.Send != "" || view.Number != "" ||
			w.telemetry.RemoteConsent() != consent || p.registrations != 1 || p.uploads != 0 || len(p.scores)+len(p.updates)+len(p.repairs) != 0 ||
			before.settings != w.list.settings || before.generation != w.list.generation || before.view.Selection != w.list.view.Selection ||
			reconnectWrites(t, w) != writes || w.state.Phase != "ready" || w.cancel != nil {
			t.Fatal("unexpected UI, profile or delivery side effect")
		}
	}
	closeStandOwner(t, w, p)
	if consent.Err() == nil {
		t.Fatal("grant survived shutdown")
	}
}

func exerciseWatchFlow(t *testing.T, w *profileWindow, p *ownerPeer, q *standCrashFolder, label string) string {
	t.Helper()
	previous := q.done
	lifetime, cancel := context.WithCancel(t.Context())
	defer cancel()
	op := w.crashSession(lifetime)
	watch := profileCrashWatch(op, 1)
	done := q.done
	if watch == nil || done == nil || done == previous {
		t.Fatal("missing fresh connection watch")
	}
	watch.arm()
	line := "panic: " + label + " https://canary.invalid/private?token=CANARY\n"
	for _, chunk := range []string{"before panic\npan", line[3:]} {
		if n, err := watch.Write([]byte(chunk)); err != nil || n != len(chunk) {
			t.Fatal("short synthetic stderr write")
		}
	}
	watch.finish(2)
	watch.finish(2)
	var id string
	saved := false
	limit := time.After(5 * time.Second)
	for {
		select {
		case <-limit:
			t.Fatal("watch did not retire")
		case <-done:
			if id == "" || !saved {
				t.Fatal("retired before acknowledgement and export")
			}
			return id
		case f, ok := <-p.frames:
			if !ok {
				t.Fatal("peer closed during crash delivery")
			}
			switch r := f.in.(type) {
			case *api.TelemetryReportCrashRequest:
				if id != "" || r.Source != "core_stderr" || r.ExitCode != 2 || r.UptimeS < 0 || r.UptimeS > 10 || !bytes.Equal(r.Payload, crash.SafeCoreTail([]byte(line), 2, r.UptimeS)) || bytes.Contains(r.Payload, []byte("CANARY")) ||
					p.registrations != 1 || !p.device.Enabled() || w.telemetry.CrashGrant() == nil {
					t.Fatal("duplicate, stale or malformed crash")
				}
				raw, err := q.files.Load(standCrashFile)
				if err != nil || bytes.Contains(raw, []byte("CANARY")) || bytes.Contains(raw, []byte("canary.invalid")) || !bytes.Contains(raw, r.Payload) {
					t.Fatal("unredacted or missing disk payload")
				}
				if rows, valid := q.read(time.Now()); !valid || len(rows) != 1 {
					t.Fatal("crash not persisted before RPC")
				}
				// Same recorder as acceptSyntheticCrash, with the actual short
				// uptime of this watch instead of the restart fixture's 25 seconds.
				event, found := crash.FromCoreStderr(r.Payload, int(r.ExitCode), time.Duration(r.UptimeS)*time.Second)
				if !found {
					t.Fatal("panic not recognized")
				}
				event.Fields.Core = p.device.Device().AppVersion
				event.Fields.VC = telemetry.VersionCode(event.Fields.Core)
				queued, err := p.device.EmitRecorded(event.ID, event.Process, "crash", event.Fields, event.Happened)
				if err != nil || !queued {
					t.Fatal("new crash not queued")
				}
				id = event.ID
				p.reply(t, f.id, &api.TelemetryReportCrashResponse{EventId: id})
			case *api.TelemetryExportStateRequest:
				if r.KnownRevision == -1 && r.WaitMs == 0 {
					if id == "" || saved {
						t.Fatal("unexpected immediate export")
					}
					if rows, valid := q.read(time.Now()); !valid || len(rows) != 1 {
						t.Fatal("retired before durable export")
					}
					saved = true
				}
				p.respond(t, f)
			default:
				p.respond(t, f)
			}
		}
	}
}

func checkWatchEvents(t *testing.T, device *telemetry.Telemetry, ids []string) {
	t.Helper()
	labels := []string{"<redacted>", "runtime error: <redacted>"}
	var got []string
	for _, e := range device.Pending(64, 1<<20) {
		var event struct{ Type, Kind, Process, Panic string }
		if json.Unmarshal(e.Body, &event) != nil {
			t.Fatal("bad event")
		}
		if event.Type != "crash" {
			continue
		}
		if len(got) >= len(ids) || event.Process != "core" || event.Kind != "go_panic" || event.Panic != labels[len(got)] ||
			bytes.Contains(e.Body, []byte("CANARY")) || bytes.Contains(e.Body, []byte("canary.invalid")) {
			t.Fatal("unexpected or unredacted crash")
		}
		got = append(got, e.ID)
	}
	if !slices.Equal(got, ids) {
		t.Fatal("missing, reordered or duplicate crash")
	}
}
