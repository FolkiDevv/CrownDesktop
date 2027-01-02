package desktop

import (
	"context"
	"slices"
	"sync"
	"testing"

	"ThroneCore/crown/desktop/routing"
	"google.golang.org/protobuf/proto"
)

// Lose all three acknowledgements and terminate this owner. The next
// owner must restore the device and pending claim from the saved export
// and use the persisted answer without touching the choice again.
func TestStandSessionRestart(t *testing.T) {
	dir := telemetryOwnerDir(t)
	w, s := signedSessionFixture(t, dir)
	before, client := w.list, w.telemetry
	s.drop = 3
	start := func(owner *profileWindow) func() {
		ctx, cancel := context.WithCancel(t.Context())
		var workers sync.WaitGroup
		workers.Go(func() { owner.serve(ctx, nil, nil, nil, 3) })
		return func() { cancel(); workers.Wait() }
	}
	stop := start(w)
	defer stop()
	first := s.awaitPoll(t)
	s.selectChange(t, "")
	claim := s.pollReply(t, first)
	pairs := s.device.Pairs()
	if len(pairs) != 1 || len(claim.Changes) != 1 {
		t.Fatal("missing initial pair or claim")
	}
	s.reply(t, first.id, claim)
	s.untilSession(t, func() bool { return s.answers == 3 && client.View().Alert != nil })
	stop()
	if w.list.generation != before.generation+1 || w.list.view.Selection.Stored != routing.AutoChoice() {
		t.Fatal("first owner did not save its choice")
	}
	closeStandOwner(t, w, s.ownerPeer)

	next := clientFixture(t, dir)
	if next.list.generation != before.generation+1 || next.list.view.Selection.Stored != routing.AutoChoice() {
		t.Fatal("choice missing after restart")
	}
	writes := reconnectWrites(t, next)
	next, peer := attachSignedSession(t, next)
	finish := start(next)
	defer finish()
	pending := peer.awaitPoll(t)
	restored := peer.pollReply(t, pending)
	if peer.restores != 1 || peer.registrations != 1 || !slices.Equal(peer.restored, pairs) || !slices.Equal(peer.device.Pairs(), pairs) ||
		len(restored.Changes) != 1 || !proto.Equal(restored.Changes[0], claim.Changes[0]) {
		t.Fatal("restart lost the restored pair or claim")
	}
	peer.reply(t, pending.id, restored)
	peer.untilSession(t, func() bool { return peer.answers == 1 })
	// A subsequent poll is a barrier after the replay and its notice decision.
	after := peer.awaitPoll(t)
	if len(peer.pollReply(t, after).Changes) != 0 {
		t.Fatal("result still pending after restart")
	}
	finish()
	if !proto.Equal(s.result, peer.result) || next.telemetry.View().Alert != nil || next.list.generation != before.generation+1 ||
		next.list.view.Selection.Stored != routing.AutoChoice() || reconnectWrites(t, next) != writes || peer.answers != 1 {
		t.Fatal("replay changed the choice, answer or notification")
	}
	closeStandOwner(t, next, peer.ownerPeer)
}
