package desktop

import (
	"context"
	"testing"
	"time"

	"ThroneCore/crown/api"
	"ThroneCore/crown/telemetry/remote"
	"ThroneCore/crown/telemetry/repairrun"
	"google.golang.org/protobuf/proto"
)

func TestStandRepairRecordGate(t *testing.T) {
	var run standRepairRun
	if err := run.run(t.Context()); err != nil || !validStandRepair(run.request) {
		t.Fatal("missing synthetic repair")
	}
	if _, ok := telemetryMethods[standRepairRPC]; ok || standRepairRPC != "CrownRepairRecordRun" {
		t.Fatal("repair transport exposed to ordinary calls or wrong method")
	}
	f := telemetryEndpoints(t)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	reject := func(t *testing.T, op context.Context, req *api.RepairRecordRunRequest) {
		t.Helper()
		if err := f.call(op, standRepairRPC, req, &api.RepairRecordRunResponse{}); err != errTelemetryPipe ||
			f.last != 1 || f.ctx.Err() != nil || len(f.slots) != 0 {
			t.Fatal("refusal wrote to the wire or left a pending call")
		}
	}
	// A valid body still needs the exact pipe and request binding.
	reject(t, ctx, run.request)
	reject(t, context.WithValue(ctx, standRepairKey{new(telemetryPipe)}, run.request), run.request)
	other := new(api.RepairRecordRunRequest)
	proto.Merge(other, run.request)
	reject(t, context.WithValue(ctx, standRepairKey{f.telemetryPipe}, other), run.request)
	if err := f.call(ctx, "CrownTelemetryRecord", &api.TelemetryRecordRequest{Type: repairrun.Type, FieldsJson: "{}"}, &api.TelemetryRecordResponse{}); err != errTelemetryPipe || f.last != 1 {
		t.Fatal("repair event accepted by general recording method")
	}
	for _, tc := range []struct {
		name   string
		mutate func(*api.RepairRecordRunRequest)
	}{
		{"trigger", func(r *api.RepairRecordRunRequest) { r.Trigger = repairrun.TriggerUser }},
		{"stopped", func(r *api.RepairRecordRunRequest) { r.Stopped = true }},
		{"source", func(r *api.RepairRecordRunRequest) { r.Subscriptions[0] += "?token=SECRET" }},
		{"extra_source", func(r *api.RepairRecordRunRequest) { r.Subscriptions = append(r.Subscriptions, standSubscription) }},
		{"server", func(r *api.RepairRecordRunRequest) { r.Servers = []*api.RepairRunServer{{Id: 1, Name: "SECRET"}} }},
		{"missing", func(r *api.RepairRecordRunRequest) { r.Results = r.Results[1:] }},
		{"nil_step", func(r *api.RepairRecordRunRequest) { r.Results[0] = nil }},
		{"duplicate", func(r *api.RepairRecordRunRequest) { r.Results[0] = r.Results[1] }},
		{"order", func(r *api.RepairRecordRunRequest) { r.Results[0], r.Results[1] = r.Results[1], r.Results[0] }},
		{"status", func(r *api.RepairRecordRunRequest) { r.Results[0].Status = "fixed" }},
		{"note", func(r *api.RepairRecordRunRequest) { r.Results[0].Note = "SECRET" }},
		{"fix", func(r *api.RepairRecordRunRequest) { r.Results[0].Fix = "SECRET" }},
		{"value", func(r *api.RepairRecordRunRequest) { r.Results[0].Values = map[string]int64{"days_left": 7} }},
		{"timestamp", func(r *api.RepairRecordRunRequest) { r.Results[0].StartedAtMs = 1 }},
		{"negative", func(r *api.RepairRecordRunRequest) { r.Results[0].ElapsedMs = -1 }},
		{"timeout", func(r *api.RepairRecordRunRequest) { r.Results[0].ElapsedMs = (2 * timeout).Milliseconds() + 1 }},
		{"unknown", func(r *api.RepairRecordRunRequest) { r.ProtoReflect().SetUnknown([]byte{0x78, 1}) }},
		{"nested", func(r *api.RepairRecordRunRequest) { r.Results[0].ProtoReflect().SetUnknown([]byte{0x78, 1}) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := new(api.RepairRecordRunRequest)
			proto.Merge(req, run.request)
			tc.mutate(req)
			if validStandRepair(req) {
				t.Fatal("unsafe or malformed repair accepted")
			}
			reject(t, context.WithValue(ctx, standRepairKey{f.telemetryPipe}, req), req)
		})
	}
}

func TestStandRepairRefuses(t *testing.T) {
	for _, test := range []string{"absent", "late_enable", "opt_out", "busy", "connected", "pending", "stale", "late_busy", "revoked", "shutdown"} {
		t.Run(test, func(t *testing.T) {
			w, p, fallback := guardedUpdateOwner(t)
			w.stand.remoteRepair = test != "absent" && test != "late_enable"
			a := w.bindStandApplier().(*standApplier)
			w.result.text = "existing repair"
			w.cards.removal.token = "undo"
			w.state.Rx = 321
			before, writes, id := w.list, reconnectWrites(t, w), w.repairID
			switch test {
			case "late_enable":
				w.stand.remoteRepair = true
			case "opt_out":
				w.stand.remoteRepair = false
			case "busy":
				w.repairProgress = make(chan repairProgress)
			case "connected":
				w.state.Phase = "connected"
			case "pending":
				w.state.Pending = "pending"
			case "stale":
				w.batch.roster.records[0] ^= 1
			}
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			reply := make(chan bool, 1)
			go func() {
				status, restarted, err := a.Act(ctx, remote.ActionRunRepair, nil, false)
				reply <- status == remote.ResultUnavailable && !restarted && err == nil
			}()
			handed, started := false, false
			for {
				select {
				case f, ok := <-p.frames:
					if !ok {
						t.Fatal("lost synthetic peer")
					}
					switch f.in.(type) {
					case *api.RepairRecordRunRequest, *api.TelemetryRecordRequest, *api.TelemetrySendLogRequest:
						t.Fatal("refusal sent an event or log")
					}
					p.respond(t, f)
				case r := <-w.standRequests():
					if handed || r.repair == nil || r.binding != a || r.update || r.reconnect || r.log || r.edit != nil {
						t.Fatal("unexpected repair request")
					}
					handed = true
					w.beginStandRequest(ctx, r)
					started = w.choiceDone != nil
					if test == "shutdown" {
						w.stopChoice()
					}
				case read := <-w.choiceDone:
					if read.err != nil || read.request == nil || read.request.repair == nil || !validStandRepair(read.request.repair.request) {
						t.Fatal("missing verified fixture result")
					}
					switch test {
					case "revoked":
						w.telemetry.SubscriptionsChanged(nil)
						if a.consent.Err() == nil {
							t.Fatal("grant still active")
						}
					case "late_busy":
						w.repairProgress = make(chan repairProgress)
					}
					if !w.finishStandReconnect(ctx, read) {
						t.Fatal("repair fell through to the choice writer")
					}
				case refused := <-reply:
					wantRead := test == "revoked" || test == "late_busy" || test == "shutdown"
					if !refused || ctx.Err() != nil || started != wantRead || handed != (test != "absent" && test != "late_enable") {
						t.Fatal("unexpected admission or repair result")
					}
					if w.choiceDone != nil || w.cancelChoice != nil || w.cancel != nil || w.importDone != nil || w.repaired != nil ||
						w.cancelRepair != nil || w.repairID != id || w.result.text != "existing repair" || w.cards.removal.token != "undo" ||
						w.state.Rx != 321 || p.uploads != 0 || len(p.updates) != 0 || fallback.Load() != 0 || reconnectWrites(t, w) != writes ||
						w.list.generation != before.generation || w.list.settings != before.settings || w.list.view.Selection != before.view.Selection {
						t.Fatal("refusal changed the owner or attempted a fallback")
					}
					return
				case <-ctx.Done():
					t.Fatal("repair decision timed out")
				}
			}
		})
	}
}
