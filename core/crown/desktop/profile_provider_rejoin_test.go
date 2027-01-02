package desktop

import (
	"bytes"
	"context"
	"encoding/binary"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"ThroneCore/crown/api"
	store "ThroneCore/crown/desktop/telemetry"
	"ThroneCore/crown/desktop/telemetryclient"
	"ThroneCore/crown/subscription"
	"ThroneCore/crown/telemetry"
	"google.golang.org/protobuf/proto"
)

// The synthetic peer has prepared the requested state before the owner
// accepts QUIT. Release it independently while the owner drains its workers.
func TestResponsiveRejoin(t *testing.T) {
	for _, kind := range []string{"remove", "suspend", "two-edits", "peer-canceled", "authority-lost", "identity-lost", "stale-revision", "silent"} {
		t.Run(kind, func(t *testing.T) {
			x := providerOwner(t, true)
			w := x.profileWindow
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
			suspend := kind == "suspend"
			if suspend {
				x.rev++
				x.decision, x.expected = peerRevoked, ""
				w.toggleSource(t.Context(), pageChange{sourceID: w.sourceView().ID, disable: true})
			} else {
				providerSend(t, w, "confirm_remove_source", providerAsk(t, w))
			}
			result := protectionReceive(t, w.choiceDone)
			if result.err != nil || !result.sourcesChanged || !suspend && (result.removed == nil || result.removed.peer != owner) {
				t.Fatal("commit")
			}
			w.finishChoice(result)
			w.scheduleAfterCommit(t.Context(), result.removed)
			if owner.revision != original+1 || len(peerSubscriptions(owner.members)) != 0 || owner.ctx.Err() != nil {
				t.Fatal("missing withdrawal")
			}
			awaitExport := func() uint32 {
				t.Helper()
				for {
					select {
					case <-limit:
						t.Fatal("no withdrawal export")
					case f, ok := <-p.frames:
						if !ok {
							t.Fatal("unexpected closure")
						}
						switch r := f.in.(type) {
						case *api.TelemetrySetDeviceRequest:
							if p.registrations != 1 {
								t.Fatal("device before withdrawal export")
							}
							register(f, nil)
						case *api.TelemetryStatusRequest:
							p.reply(t, f.id, &api.TelemetryStatus{})
						case *api.TelemetryExportStateRequest:
							if r.WaitMs == 0 {
								return f.id
							}
						default:
							t.Fatal("unexpected RPC during transition")
						}
					}
				}
			}
			first := awaitExport()
			if string(load("consent.intent")) != "v1 revoking" {
				t.Fatal("missing fence")
			}
			w.browser.close()
			var id int64
			if w.source.DB.QueryRow("SELECT json_extract(records,'$.next_id') FROM crown_records WHERE id=1").Scan(&id) != nil || id <= 1 {
				t.Fatal("missing roster index")
			}
			target := ownerURL
			if suspend {
				target = "http://one.example.test/sub/b"
			}
			l := w.source.library
			l.options.AllowURL = func(raw string) bool { return raw == ownerURL || raw == target }
			// The fresh fetch has a distinct revision, committed group and identity.
			grant := func(rev int64, hwid string) {
				ownerReply(w, hwid, "", libA)
				l.identity = func(version, group int64, raw string) http.Header {
					if version == rev && group == id && raw == target {
						return http.Header{"X-Hwid": {hwid}}
					}
					return nil
				}
				l.peer.decision = func(version, group int64, raw string) (peerDecision, string) {
					if version != rev+1 {
						return 0, ""
					}
					if group == id && raw == target {
						return peerGranted, hwid
					}
					if suspend && group == 1 && raw == ownerURL {
						return peerRevoked, ""
					}
					return 0, ""
				}
			}
			grant(original+1, ownerNext)
			importText(t, w, target)
			verify := func(rev int64, hwid string) []telemetry.Subscription {
				t.Helper()
				subs := peerSubscriptions(owner.members)
				if w.list.generation != rev || owner.revision != rev || owner.ctx.Err() != nil || len(subs) != 1 || subs[0].HWID != hwid || subs[0].URL != target {
					t.Fatal("rejoin not accepted")
				}
				return subs
			}
			subs := verify(original+2, ownerNext)
			second := awaitExport()
			p.reply(t, first, p.state(t)) // reply to the already canceled read
			if kind == "two-edits" {
				const fresh = "SYNTHETIC00003"
				grant(original+2, fresh)
				w.beginImport(t.Context(), subscription.Plan{}, id)
				importWait(t, w)
				subs = verify(original+3, fresh)
				p.reply(t, second, p.state(t))
				second = awaitExport()
			}
			if !bytes.Equal(before, load(store.StateFile)) || string(load("consent.intent")) != "v1 revoking" || p.registrations != 2 {
				t.Fatal("lost order")
			}
			invalid := false
			switch kind {
			case "peer-canceled":
				invalid = true
				owner.cancel()
			case "authority-lost":
				invalid = true
				l.peer = refusingPeer()
			case "identity-lost":
				invalid = true
				w.list.requestIdentities = nil
			case "stale-revision":
				invalid = true
				if _, err := w.source.DB.Exec("UPDATE crown_library SET revision=revision+1"); err != nil {
					t.Fatal("revision setup")
				}
			case "silent":
				invalid = true
			}
			snapshot := p.state(t)
			packet := func(id uint32, v proto.Message) []byte {
				b, err := proto.Marshal(v)
				if err != nil {
					t.Fatal("encode")
				}
				h := binary.LittleEndian.AppendUint32(nil, id)
				h = binary.LittleEndian.AppendUint32(append(h, 0), uint32(len(b)))
				return append(h, b...)
			}
			queued := packet(second, snapshot)
			ack := make(chan struct{})
			actions := make(chan activation, 1)
			actions <- activation{action: "QUIT", ack: ack}
			type observation struct {
				served bool
				extra  int
			}
			observed := make(chan observation, 1)
			go func() {
				var report observation
				defer func() { observed <- report }()
				select {
				case <-ack:
				case <-time.After(3 * time.Second):
					return
				}
				if kind == "silent" {
					return
				}
				time.Sleep(35 * time.Millisecond)
				remote.SetWriteDeadline(time.Now().Add(time.Second))
				_, err := remote.Write(queued)
				if err != nil {
					return
				}
				report.served = true
				for f := range p.frames {
					if _, ok := f.in.(*api.TelemetryRemoteHistoryRequest); !ok {
						report.extra++
						return
					}
					if _, err := remote.Write(packet(f.id, &api.TelemetryRemoteHistory{})); err != nil {
						return
					}
				}
			}()
			if w.serve(t.Context(), nil, actions, nil, 3) {
				t.Fatal("quit")
			}
			start := time.Now()
			w.stopChoice()
			w.closeClient()
			elapsed := time.Since(start)
			pair.stopped(t)
			var seen observation
			select {
			case seen = <-observed:
			case <-limit:
				t.Fatal("dispatcher timeout")
			}
			if seen.extra != 0 || elapsed > 2500*time.Millisecond || owner.ctx.Err() == nil || w.telemetry.Registered() {
				t.Fatal("work after stop")
			}
			state := load(store.StateFile)
			phase := string(load("consent.intent"))
			rested := newSwitch()
			if rested.RestoreState(state) != nil {
				t.Fatal("restore")
			}
			// Separate synthetic client tests whether the existing journal admits
			// the next independently authorized session with the latest identity.
			next := newSwitch()
			fresh := telemetryclient.New(t.Context(), telemetryclient.Options{IsolatedStand: true, Files: files, Device: owner.policy.device, Subscriptions: subs, Call: func(ctx context.Context, method string, in, out proto.Message) error {
				switch method {
				case "CrownTelemetryRestoreState":
					return next.RestoreState(in.(*api.TelemetryRestoreStateRequest).State)
				case "CrownTelemetrySetDevice":
					req := in.(*api.TelemetrySetDeviceRequest)
					if len(req.Subscriptions) != 1 || req.Subscriptions[0].Hwid != subs[0].HWID || req.Subscriptions[0].Url != subs[0].URL {
						t.Error("wrong restart identity")
						return context.Canceled
					}
					out.(*api.TelemetrySetDeviceResponse).Enabled = next.SetDevice(subs, telemetry.Device{AppVersion: req.AppVersion})
				case "CrownTelemetryStatus":
					out.(*api.TelemetryStatus).Enabled = next.Enabled()
				case "CrownTelemetryExportState":
					req := in.(*api.TelemetryExportStateRequest)
					s := out.(*api.TelemetryState)
					var e error
					s.Revision, s.State, e = next.ExportState(ctx, req.KnownRevision, time.Duration(req.WaitMs)*time.Millisecond)
					return e
				case "CrownTelemetryRemoteHistory":
				case "CrownTelemetryRemoteChanges":
					<-ctx.Done()
					return ctx.Err()
				default:
					t.Error("unexpected optional work")
					return context.Canceled
				}
				return nil
			}})
			defer fresh.Close()
			for fresh.View().Mode == "loading" {
				select {
				case <-fresh.Changed():
				case <-fresh.Done():
				case <-limit:
					t.Fatal("restart timeout")
				}
			}
			rejoined := fresh.View().Mode == "enabled" && fresh.Registered() && slices.Equal(next.Pairs(), telemetry.Identities(subs, cfg.DomainHashes))
			oldEnabled := savedSwitchOn(t, rested)
			t.Logf("OBS answered=%t old_enabled=%t rejoined=%t ms=%d", seen.served, oldEnabled, rejoined, elapsed.Milliseconds())
			if invalid {
				if phase != "v1 revoking" || !bytes.Equal(before, state) || rejoined || next.DeviceSet() {
					t.Fatal("unconfirmed restart")
				}
				return
			}
			if !seen.served || oldEnabled || phase != "v1 inactive" || bytes.Equal(before, state) || !rejoined {
				t.Fatal("responsive withdrawal lost")
			}
		})
	}
}
