package desktop

import (
	"bytes"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"ThroneCore/crown/api"
	store "ThroneCore/crown/desktop/telemetry"
	"ThroneCore/crown/telemetry"
)

// Start after the trust boundary. The owner uses real in-memory SQLite
// and its private client. The other end has only a local switch, no sender.
func TestProviderShutdown(t *testing.T) {
	for _, kind := range []string{"unregistered", "quit", "worker-cancel", "applied", "survivor", "no-export", "peer-canceled", "authority-lost", "changed", "rollback", "abrupt"} {
		t.Run(kind, func(t *testing.T) {
			survivor := kind == "survivor"
			x := providerOwner(t, !survivor)
			w := x.profileWindow
			const second = "http://one.example.test/sub/b"
			if survivor {
				w.browser.close()
				l := w.source.library
				l.options.AllowURL = func(raw string) bool { return raw == ownerURL || raw == second }
				ownerReply(w, ownerNext, "", libB)
				rev := w.list.generation
				l.identity = func(version, id int64, raw string) http.Header {
					if version == rev && id == 3 && raw == second {
						return http.Header{"X-Hwid": {ownerNext}}
					}
					return nil
				}
				l.peer.decision = func(version, id int64, raw string) (peerDecision, string) {
					if version != rev+1 && version != rev+2 {
						return 0, ""
					}
					if id == 1 && raw == ownerURL {
						return peerGranted, ownerFirst
					}
					if id == 3 && raw == second {
						return peerGranted, ownerNext
					}
					return 0, ""
				}
				importText(t, w, second)
				w.browse(t.Context(), "sources", 0)
			}
			original := w.list.generation
			owner := w.peer
			local, remote := net.Pipe()
			pair := &telemetryPair{peer: remote, exited: make(chan struct{})}
			pair.telemetryPipe = startTelemetryPipe(owner.ctx, local, pair.exited, func() { pair.reaped.Add(1) })
			t.Cleanup(func() { pair.close(); remote.Close(); pair.stopped(t) })
			cfg := telemetry.Std().Config()
			newSwitch := func() *telemetry.Telemetry {
				return telemetry.NewAt(cfg, time.Now, func() int64 { return 123 }, func() telemetry.NetContext { return telemetry.NetContext{} })
			}
			p := &ownerPeer{telemetryPair: pair, frames: make(chan standFrame), device: newSwitch()}
			go p.readFrames()
			files := store.Dir(filepath.Join(t.TempDir(), "fake"))
			owner.files = files
			w.acceptTelemetryPeer(p.telemetryPipe)
			if kind == "unregistered" {
				// The pipe exists, but RestoreState is still in flight. Never
				// wait for first registration with the superseded roster.
				select {
				case f := <-p.frames:
					if _, ok := f.in.(*api.TelemetryRestoreStateRequest); !ok {
						t.Fatal("expected initial restore")
					}
				case <-time.After(4 * time.Second):
					t.Fatal("restore timeout")
				}
				providerSend(t, w, "confirm_remove_source", providerAsk(t, w))
				r := protectionReceive(t, w.choiceDone)
				if r.err != nil || r.removed == nil || r.removed.peer != owner {
					t.Fatal("missing commit")
				}
				held := make(chan choiceResult, 1)
				held <- r
				w.choiceDone = held
				w.stopChoice()
				w.closeClient()
				pair.stopped(t)
				if owner.revision != original || len(owner.members) != 1 || owner.ctx.Err() == nil {
					t.Fatal("shutdown waited for startup")
				}
				return
			}
			// Hold the background export. Only an immediate save can prove the change.
			register := func(f standFrame, want []telemetry.Subscription) {
				t.Helper()
				r, ok := f.in.(*api.TelemetrySetDeviceRequest)
				if !ok || len(r.Subscriptions) != len(want) {
					t.Fatal("wrong roster size")
				}
				for i, s := range r.Subscriptions {
					if s.Url != want[i].URL || s.Hwid != want[i].HWID {
						t.Fatal("wrong identity")
					}
				}
				p.registrations++
				p.reply(t, f.id, &api.TelemetrySetDeviceResponse{Enabled: p.device.SetDevice(want, telemetry.Device{AppVersion: r.AppVersion})})
			}
			limit := time.After(4 * time.Second)
			for w.telemetry.View().Mode != "enabled" || p.parked == 0 {
				select {
				case <-limit:
					t.Fatal("initial registration timeout")
				case <-w.telemetry.Changed():
				case f, ok := <-p.frames:
					if !ok {
						t.Fatal("initial disconnect")
					}
					switch f.in.(type) {
					case *api.TelemetrySetDeviceRequest:
						register(f, peerSubscriptions(owner.members))
					case *api.TelemetryRestoreStateRequest, *api.TelemetryStatusRequest, *api.TelemetryExportStateRequest, *api.TelemetryRemoteHistoryRequest:
						p.respond(t, f)
					default:
						t.Fatal("unexpected method")
					}
				}
			}
			load := func(name string) []byte {
				t.Helper()
				data, err := files.Load(name)
				if err != nil {
					t.Fatal("missing local state")
				}
				return data
			}
			before := load(store.StateFile)
			if !p.device.Enabled() || p.registrations != 1 || string(load("consent.intent")) != "v1 active" {
				t.Fatal("initial export missing")
			}
			token := providerAsk(t, w)
			if kind == "rollback" {
				if _, err := w.source.DB.Exec("CREATE INDEX reject_revision ON crown_library(json(CASE WHEN revision>3 THEN 'invalid' ELSE '{}' END))"); err != nil {
					t.Fatal("rollback setup")
				}
			}
			providerSend(t, w, "confirm_remove_source", token)
			r := protectionReceive(t, w.choiceDone)
			if kind == "rollback" {
				if r.err == nil || r.removed != nil {
					t.Fatal("expected rollback")
				}
			} else if r.err != nil || r.removed == nil || r.removed.peer != owner {
				t.Fatal("missing committed result")
			}
			// Deterministically select the activation before the worker hands its
			// committed result back. No renderer or process is launched.
			held := make(chan choiceResult, 1)
			w.choiceDone = held
			switch kind {
			case "worker-cancel":
				w.cancelChoice()
			case "peer-canceled":
				owner.cancel()
			case "authority-lost":
				w.source.library.peer = refusingPeer()
			case "changed":
				if _, err := w.source.DB.Exec("UPDATE crown_records SET records=CAST(records||' ' AS BLOB)"); err != nil {
					t.Fatal("change setup")
				}
			case "applied":
				w.finishChoice(r)
				w.scheduleAfterCommit(t.Context(), r.removed)
			case "abrupt":
				w.cancelChoice()
				w.choiceDone, w.cancelChoice = nil, nil
			}
			actions := make(chan activation, 1)
			ack := make(chan struct{})
			actions <- activation{action: "QUIT", ack: ack}
			if w.serve(t.Context(), nil, actions, nil, 3) {
				t.Fatal("unexpected renderer replacement")
			}
			select {
			case <-ack:
			default:
				t.Fatal("missing QUIT")
			}
			if w.choiceDone != nil {
				held <- r
			}
			var remaining []telemetry.Subscription
			if survivor {
				remaining = []telemetry.Subscription{{URL: second, HWID: ownerNext}}
			}
			done := make(chan struct{})
			go func() {
				defer close(done)
				defer w.closeClient()
				defer w.stopChoice()
				defer w.stopImport()
			}()
			limit = time.After(4 * time.Second)
			var exported bool
			for frames := p.frames; frames != nil; {
				select {
				case <-limit:
					t.Fatal("shutdown timeout")
				case f, ok := <-frames:
					if !ok {
						frames = nil
						continue
					}
					switch r := f.in.(type) {
					case *api.TelemetrySetDeviceRequest:
						register(f, remaining)
					case *api.TelemetryStatusRequest:
						p.reply(t, f.id, &api.TelemetryStatus{Enabled: p.device.Enabled()})
					case *api.TelemetryExportStateRequest:
						if r.WaitMs != 0 || r.KnownRevision != -1 {
							t.Fatal("unexpected export")
						}
						exported = true
						if kind != "no-export" {
							p.reply(t, f.id, p.state(t))
						}
					case *api.TelemetryRemoteHistoryRequest: // Keep history unanswered through exit.
					default:
						t.Fatal("optional work at shutdown")
					}
				}
			}
			select {
			case <-done:
			case <-limit:
				t.Fatal("owner failed to join")
			}
			pair.stopped(t)
			if owner.ctx.Err() == nil || w.choiceDone != nil || w.peer != nil || w.telemetry.View().Mode != "unavailable" {
				t.Fatal("owner remained active")
			}
			next, err := w.source.load(t.Context(), nil)
			if err != nil || next.generation != original+1 && kind != "rollback" || kind == "rollback" && next.generation != original {
				t.Fatal("wrong database revision")
			}
			after := load(store.StateFile)
			intent := string(load("consent.intent"))
			restored := newSwitch()
			if restored.RestoreState(after) != nil {
				t.Fatal("invalid local export")
			}
			switch kind {
			case "quit", "worker-cancel", "applied", "survivor":
				if !exported || p.registrations != 2 || bytes.Equal(before, after) || savedSwitchOn(t, restored) != survivor || w.list.generation != next.generation {
					t.Fatal("missing local reconciliation")
				}
				if survivor {
					if intent != "v1 active" || !slices.Equal(restored.Pairs(), telemetry.Identities(remaining, cfg.DomainHashes)) {
						t.Fatal("wrong survivor")
					}
				} else if intent != "v1 inactive" {
					t.Fatal("withdrawal fence not completed")
				}
			case "no-export":
				if !exported || p.registrations != 2 || intent != "v1 revoking" || !bytes.Equal(before, after) {
					t.Fatal("uncertain export fence")
				}
			default:
				if exported || p.registrations != 1 || intent != "v1 active" || !bytes.Equal(before, after) {
					t.Fatal("unproved withdrawal")
				}
			}
			if kind == "abrupt" || kind == "quit" || kind == "peer-canceled" {
				fresh := &profileWindow{list: next, source: w.source}
				fresh.prepareTelemetryPeer(t.Context())
				defer fresh.closeClient()
				fresh.scheduleRefresh(t.Context())
				if len(next.view.Servers.Subscriptions) != 0 || len(next.requestIdentities) != 0 || fresh.peer == nil || fresh.peer.active || fresh.peer.ready != nil || len(fresh.peer.members) != 0 {
					t.Fatal("reconstructed authority")
				}
			}
		})
	}
}

// Probe a disposable copy with an empty roster. Only a previously active
// switch will produce a withdrawal. The persisted state is untouched.
func savedSwitchOn(t *testing.T, restored *telemetry.Telemetry) bool {
	t.Helper()
	if restored.DeviceSet() || restored.Enabled() {
		t.Fatal("restore activated device")
	}
	active := false
	restored.SetHooks(func(change telemetry.Transition) { active = change == telemetry.TurnedOff }, nil)
	restored.SetDevice(nil, telemetry.Device{})
	return active
}
