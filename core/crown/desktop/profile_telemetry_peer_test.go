package desktop

import (
	"bytes"
	"context"
	"crypto/sha256"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	store "ThroneCore/crown/desktop/telemetry"
	"ThroneCore/crown/desktop/telemetryclient"
	"ThroneCore/crown/subscription"
	"ThroneCore/crown/telemetry"
	"ThroneCore/gen"
	"google.golang.org/protobuf/proto"
)

func TestDesktopTelemetryPeerClosed(t *testing.T) {
	w := clientFixture(t, telemetryOwnerDir(t))
	if w.peer != nil || w.source.library.peer != nil || w.stand != nil || w.telemetry.RunScores() != nil {
		t.Fatal("default peer")
	}
	var missing telemetryPeerPolicy
	cfg := telemetry.Config{URL: "https://127.0.0.1:4141", DomainHashes: []string{telemetry.DomainHash("127.0.0.1")}}
	if missing.permits(cfg) {
		t.Fatal("missing policy")
	}
	p := telemetryPeerPolicy{pin: sha256.Sum256([]byte("test")), device: telemetry.Device{AppVersion: "test"},
		seal: func(context.Context, string, [32]byte, telemetry.Config) (telemetryPeerSeal, error) {
			return telemetryPeerSeal{}, os.ErrPermission
		},
		decision: func(int64, int64, string) (peerDecision, string) { return 0, "" },
	}
	if !p.permits(cfg) {
		t.Fatal("loopback configuration rejected before attestation")
	}
	for _, bad := range []telemetry.Config{{}, {URL: cfg.URL}, {URL: "https://example.invalid", DomainHashes: cfg.DomainHashes}, {URL: cfg.URL, DomainHashes: cfg.DomainHashes, Keys: []telemetry.Key{{Kid: "blocked"}}}} {
		if p.permits(bad) {
			t.Fatal("unsafe configuration")
		}
	}
	// The only authority in this test denies the launch before any file,
	// listener, process, state directory or RPC can be created.
	if p.serve(t.Context(), nil) == nil {
		t.Fatal("missing isolation")
	}
	if _, err := os.Lstat(filepath.Join(w.source.systemDir, "telemetry-peer")); !os.IsNotExist(err) {
		t.Fatal("default wrote storage")
	}
}

func TestDesktopTelemetryPeerWrongImage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "image")
	data := []byte("synthetic inert test data")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := pinnedTelemetryImage(path, sha256.Sum256(data)); err != nil {
		t.Fatal(err)
	}
	if _, err := pinnedTelemetryImage(path, sha256.Sum256([]byte("other"))); err == nil {
		t.Fatal("wrong pin")
	}
	if _, err := pinnedTelemetryImage(filepath.Dir(path), sha256.Sum256(data)); err == nil {
		t.Fatal("directory accepted")
	}
}

func TestDesktopTelemetryPeerWrongHandshake(t *testing.T) {
	for _, tc := range []struct {
		pid      int32
		elevated bool
	}{{42, false}, {41, true}} {
		local, other := net.Pipe()
		f := telemetryPair{peer: other}
		done := make(chan bool, 1)
		go func() { defer local.Close(); done <- telemetryHandshake(t.Context(), local, 41) }()
		if f.request(t, "IsPrivileged", &gen.EmptyReq{}) != 1 {
			t.Fatal("wrong first ID")
		}
		f.reply(t, 1, &gen.IsPrivilegedResponse{HasPrivilege: proto.Bool(tc.elevated), CorePid: proto.Int32(tc.pid)})
		if <-done {
			t.Fatal("accepted mismatched or elevated report")
		}
		other.Close()
	}
}

// Transport tests start after a synthetic committed fetch. The owner
// transaction tests separately exercise the producer over net.Pipe.
func committedPeerFixture(w *profileWindow) []subscription.Group {
	g := subscription.Group{ID: 1, URL: standSubscription, Host: "127.0.0.1", UpdatedAt: time.Unix(100, 0), Records: []subscription.Record{{ID: 2}}}
	w.source.library.options = LibraryOptions{AllowURL: func(raw string) bool { return raw == g.URL }}
	w.browser.replace([]subscription.Group{g})
	w.list.requestIdentities = map[int64]acceptedRequestIdentity{1: {group: 1, revision: w.list.generation, updatedAt: g.UpdatedAt, request: telemetry.Subscription{URL: g.URL, HWID: "SYNTHETIC00001"}}}
	return []subscription.Group{g}
}

// Exercise the post-handshake owner boundary only. There is deliberately
// no successful verifier, process launcher or OS endpoint in these tests.
func peerProjection(t *testing.T, root string, decision *peerDecision) (*profileWindow, *ownerPeer) {
	t.Helper()
	w := clientFixture(t, root)
	cfg := telemetry.Std().Config()
	if !syntheticBuild(cfg) {
		t.Skip("requires isolated loopback linker values")
	}
	ctx, cancel := context.WithCancel(t.Context())
	s := &profileTelemetryPeer{ctx: ctx, cancel: cancel, hashes: cfg.DomainHashes, files: store.Dir(filepath.Join(root, "telemetry-peer"))}
	s.policy.device = telemetry.Device{AppVersion: "1.0.0-pre.3", OSVersion: "lab", Model: "synthetic"}
	s.policy.decision = func(rev, id int64, raw string) (peerDecision, string) {
		if rev != w.list.generation || id != 1 || raw != standSubscription {
			return 0, ""
		}
		if *decision == peerGranted {
			return peerGranted, "SYNTHETIC00001"
		}
		return *decision, ""
	}
	w.peer = s
	var ok bool
	s.members, ok = w.peerRoster(w.list.generation, committedPeerFixture(w))
	if !ok {
		t.Fatal("missing test evidence")
	}
	p := &ownerPeer{telemetryPair: telemetryEndpoints(t), frames: make(chan standFrame), device: telemetry.NewAt(cfg, time.Now, func() int64 { return 123 }, func() telemetry.NetContext { return telemetry.NetContext{} })}
	p.device.SetHooks(func(change telemetry.Transition) {
		if change == telemetry.TurnedOff {
			p.farewells++
		}
	}, nil)
	go p.readFrames()
	w.acceptTelemetryPeer(p.telemetryPipe)
	t.Cleanup(func() { w.closeClient(); p.stopped(t) })
	return w, p
}

func TestDesktopTelemetryPeerRevocation(t *testing.T) {
	decision := peerGranted
	dir := telemetryOwnerDir(t)
	w, p := peerProjection(t, dir, &decision)
	p.until(t, w, func(v telemetryclient.View) bool { return v.Mode == "enabled" && v.Runner && p.parked != 0 })
	prior := w.telemetry.RunScores()
	if prior == nil || w.telemetry.View().CanSend {
		t.Fatal("wrong owner capabilities")
	}
	groups := []subscription.Group{{ID: 1, URL: standSubscription, UpdatedAt: time.Unix(100, 0)}}
	w.updateTelemetryPeer(w.list.generation, groups)
	if prior != w.telemetry.RunScores() {
		t.Fatal("duplicate refresh reset consent")
	}
	decision = peerRevoked
	w.updateTelemetryPeer(w.list.generation, groups)
	if w.telemetry.RunScores() != nil || w.telemetry.View().Runner {
		t.Fatal("revocation not synchronous")
	}
	w.finishedRun(prior, 100)
	p.until(t, w, func(v telemetryclient.View) bool { return v.Mode == "farewell" })
	if p.registrations != 2 || p.farewells != 1 || p.uploads != 0 || len(p.scores) != 0 {
		t.Fatal("unexpected dispatch")
	}
	data, err := w.peer.files.Load(store.StateFile)
	if err != nil || len(data) == 0 {
		t.Fatal("missing saved transition")
	}
	w.closeClient()
	p.stopped(t)
	if err = w.source.DB.Close(); err != nil {
		t.Fatal(err)
	}
	next, after := peerProjection(t, dir, &decision)
	after.until(t, next, func(v telemetryclient.View) bool { return v.Mode == "farewell" })
	if after.registrations != 1 || after.farewells != 0 || next.telemetry.RunScores() != nil {
		t.Fatal("replayed opt-out or stale score")
	}
}

func TestDesktopTelemetryPeerUnavailable(t *testing.T) {
	for _, reason := range []string{"lost", "empty", "invalid", "stale", "unknown", "archived"} {
		t.Run(reason, func(t *testing.T) {
			decision := peerGranted
			w, p := peerProjection(t, telemetryOwnerDir(t), &decision)
			p.until(t, w, func(v telemetryclient.View) bool { return v.Mode == "enabled" && p.parked != 0 })
			before, err := w.peer.files.Load(store.StateFile)
			if err != nil || len(before) == 0 {
				t.Fatal("missing state")
			}
			rev := w.list.generation
			groups := []subscription.Group{{ID: 1, URL: standSubscription, UpdatedAt: time.Unix(100, 0)}}
			switch reason {
			case "lost":
				p.peer.Close()
			case "empty":
				w.scheduleRefresh(t.Context())
			case "invalid":
				if _, err := w.source.DB.Exec("UPDATE crown_records SET records=x'00'"); err != nil {
					t.Fatal(err)
				}
				w.scheduleRefresh(t.Context())
			case "stale":
				w.updateTelemetryPeer(rev+1, groups)
			case "unknown":
				decision = 0
				w.updateTelemetryPeer(rev, groups)
			case "archived":
				w.browser.disabled = map[int64]bool{1: true}
				w.updateTelemetryPeer(rev, groups)
			}
			p.stopped(t)
			w.telemetry.Close()
			after, err := w.peer.files.Load(store.StateFile)
			if err != nil || !bytes.Equal(before, after) || w.telemetry.RunScores() != nil || w.telemetry.View().Mode != "unavailable" || p.farewells != 0 || p.registrations != 1 {
				t.Fatal("lost access changed consent")
			}
			if !w.runner.SendForRun([]byte(`{"op":"press"}`), nil) {
				t.Fatal("local game disabled")
			}
			if _, err = readInterfaceSettings(t.Context(), w.source.DB); err != nil {
				t.Fatal("settings unavailable")
			}
		})
	}
}

// No positive launch authority is installed. Exercise reservation and
// interruption before any executable lookup beyond the current process.
func TestDesktopTelemetryPeerLaunchExclusion(t *testing.T) {
	for _, reason := range []string{"vpn", "pending", "interrupted", "missing-pin", "untrusted", "ordinary"} {
		t.Run(reason, func(t *testing.T) {
			w := clientFixture(t, telemetryOwnerDir(t))
			cfg := telemetry.Std().Config()
			if !syntheticBuild(cfg) {
				t.Skip("requires isolated loopback linker values")
			}
			called := make(chan struct{}, 2)
			started := make(chan struct{})
			released := make(chan struct{})
			policy := telemetryPeerPolicy{pin: sha256.Sum256([]byte("inert")), device: telemetry.Device{AppVersion: "test"},
				decision: func(int64, int64, string) (peerDecision, string) { return peerGranted, "SYNTHETIC00001" },
				seal: func(ctx context.Context, _ string, _ [32]byte, _ telemetry.Config) (telemetryPeerSeal, error) {
					called <- struct{}{}
					if reason == "ordinary" {
						return telemetryPeerSeal{release: func() { close(released) }}, nil
					}
					if reason == "interrupted" || reason == "pending" {
						close(started)
						<-ctx.Done()
					}
					return telemetryPeerSeal{}, os.ErrPermission
				},
			}
			if reason == "missing-pin" {
				policy.pin = [32]byte{}
			}
			// A synthetic ordinary library, with no lab launcher or relay plan.
			w.source.library = &profileLibrary{options: LibraryOptions{AllowURL: func(raw string) bool { return raw == standSubscription }}, peer: &policy}
			w.prepareTelemetryPeer(t.Context())
			if reason == "vpn" {
				w.finished = make(chan error)
				defer func() { w.finished = nil }()
			}
			roster := committedPeerFixture(w)
			w.updateTelemetryPeer(w.list.generation, roster)
			if reason == "missing-pin" || reason == "vpn" {
				if w.peerReady() != nil || len(called) != 0 {
					t.Fatal("attempted launch")
				}
				return
			}
			if reason == "interrupted" || reason == "pending" {
				select {
				case <-started:
				case <-time.After(3 * time.Second):
					t.Fatal("preflight missing")
				}
				w.updateTelemetryPeer(w.list.generation, roster)
				if reason == "pending" {
					w.updateTelemetryPeer(w.list.generation, nil)
				} else {
					w.retireTelemetryPeer()
				}
			}
			select {
			case pipe := <-w.peerReady():
				w.acceptTelemetryPeer(pipe)
			case <-time.After(3 * time.Second):
				t.Fatal("startup stalled")
			}
			w.updateTelemetryPeer(w.list.generation, roster)
			if w.peerReady() != nil || w.peer.active || len(called) != 1 || w.telemetry.RunScores() != nil {
				t.Fatal("failed launch repeated")
			}
			if reason == "ordinary" {
				select {
				case <-released:
				default:
					t.Fatal("lease retained")
				}
			}
		})
	}
}
