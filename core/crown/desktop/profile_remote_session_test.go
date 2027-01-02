package desktop

import (
	"bytes"
	"context"
	"crypto/tls"
	"slices"
	"sync"
	"testing"
	"time"

	"ThroneCore/crown/api"
	"ThroneCore/crown/desktop/routing"
	store "ThroneCore/crown/desktop/telemetry"
	"ThroneCore/crown/desktop/telemetryclient"
	"ThroneCore/crown/telemetry"
	"ThroneCore/crown/telemetry/remote"
	"ThroneCore/crown/telemetry/sender"
	"google.golang.org/protobuf/proto"
)

// The owner creates the only service. This peer drives its actual protobuf
// stream from the test goroutine. Its sender has no scheduler and its only
// successful route is the test TLS pipe installed for a synchronous exchange.
type signedOwnerPeer struct {
	*ownerPeer
	local                                    store.Local
	cfg                                      *tls.Config
	restores, enabledExports, polls, answers int
	drop                                     int
	result                                   *api.TelemetryRemoteChangeResultRequest
}

func signedSessionFixture(t *testing.T, dir string) (*profileWindow, *signedOwnerPeer) {
	t.Helper()
	w := clientFixture(t, dir)
	if !syntheticBuild(telemetry.Std().Config()) {
		t.Skip("requires synthetic loopback linker values")
	}
	localSubscriptionFixture(t, w)
	writeStandSource(t, w)
	return attachSignedSession(t, w)
}

func attachSignedSession(t *testing.T, w *profileWindow) (*profileWindow, *signedOwnerPeer) {
	t.Helper()
	local, cfg := selectionEndpoint(t)
	p := &ownerPeer{telemetryPair: telemetryEndpoints(t), signed: true,
		frames: make(chan standFrame), device: local.T, history: local.S.RemoteHistory}
	s := &signedOwnerPeer{ownerPeer: p, local: local, cfg: cfg}
	go p.readFrames()
	w.attachTelemetryStand(p.telemetryPipe)
	t.Cleanup(w.closeClient)
	if w.stand == nil || w.stand.signedChanges {
		t.Fatal("missing or already enabled stand")
	}
	w.stand.signedChanges = true
	w.scheduleRefresh(t.Context())
	if !w.stand.registered || w.stand.group == 0 {
		t.Fatal("missing synthetic registration")
	}
	return w, s
}

// Hold one request independently of its response, including across revoke.
func (s *signedOwnerPeer) awaitPoll(t *testing.T) standFrame {
	t.Helper()
	limit := time.After(7 * time.Second)
	for {
		select {
		case <-limit:
			t.Fatalf("no remote poll after %d restores, %d registrations, %d enabled exports", s.restores, s.registrations, s.enabledExports)
		case f, open := <-s.frames:
			if !open {
				t.Fatal("closed before poll")
			}
			if _, ok := f.in.(*api.TelemetryRemoteChangesRequest); ok {
				return f
			}
			s.respond(t, f)
		}
	}
}

// Do not consume Client.Changed here: the real window owns that wake-up.
func (s *signedOwnerPeer) untilSession(t *testing.T, done func() bool) {
	t.Helper()
	limit := time.After(7 * time.Second)
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for !done() {
		select {
		case <-limit:
			t.Fatalf("session stalled after %d polls and %d answers", s.polls, s.answers)
		case f, open := <-s.frames:
			if !open {
				t.Fatal("closed during session")
			}
			s.respond(t, f)
		case <-tick.C:
		}
	}
}

func (s *signedOwnerPeer) wakeExport(t *testing.T) {
	t.Helper()
	if s.parked != 0 {
		s.reply(t, s.parked, s.state(t))
		s.parked = 0
	}
}

func (s *signedOwnerPeer) selectChange(t *testing.T, name string) remote.SignedChange {
	t.Helper()
	pair := telemetry.Identity{Sub: telemetry.SubHash("sub"), HWID: "SYNTHETIC00001"}
	if !s.device.Enabled() || !slices.Equal(s.device.Pairs(), []telemetry.Identity{pair}) {
		t.Fatal("unexpected subscription identity")
	}
	signed := selectionEnvelope(t, name, pair)
	got := selectionSync(t, s.local, s.cfg, signed, 0, "", "")
	if len(got.Changes) != 1 || got.LogRequest != "" {
		t.Fatal("missing signed selection")
	}
	c := got.Changes[0]
	want := remote.ActionsJSON([]remote.Action{{Action: remote.ActionSelectServer, Server: &remote.Server{Name: name, Auto: name == ""}}})
	if c.N != 1 || c.Kid != "t1" || c.ID == "" || string(c.Settings) != "{}" || !bytes.Equal(c.Actions, want) {
		t.Fatal("wrong checked selection")
	}
	s.wakeExport(t)
	return signed
}

func (s *signedOwnerPeer) pollReply(t *testing.T, f standFrame) *api.TelemetryRemoteChanges {
	t.Helper()
	r, ok := f.in.(*api.TelemetryRemoteChangesRequest)
	if !ok || s.restores != 1 || s.registrations < 1 || s.enabledExports < 1 || s.polls == 0 && r.KnownRevision != 0 ||
		r.WaitMs < 0 || time.Duration(r.WaitMs)*time.Millisecond > sender.MaxRemoteWait {
		t.Fatal("invalid poll or poll before enabled state export")
	}
	s.polls++
	// Snapshot now, as if the long poll has expired. The test can delay
	// delivery after this point without blocking the other wire requests.
	got, err := s.local.RemoteChanges(t.Context(), r.KnownRevision, 0)
	if err != nil {
		t.Fatal(err)
	}
	out := &api.TelemetryRemoteChanges{Revision: got.Revision, LogRequested: got.LogRequest != "", LogRequestChangeId: got.LogRequest}
	for _, c := range got.Changes {
		out.Changes = append(out.Changes, &api.TelemetryRemoteChange{Id: c.ID, N: c.N, Kid: c.Kid, Iat: c.Iat, SettingsJson: string(c.Settings), ActionsJson: string(c.Actions)})
	}
	return out
}

func (s *signedOwnerPeer) respond(t *testing.T, f standFrame) {
	t.Helper()
	switch r := f.in.(type) {
	case *api.TelemetryRestoreStateRequest:
		if s.restores != 0 || s.registrations != 0 {
			t.Fatal("multiple service starts")
		}
		s.ownerPeer.respond(t, f)
		s.restores++
	case *api.TelemetrySetDeviceRequest:
		if s.restores != 1 || s.registrations == 0 && len(r.Subscriptions) != 1 {
			t.Fatal("device before restore or unexpected initial roster")
		}
		var subs []telemetry.Subscription
		for _, sub := range r.Subscriptions {
			subs = append(subs, telemetry.Subscription{URL: sub.Url, HWID: sub.Hwid})
		}
		s.local.S.SetSubscriptions(subs)
		s.ownerPeer.respond(t, f)
	case *api.TelemetryExportStateRequest:
		if s.registrations == 0 {
			t.Fatal("export before device")
		}
		s.ownerPeer.respond(t, f)
		if r.KnownRevision == -1 && r.WaitMs == 0 && s.device.Enabled() && s.parked != f.id {
			s.enabledExports++
		}
	case *api.TelemetryRemoteChangesRequest:
		s.reply(t, f.id, s.pollReply(t, f))
	case *api.TelemetryRemoteChangeResultRequest:
		if s.polls == 0 || !s.device.Enabled() || s.result != nil && !proto.Equal(s.result, r) {
			t.Fatal("unexpected or changed result")
		}
		s.answers++
		s.result = r
		if s.drop > 0 {
			s.drop--
			s.frame(t, f.id, 1, 0, nil)
			return
		}
		err := s.local.RemoteChangeResult(sender.RemoteResult{ChangeID: r.ChangeId, Status: r.Status, Reasons: r.Reasons, Skipped: r.Skipped, LogID: r.LogId})
		if err != nil {
			t.Fatal(err)
		}
		s.reply(t, f.id, &api.TelemetryRemoteChangeResultResponse{})
		s.wakeExport(t)
	case *api.TelemetrySendLogRequest:
		t.Fatal("selection attempted a log upload")
	default:
		s.ownerPeer.respond(t, f)
	}
}

func TestStandSessionDelivery(t *testing.T) {
	t.Run("acknowledged", func(t *testing.T) { exerciseSignedSession(t, 0) })
	t.Run("lost_answer", func(t *testing.T) { exerciseSignedSession(t, 3) })
}

func exerciseSignedSession(t *testing.T, drop int) {
	t.Helper()
	w, s := signedSessionFixture(t, telemetryOwnerDir(t))
	client, before, db := w.telemetry, w.list, w.source.DB
	if before.view.Selection.Stored.Kind != routing.ChoiceServer {
		t.Fatal("missing initial fixed choice")
	}
	s.drop = drop
	ctx, stop := context.WithCancel(t.Context())
	var workers sync.WaitGroup
	workers.Go(func() { w.serve(ctx, nil, nil, nil, 3) })
	defer func() { stop(); workers.Wait() }()

	// No direct applier, separate service, or simulated notification. The
	// same stream must carry both the initial consent and the signed claim.
	first := s.awaitPoll(t)
	signed := s.selectChange(t, "")
	payload := s.pollReply(t, first)
	consent := client.RemoteConsent()
	if consent == nil || len(payload.Changes) != 1 || payload.LogRequested {
		t.Fatal("poll before consent or invalid payload")
	}
	id := payload.Changes[0].Id
	s.reply(t, first.id, payload)
	s.untilSession(t, func() bool { return s.answers >= max(1, drop) && client.View().Alert != nil })
	alert := client.View().Alert
	if alert == nil || alert.Seq <= 0 || alert.Entry == nil || alert.Entry.Status != remote.StatusApplied {
		t.Fatal("missing applied alert")
	}

	if drop != 0 {
		// All attempts failed before the sender accepted the answer. Let
		// the service read the still-pending claim on its next real poll.
		retry := s.awaitPoll(t)
		repeated := s.pollReply(t, retry)
		if retry.in.(*api.TelemetryRemoteChangesRequest).KnownRevision != payload.Revision ||
			!proto.Equal(payload, repeated) || s.answers != drop {
			t.Fatal("claim or known revision changed on retry")
		}
		var writes int64
		if err := db.QueryRowContext(t.Context(), "SELECT total_changes()").Scan(&writes); err != nil {
			t.Fatal(err)
		}
		s.reply(t, retry.id, repeated)
		s.untilSession(t, func() bool { return s.answers > drop })
		var after int64
		if err := db.QueryRowContext(t.Context(), "SELECT total_changes()").Scan(&after); err != nil || after != writes {
			t.Fatal("duplicate database write", err)
		}
	}
	r := s.result
	if s.answers != drop+1 || r == nil || r.ChangeId != id || r.Status != remote.StatusApplied || len(r.Reasons) != 0 || r.LogId != "" ||
		!slices.Equal(r.Skipped, []string{"select_server:service_off"}) {
		t.Fatal("unexpected selection result")
	}
	if current := client.View().Alert; current == nil || current.Seq != alert.Seq || client.RemoteConsent() != consent {
		t.Fatal("duplicate notification or changed registration")
	}

	// Re-offer the exact signed envelope while acknowledging the one
	// result event. The sender must retain a single completed history row.
	again := selectionSync(t, s.local, s.cfg, signed, 1, remote.StatusApplied, "")
	s.wakeExport(t)
	history := s.local.S.RemoteHistory()
	if len(again.Changes) != 0 || len(history) != 1 || history[0].ChangeID != id || history[0].Status != remote.StatusApplied {
		t.Fatal("completed change was offered again")
	}
	client.Command("telemetryhistory", nil)
	s.untilSession(t, func() bool {
		v := client.View()
		return v.Entry != nil && v.Entry.Status == remote.StatusApplied && v.Position == 1 && v.Count == 1
	})
	stop()
	workers.Wait()

	v := changeView(t, w, id)
	if v.Alert != nil || v.HistoryError || v.Entry == nil || v.Entry.When == "" ||
		!slices.ContainsFunc(v.Entry.Lines, func(l telemetryclient.Line) bool {
			return l.Key == remote.ActionSelectServer && l.Skipped == remote.ResultServiceOff
		}) {
		t.Fatal("missing or duplicate selection history")
	}
	fresh, err := w.source.load(t.Context(), nil)
	if err != nil || fresh.generation != before.generation+1 || fresh.view.Selection.Stored != routing.AutoChoice() ||
		fresh.view.Selection != w.list.view.Selection || fresh.settings != w.list.settings || w.batch.roster.eligibility == nil ||
		w.batch.roster.eligibility.revision != fresh.generation || w.state.Phase != "ready" || w.cancel != nil || w.choiceDone != nil ||
		s.registrations != 1 || s.uploads != 0 || len(s.scores)+len(s.updates)+len(s.repairs) != 0 || s.answers != drop+1 {
		t.Fatal("expected one disconnected selection and no other work", err)
	}
	closeStandOwner(t, w, s.ownerPeer)
	if consent.Err() == nil || client.RemoteConsent() != nil || s.ctx.Err() == nil {
		t.Fatal("live authorization after shutdown")
	}
}
