package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"sync"
	"testing"
	"time"

	"ThroneCore/crown/api"
	"ThroneCore/crown/desktop/telemetryclient"
	"ThroneCore/crown/telemetry"
	"ThroneCore/crown/telemetry/remote"
	"ThroneCore/crown/telemetry/sender"
	"google.golang.org/protobuf/proto"
)

// The first delivery deliberately loses all result acknowledgements. The
// next poll must replay just the saved result, never collect a second log.
func TestStandSessionLog(t *testing.T) {
	w, s := signedSessionFixture(t, telemetryOwnerDir(t))
	if w.stand.remoteLog {
		t.Fatal("remote collection enabled by default")
	}
	w.stand.remoteLog = true
	client, before, writes := w.telemetry, w.list, reconnectWrites(t, w)
	const losses = 3
	s.drop = losses
	ctx, stop := context.WithCancel(t.Context())
	var workers sync.WaitGroup
	workers.Go(func() { w.serve(ctx, nil, nil, nil, 3) })
	defer func() { stop(); workers.Wait() }()

	first := s.awaitPoll(t)
	consent := client.RemoteConsent()
	pair := telemetry.Identity{Sub: telemetry.SubHash("sub"), HWID: "SYNTHETIC00001"}
	if consent == nil || !s.device.Enabled() || !slices.Equal(s.device.Pairs(), []telemetry.Identity{pair}) {
		t.Fatal("missing initial consent or synthetic pair")
	}
	const actions = `[{"action":"send_log"}]`
	d := changeDelivery{silent: true, wantStatus: remote.StatusApplied, signed: signedEnvelope(t, 9, pair, `,"actions":`+actions)}
	standLogExchange(t, s.local, s.cfg, d, "", false)
	request := s.pollReply(t, first)
	if !request.LogRequested || len(request.Changes) != 1 || request.LogRequestChangeId == "" || request.LogRequestChangeId != request.Changes[0].Id ||
		request.Changes[0].SettingsJson != "{}" || request.Changes[0].ActionsJson != actions {
		t.Fatal("missing signed bundle request")
	}
	d.id = request.LogRequestChangeId
	// Retry-After at selectionNow keeps the sender out of its automatic
	// scheduler. The receiver below rechecks this before the real SendLog.
	standLogExchange(t, s.local, s.cfg, d, "", true)
	if !standLogPaused(s.state(t).State) {
		t.Fatal("missing throttled sender state")
	}
	s.wakeExport(t)
	s.reply(t, first.id, request)
	id := receiveSessionLog(t, s, d.id)
	retry := s.awaitPoll(t)
	replay := s.pollReply(t, retry)
	if retry.in.(*api.TelemetryRemoteChangesRequest).KnownRevision != request.Revision ||
		replay.LogRequested || replay.LogRequestChangeId != "" || len(replay.Changes) != 1 || !proto.Equal(replay.Changes[0], request.Changes[0]) ||
		s.answers != losses || s.result == nil || s.result.LogId != id || client.View().Alert != nil {
		t.Fatal("lost answer replaced the bundle or changed the claim")
	}
	s.reply(t, retry.id, replay)
	s.untilSession(t, func() bool { return s.answers > losses })
	expected := &api.TelemetryRemoteChangeResultRequest{ChangeId: d.id, Status: remote.StatusApplied, LogId: id}
	if !proto.Equal(s.result, expected) || s.answers != losses+1 || client.RemoteConsent() != consent {
		t.Fatal("invalid replay or changed consent")
	}
	client.Command("telemetryhistory", nil)
	s.untilSession(t, func() bool {
		v := client.View()
		return v.Entry != nil && v.Entry.Status == remote.StatusApplied && v.Position == 1 && v.Count == 1
	})
	stop()
	workers.Wait()

	view := changeView(t, w, d.id)
	data, err := json.Marshal(view)
	receipt, ok := client.Receipt()
	if err != nil || !ok || receipt != (telemetryclient.Receipt{}) || w.stand.saved.Log != (telemetryclient.Receipt{}) ||
		view.Alert != nil || view.HistoryError || view.Entry == nil || view.Entry.When == "" || view.Number != "" || view.Sent != "" || view.Send != "" ||
		!slices.Equal(view.Entry.Lines, []telemetryclient.Line{{Key: remote.ActionSendLog}}) ||
		bytes.Contains(data, []byte(id)) || bytes.Contains(data, []byte("stand source")) {
		t.Fatal("private log data, notification or button receipt reached the UI")
	}
	if s.restores != 1 || s.registrations != 1 || s.uploads != 0 || len(s.updates)+len(s.scores)+len(s.repairs) != 0 ||
		s.answers != losses+1 || w.cancel != nil || w.choiceDone != nil || w.importDone != nil || w.state.Phase != "ready" ||
		w.list.settings != before.settings || w.list.generation != before.generation || w.list.view.Selection != before.view.Selection || reconnectWrites(t, w) != writes {
		t.Fatal("remote log changed the profile or caused extra work")
	}
	blob := s.state(t).State
	if !standLogPaused(blob) {
		t.Fatal("sender escaped its frozen pause")
	}
	closeStandOwner(t, w, s.ownerPeer)
	if consent.Err() == nil || client.RemoteConsent() != nil || s.ctx.Err() == nil {
		t.Fatal("grant survived shutdown")
	}

	// Resume only the sender beyond the pause. The synchronous pipe fixture
	// checks both zip members, their redaction, the metadata and the result.
	upload, cfg := selectionEndpointAt(t, func() time.Time { return selectionNow().Add(2 * time.Second) })
	if upload.RestoreState(blob) != nil || selectionRegister(t, upload) != pair {
		t.Fatal("sender restart")
	}
	rows := upload.S.RemoteHistory()
	if len(rows) != 1 || rows[0].ChangeID != d.id || rows[0].LogID != id || rows[0].Status != d.wantStatus {
		t.Fatal("missing completed bundle reference")
	}
	standLogExchange(t, upload, cfg, d, id, false)
	if again := selectionSync(t, upload, cfg, d.signed, 1, "", ""); len(again.Changes) != 0 || len(upload.S.RemoteHistory()) != 1 || upload.T.Status().PendingEvents != 0 {
		t.Fatal("duplicate bundle or answer")
	}
}

// Intercept just the dedicated remote log frame. Outside this helper the
// default peer rejects every upload, including repeats on a later poll.
func receiveSessionLog(t *testing.T, s *signedOwnerPeer, changeID string) string {
	t.Helper()
	limit := time.After(7 * time.Second)
	for {
		select {
		case <-limit:
			t.Fatal("no remote log frame")
		case f, open := <-s.frames:
			if !open {
				t.Fatal("closed before log")
			}
			r, ok := f.in.(*api.TelemetrySendLogRequest)
			if !ok {
				s.respond(t, f)
				if s.answers != 0 || s.polls != 1 {
					t.Fatal("bundle request was not handled")
				}
				continue
			}
			if !s.device.Enabled() || len(r.ProtoReflect().GetUnknown()) != 0 || !standLogPaused(s.state(t).State) {
				t.Fatal("unsafe sender state")
			}
			// standLogReceipt also checks the exact synthetic bytes and profiles
			// against collectStandLog, before giving them to the frozen sender.
			receiver := &standLogReceipt{id: changeID, selectionReceipt: selectionReceipt{Local: s.local}}
			result, err := receiver.SendLog(t.Context(), sender.LogRequest{Reason: r.Reason, Log: r.LogText, CrashID: r.CrashId,
				RemoteChangeID: r.RemoteChangeId, RepairArchive: r.RepairArchive, Wait: time.Duration(r.WaitMs) * time.Millisecond, Profiles: r.Profiles})
			if err != nil || result.ID == "" || result.Outcome != sender.LogQueued || result.Number != "" || receiver.calls != 1 {
				t.Fatal("unapproved remote log delivery")
			}
			s.reply(t, f.id, &api.TelemetrySendLogResponse{LogId: result.ID, Outcome: result.Outcome})
			s.wakeExport(t)
			return result.ID
		}
	}
}
