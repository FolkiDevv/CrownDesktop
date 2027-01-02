package desktop

import (
	"context"
	"slices"
	"sync"
	"testing"

	"ThroneCore/crown/desktop/routing"
	"ThroneCore/crown/telemetry"
	"ThroneCore/crown/telemetry/remote"
)

// Apply the supported part of the settings and an automatic selection
// in the same checked change. The Simple owner must keep its DNS policy.
func TestStandSessionSettings(t *testing.T) {
	w, s := signedSessionFixture(t, telemetryOwnerDir(t))
	before, client := w.list, w.telemetry
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	wg.Go(func() { w.serve(ctx, nil, nil, nil, 3) })
	defer func() { cancel(); wg.Wait() }()
	first := s.awaitPoll(t)
	pair := telemetry.Identity{Sub: telemetry.SubHash("sub"), HWID: "SYNTHETIC00001"}
	change := settingsEnvelope(t, "{\"direct_dns\":\"local\",\"mtu\":1410,\"vpn_ipv6\":true}", &remote.Server{Auto: true}, pair)
	got := selectionSync(t, s.local, s.cfg, change, 0, "", "")
	if len(got.Changes) != 1 || got.LogRequest != "" {
		t.Fatal("expected a signed settings and selection change")
	}
	s.wakeExport(t)
	s.reply(t, first.id, s.pollReply(t, first))
	s.untilSession(t, func() bool { return s.answers > 0 && client.View().Alert != nil })
	want := []string{"direct_dns:unavailable", "select_server:service_off"}
	if s.answers != 1 || s.result.ChangeId != got.Changes[0].ID || s.result.Status != remote.StatusPartiallySkipped ||
		!slices.Equal(s.result.Skipped, want) || s.result.LogId != "" || client.View().Alert.Entry.Status != remote.StatusPartiallySkipped {
		t.Fatal("unexpected combined result")
	}
	cancel()
	wg.Wait()
	current, err := w.source.load(t.Context(), nil)
	if err != nil || current.generation != before.generation+2 || current.generation != w.list.generation ||
		current.protection.MTU != 1410 || !current.protection.IPv6 || current.view.Selection.Stored != routing.AutoChoice() ||
		!current.routes.same(before.routes.routePolicy) || w.state.Phase != "ready" || w.cancel != nil || s.registrations != 1 || s.uploads != 0 {
		t.Fatal("combined change did not preserve the profile", err)
	}
	closeStandOwner(t, w, s.ownerPeer)
}
