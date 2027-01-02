package desktop

import (
	"context"
	"testing"
	"time"

	"ThroneCore/crown/api"
	"ThroneCore/crown/desktop/telemetryclient"
	"ThroneCore/crown/telemetry/remote"
)

// Exercise SupportLog itself. A refusal must return no diagnostic bytes
// and no profile, even if the worker has already verified the database.
func TestStandLogRefuses(t *testing.T) {
	const (
		beforeOwner = iota
		atOwner
		atRead
	)
	for _, tc := range []struct {
		name  string
		stage int
	}{
		{"no_grant", beforeOwner}, {"late_enable", beforeOwner},
		{"cancelled", beforeOwner}, {"rejoined", beforeOwner}, {"peer_off", beforeOwner},
		{"opt_out", atOwner}, {"pending", atOwner}, {"connected", atOwner},
		{"stale_roster", atOwner}, {"records", atRead}, {"archived", atRead},
		{"late_opt_out", atRead}, {"late_cancel", atRead}, {"revoked", atRead},
		{"late_pending", atRead}, {"shutdown", atRead},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, p, fallback := guardedUpdateOwner(t)
			w.stand.remoteLog = tc.name != "no_grant" && tc.name != "late_enable"
			a := w.bindStandApplier().(*standApplier)
			limit, stop := context.WithTimeout(t.Context(), 4*time.Second)
			defer stop()
			ctx, cancel := context.WithCancel(limit)
			defer cancel()
			switch tc.name {
			case "late_enable":
				w.stand.remoteLog = true
			case "cancelled":
				cancel()
			case "rejoined":
				toggleStandGroup(t, w, true)
				p.until(t, w, func(v telemetryclient.View) bool { return v.Mode == "farewell" })
				toggleStandGroup(t, w, false)
				p.until(t, w, func(v telemetryclient.View) bool { return v.CanSend })
				if a.consent.Err() == nil || w.telemetry.RemoteConsent() == nil || w.telemetry.RemoteConsent() == a.consent {
					t.Fatal("consent was not renewed")
				}
			case "opt_out":
				w.stand.remoteLog = false
			case "pending":
				w.state.Pending = "pending"
			case "connected":
				w.state.Phase = "connected"
			case "stale_roster":
				w.batch.roster.records[0] ^= 1
			case "records":
				if !changedOne(w.source.DB.Exec("UPDATE crown_records SET records=CAST(records||' ' AS BLOB)")) {
					t.Fatal("failed to replace records")
				}
			case "archived":
				if !changedOne(w.source.DB.Exec("UPDATE groups SET archive=1 WHERE id=?", a.group)) {
					t.Fatal("failed to disable source")
				}
			}
			before, writes := w.list, reconnectWrites(t, w)
			refused := make(chan bool, 1)
			go func() {
				data, profiles, err := a.SupportLog(ctx)
				refused <- err == errTelemetryPipe && data == nil && profiles == nil
			}()
			stage := beforeOwner
			for {
				select {
				case f, ok := <-p.frames:
					if !ok {
						t.Fatal("lost synthetic peer")
					}
					switch f.in.(type) {
					case *api.TelemetrySendLogRequest:
						t.Fatal("remote collection reached the support button")
					case *api.TelemetryStatusRequest:
						if tc.name == "peer_off" {
							p.reply(t, f.id, &api.TelemetryStatus{Farewell: true})
							continue
						}
					}
					p.respond(t, f)
				case r := <-w.standRequests():
					if stage != beforeOwner || tc.stage == beforeOwner || !r.log || r.binding != a ||
						r.update || r.reconnect || r.edit != nil || r.event != nil || r.server != (remote.Server{}) {
						t.Fatal("unexpected action or owner handoff")
					}
					stage = atOwner
					w.beginStandRequest(limit, r)
					if w.choiceDone != nil {
						stage = atRead
						if tc.name == "shutdown" {
							w.stopChoice()
						}
					}
				case read := <-w.choiceDone:
					stale := tc.name == "records" || tc.name == "archived"
					if (read.err != nil) != stale {
						t.Fatal("unexpected database decision")
					}
					// Change the grant only after the worker completed its read.
					switch tc.name {
					case "late_opt_out":
						w.stand.remoteLog = false
					case "late_cancel":
						cancel()
					case "revoked":
						w.telemetry.SubscriptionsChanged(nil)
						if a.consent.Err() == nil {
							t.Fatal("withdrawal left the old grant active")
						}
					case "late_pending":
						w.state.Pending = "pending"
					}
					if !w.finishStandReconnect(limit, read) {
						t.Fatal("read fell through to the choice writer")
					}
				case empty := <-refused:
					if !empty || stage != tc.stage || limit.Err() != nil {
						t.Fatalf("refusal with empty result=%v stage=%d want %d", empty, stage, tc.stage)
					}
					if tc.name == "peer_off" && a.consent.Err() == nil {
						t.Fatal("peer denial did not retire the grant")
					}
					receipt, _ := w.telemetry.Receipt()
					if receipt != (telemetryclient.Receipt{}) || w.stand.saved.Log != (telemetryclient.Receipt{}) ||
						p.uploads != 0 || fallback.Load() != 0 || w.cancel != nil || w.importDone != nil ||
						w.choiceDone != nil || w.cancelChoice != nil || reconnectWrites(t, w) != writes ||
						w.list.generation != before.generation || w.list.settings != before.settings ||
						w.list.view.Selection != before.view.Selection {
						t.Fatal("refusal changed the owner, used a fallback or created a receipt")
					}
					return
				case <-limit.Done():
					t.Fatal("no collection decision")
				}
			}
		})
	}
}

func TestStandLogNoActionFallback(t *testing.T) {
	w, p, fallback := guardedUpdateOwner(t)
	w.stand.remoteLog = true
	a := w.bindStandApplier()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	status, restarted, err := a.Act(ctx, remote.ActionSendLog, nil, false)
	if ctx.Err() != nil || err != nil || status != remote.ResultUnavailable || restarted || p.uploads != 0 || fallback.Load() != 0 {
		t.Fatal("collection grant leaked into ordinary actions")
	}
}
