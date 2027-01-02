package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"ThroneCore/crown/desktop/connection"
	"ThroneCore/crown/desktop/telemetryclient"
	"ThroneCore/crown/subscription"
	"ThroneCore/crown/telemetry"
	"ThroneCore/crown/telemetry/remote"
	"ThroneCore/crown/telemetry/repairrun"
)

// All three actions share one checked change, one live registration and one
// service ledger. A successful refresh replaces the roster during the batch.
// The following reads must validate against that exact replacement.
func TestStandSessionMixed(t *testing.T) {
	for _, tc := range []struct {
		name           string
		update, repair bool
	}{
		{"granted", true, true},
		{"no_update", false, true},
		{"no_repair", true, false},
		{"no_grants", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) { exerciseMixedSession(t, tc.update, tc.repair) })
	}
}

func exerciseMixedSession(t *testing.T, update, repair bool) {
	t.Helper()
	w, s := signedSessionFixture(t, telemetryOwnerDir(t))
	client, before, group := w.telemetry, w.list, w.stand.group
	prefs, runID, writes, records := w.preferences.current, w.repairID, reconnectWrites(t, w), w.batch.roster.records
	if w.stand.remoteLog || w.stand.remoteRepair || w.stand.refreshDial != nil || len(before.ids) != 1 || before.label != "DE" || before.view.Selection.Stored.Server <= 0 {
		t.Fatal("expected one fixed choice and no inherited grants")
	}

	// No fallback to a profile dialer, a live diagnostic, or a connection.
	w.source.Probe = func(context.Context, connection.Listener) error {
		t.Error("mixed change invoked a host probe")
		return errTelemetryPipe
	}
	w.source.library.options.allowPlan = func(context.Context, []byte) bool {
		t.Error("mixed change attempted to connect")
		return false
	}
	w.source.library.options.Fetcher.DialContext = func(context.Context, string, string) (net.Conn, error) {
		t.Error("ordinary subscription dialer used")
		return nil, net.ErrClosed
	}
	var attempts atomic.Int32
	stub := &batchStub{reply: func(r *http.Request, n int) (int, string, string) {
		if n != 1 || r.Method != http.MethodGet || r.Host != "127.0.0.1:18080" || r.RequestURI != "/sub" || r.ContentLength != 0 || r.UserAgent() != subscription.DefaultUserAgent {
			t.Error("unexpected refresh request")
			return 400, "", ""
		}
		for key := range r.Header {
			switch key {
			case "Accept", "Accept-Encoding", "User-Agent", "Connection":
			default:
				t.Error("unexpected subscription header")
				return 400, "", ""
			}
		}
		return 200, libB + "\n" + libA, ""
	}}
	if update {
		w.stand.refreshDial = func(ctx context.Context, network, addr string) (net.Conn, error) {
			if attempts.Add(1) != 1 || network != "tcp" || addr != "127.0.0.1:18080" || ctx.Err() != nil {
				t.Error("duplicate or misdirected refresh")
				return nil, net.ErrClosed
			}
			return stub.dial(ctx, network, addr)
		}
	}
	w.stand.remoteRepair = repair

	ctx, stop := context.WithCancel(t.Context())
	var workers sync.WaitGroup
	workers.Go(func() { w.serve(ctx, nil, nil, nil, 3) })
	defer func() { stop(); workers.Wait() }()
	poll := s.awaitPoll(t)
	consent := client.RemoteConsent()
	pair := telemetry.Identity{Sub: telemetry.SubHash("sub"), HWID: "SYNTHETIC00001"}
	if consent == nil || !s.device.Enabled() || !slices.Equal(s.device.Pairs(), []telemetry.Identity{pair}) {
		t.Fatal("wrong consent or synthetic identity")
	}
	actions := remote.ActionsJSON([]remote.Action{{Action: remote.ActionUpdateSubscription}, {Action: remote.ActionReconnect}, {Action: remote.ActionRunRepair}})
	signed := signedEnvelope(t, 11, pair, `,"actions":`+string(actions))
	got := selectionSync(t, s.local, s.cfg, signed, 0, "", "")
	if len(got.Changes) != 1 || got.LogRequest != "" || string(got.Changes[0].Settings) != "{}" || !bytes.Equal(got.Changes[0].Actions, actions) {
		t.Fatal("missing or reordered signed actions")
	}
	id := got.Changes[0].ID
	s.wakeExport(t)
	payload := s.pollReply(t, poll)
	if len(payload.Changes) != 1 || payload.Changes[0].Id != id || payload.LogRequested {
		t.Fatal("wrong poll response")
	}
	s.reply(t, poll.id, payload)
	s.untilSession(t, func() bool { return s.answers > 0 && client.View().Alert != nil })

	status := remote.StatusApplied
	lines := []telemetryclient.Line{{Key: remote.ActionUpdateSubscription}, {Key: remote.ActionReconnect, Skipped: remote.ResultServiceOff}, {Key: remote.ActionRunRepair}}
	if !update {
		lines[0].Skipped = remote.ResultUnavailable
	}
	if !repair {
		lines[2].Skipped = remote.ResultUnavailable
	}
	if !update || !repair {
		status = remote.StatusPartiallySkipped
	}
	var skipped []string
	for _, line := range lines {
		if line.Skipped != "" {
			skipped = append(skipped, line.Key+":"+line.Skipped)
		}
	}
	r := s.result
	if s.answers != 1 || r == nil || r.ChangeId != id || r.Status != status || len(r.Reasons) != 0 || r.LogId != "" || !slices.Equal(r.Skipped, skipped) {
		t.Fatal("wrong mixed action result")
	}
	alert := client.View().Alert
	if alert == nil || alert.Seq <= 0 || alert.Entry == nil || alert.Entry.Status != status {
		t.Fatal("missing mixed change notification")
	}
	client.Command("telemetryhistory", nil)
	s.untilSession(t, func() bool {
		v := client.View()
		return v.Count == 1 && v.Position == 1 && v.Entry != nil && v.Entry.Status == status
	})
	stop()
	workers.Wait()

	v := changeView(t, w, id)
	if v.Alert != nil || v.HistoryError || v.Entry == nil || v.Entry.When == "" || !slices.Equal(v.Entry.Lines, lines) {
		t.Fatal("incorrect mixed action history")
	}
	pending, err := s.local.RemoteChanges(t.Context(), 0, 0)
	history := s.local.S.RemoteHistory()
	if err != nil || len(pending.Changes) != 0 || pending.LogRequest != "" || len(history) != 1 || history[0].ChangeID != id ||
		history[0].Status != status || !slices.Equal(history[0].Skipped, skipped) || !bytes.Equal(history[0].Actions, actions) {
		t.Fatal("sender retained an incomplete or duplicate change")
	}
	checkMixedQueue(t, s, update, repair, id, status, skipped)
	if update {
		if attempts.Load() != 1 || stub.calls.Load() != 1 {
			t.Fatal("expected a single provider pipe")
		}
		checkStandUpdateCommit(t, w, before, group, false, false)
	} else if attempts.Load() != 0 || stub.calls.Load() != 0 || reconnectWrites(t, w) != writes || w.list.generation != before.generation ||
		w.list.view.Selection != before.view.Selection || w.list.settings != before.settings || w.batch.roster == nil || w.batch.roster.records != records {
		t.Fatal("missing update grant allowed a fetch or write")
	}
	if client.RemoteConsent() != consent || s.answers != 1 || s.registrations != 1 || s.uploads != 0 || len(s.scores) != 0 ||
		w.stand.group != group || w.stand.remoteLog || w.preferences.current != prefs || w.state.Phase != "ready" || w.state.Error != "" || w.problem != nil ||
		w.repairID != runID || w.repaired != nil || w.cancelRepair != nil || w.repairProgress != nil || w.importDone != nil || w.importCancel != nil ||
		w.choiceDone != nil || w.cancel != nil || w.finished != nil || w.updates != nil {
		t.Fatal("unexpected consent, connection, or visible work")
	}
	closeStandOwner(t, w, s.ownerPeer)
	if consent.Err() == nil || client.RemoteConsent() != nil {
		t.Fatal("registration survived shutdown")
	}
}

// Sender, update RPC and repair RPC all write to this same private queue.
// Verify actual insertion order and the single terminal result by event ID.
func checkMixedQueue(t *testing.T, s *signedOwnerPeer, update, repair bool, id, status string, skipped []string) {
	t.Helper()
	var want []string
	if update {
		want = append(want, "subscription_update")
	}
	if repair {
		want = append(want, repairrun.Type)
	}
	want = append(want, remote.TypeResult)
	events := s.device.Pending(telemetry.MaxEvents, telemetry.MaxBytes)
	if len(events) != len(want) || s.device.Status().PendingEvents != len(want) || len(s.updates) > 1 || len(s.repairs) > 1 ||
		(len(s.updates) == 1) != update || (len(s.repairs) == 1) != repair {
		t.Fatal("wrong number of queued events or action RPCs")
	}
	for i, queued := range events {
		var event struct {
			Type, Process, Trigger, Status, Kid string
			ChangeID                            string `json:"change_id"`
			N                                   int64
			Skipped, Reasons                    []string
		}
		if json.Unmarshal(queued.Body, &event) != nil || event.Type != want[i] || queued.T != selectionNow().UnixMilli() {
			t.Fatal("unexpected queued event order or time", i)
		}
		if event.Type == remote.TypeResult {
			if event.Process != telemetry.ProcessCore || event.ChangeID != id || queued.ID != remote.ResultEventID(id) || event.N != 1 || event.Kid != "t1" ||
				event.Status != status || len(event.Reasons) != 0 || !slices.Equal(event.Skipped, skipped) {
				t.Fatal("incorrect queued result")
			}
			continue
		}
		if event.Process != telemetry.ProcessUI || event.Trigger != "remote" || event.ChangeID != "" {
			t.Fatal("incorrect action envelope")
		}
		if event.Type == repairrun.Type {
			checkRemoteRepairEvent(t, s.ownerPeer)
			continue
		}
		var fields updateFields
		if !validStandUpdate(s.updates[0].FieldsJson) || json.Unmarshal(queued.Body, &fields) != nil || fields.Outcome != "ok" ||
			fields.Sub != telemetry.SubHash("sub") || fields.Received == nil || *fields.Received != 2 || fields.Admitted == nil || *fields.Admitted != 2 {
			t.Fatal("incorrect queued provider outcome")
		}
	}
}
