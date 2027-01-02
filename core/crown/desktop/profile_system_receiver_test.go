package desktop

import (
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"ThroneCore/crown/api"
	store "ThroneCore/crown/desktop/telemetry"
	"ThroneCore/crown/desktop/telemetryclient"
	"ThroneCore/crown/telemetry"
	"google.golang.org/protobuf/proto"
)

// Use the owner-only linker fixture. The Qt lock, private library and
// telemetry state are reopened on disk. Both transports are net.Pipe.
func TestSystemReceiverReopen(t *testing.T) {
	w := linkedDeviceWindow(t)
	dir := w.source.systemDir
	expected := systemTestFacts().hardwareID()
	var reads atomic.Int32
	opts := systemTestOwner(t, w, func() (deviceFacts, error) {
		reads.Add(1)
		return systemTestFacts(), nil
	}, func(r, id int64, raw string) bool {
		return r > 0 && id == 1 && raw == ownerURL
	})
	root := filepath.Dir(opts.upgrade.session.ConfigDir)
	ref := opts.upgrade.point.Reference()
	var prior acceptedRequestIdentity
	for i, body := range []string{libA, libB} {
		if i != 0 {
			opts.upgrade = upgradeFlowOpen(t, root, ref)
			w = repairFixture(t, dir)
		}
		rev := w.list.generation
		opts.peer.decision = func(r, id int64, raw string) (peerDecision, string) {
			if r != rev+1 || id != 1 || raw != ownerURL {
				return 0, ""
			}
			return peerGranted, expected
		}
		src, err := NewLibrarySource(t.Context(), w.source.DB, nil, opts)
		qtClientOK(t, err)
		w.source.library = src.library
		if i != 0 && (prior.revision != rev || prior.stillAllowed(src.library, rev) || prior.source.allow(rev, 1, ownerURL, expected)) {
			t.Fatal("reopening reused a previous lock or request")
		}
		if len(w.list.requestIdentities) != 0 || reads.Load() != int32(i) {
			t.Fatal("identity appeared before the authorized fetch")
		}
		// The HTTP fixture rejects a missing, different or repeated X-Hwid.
		ownerReply(w, expected, "", body)
		src.library.identity = nil
		importText(t, w, ownerURL)
		group := ownerState(t, w).Groups[0]
		a := w.list.requestIdentities[1]
		if !group.TriedAt.IsZero() || w.list.generation != rev+1 || a.revision != rev+1 || a.custom ||
			a.source == nil || a.source != src.library.peer.source || a.source.system == nil ||
			a.request != (telemetry.Subscription{URL: ownerURL, HWID: expected}) || w.peer != nil {
			t.Fatal("missing fresh committed system identity")
		}
		systemReceiverHandoff(t, w, expected, i != 0)
		qtClientOK(t, w.source.DB.Close())
		qtClientOK(t, opts.upgrade.session.Close())
		if a.stillAllowed(src.library, rev+1) || reads.Load() != int32(i+1) {
			t.Fatal("closed identity remained valid or was read more than once")
		}
		prior = a
	}
}

// Supply only the result of a synthetic handshake. As in the repository
// tests, do not call serve or install a successful launch authority.
func systemReceiverHandoff(t *testing.T, w *profileWindow, expected string, reopened bool) {
	t.Helper()
	w.telemetry = telemetryclient.New(t.Context(), telemetryclient.Options{})
	w.prepareTelemetryPeer(t.Context())
	p := w.peer
	if p == nil {
		t.Fatal("private peer not prepared")
	}
	defer func() {
		p.cancel()
		p.wg.Wait()
		w.telemetry.Close()
	}()
	groups, ok := w.committedPeerGroups()
	if !ok {
		t.Fatal("no verified SQL projection")
	}
	p.revision = w.list.generation
	p.members, ok = w.peerRoster(p.revision, groups)
	if !ok || len(p.members) != 1 {
		t.Fatal("missing approved subscription")
	}
	p.ready = make(chan *telemetryPipe)
	p.files = store.Dir(filepath.Join(w.source.systemDir, "telemetry-peer"))
	receiver := &ownerPeer{
		telemetryPair: telemetryEndpoints(t), frames: make(chan standFrame),
		device: telemetry.NewAt(telemetry.Std().Config(), time.Now, func() int64 { return 123 }, func() telemetry.NetContext { return telemetry.NetContext{} }),
	}
	go receiver.readFrames()
	w.finishTelemetryLaunch(receiver.telemetryPipe)
	if !p.active || p.ready != nil {
		t.Fatal("owner rejected the verified handoff")
	}
	want := []telemetry.Identity{{Sub: telemetry.SubHash("a"), HWID: expected}}
	limit := time.After(3 * time.Second)
	restored := false
	for receiver.registrations == 0 {
		select {
		case <-limit:
			t.Fatal("missing registration")
		case f, open := <-receiver.frames:
			if !open {
				t.Fatal("receiver closed before registration")
			}
			switch r := f.in.(type) {
			case *api.TelemetryRestoreStateRequest:
				if restored || (len(r.State) != 0) != reopened {
					t.Fatal("unexpected state restore")
				}
				receiver.respond(t, f)
				restored = true
			case *api.TelemetrySetDeviceRequest:
				req := &api.TelemetrySetDeviceRequest{AppVersion: "synthetic", Subscriptions: []*api.TelemetrySubscription{{Url: ownerURL, Hwid: expected}}}
				if !restored || !proto.Equal(r, req) || reopened && !slices.Equal(receiver.restored, want) || !reopened && len(receiver.restored) != 0 {
					t.Fatal("wrong wire identity, repeated subscription or stale state")
				}
				sub := r.Subscriptions[0]
				enabled := receiver.device.SetDevice([]telemetry.Subscription{{URL: sub.Url, HWID: sub.Hwid}}, telemetry.Device{AppVersion: r.AppVersion})
				receiver.registrations++
				receiver.reply(t, f.id, &api.TelemetrySetDeviceResponse{Enabled: enabled})
			default:
				t.Fatal("unrelated method before registration")
			}
		}
	}
	// The common responder rejects any further registration for this URL.
	receiver.until(t, w, func(v telemetryclient.View) bool {
		return v.Mode == "enabled" && v.Runner && receiver.parked != 0
	})
	run := w.telemetry.RunScores()
	w.refreshCommittedPeer()
	if !w.telemetry.Registered() || run == nil || run != w.telemetry.RunScores() || p.ctx.Err() != nil ||
		receiver.registrations != 1 || !slices.Equal(receiver.device.Pairs(), want) || w.telemetry.View().CanSend {
		t.Fatal("duplicate refresh changed authority or the receiver registered the wrong pair")
	}
}
