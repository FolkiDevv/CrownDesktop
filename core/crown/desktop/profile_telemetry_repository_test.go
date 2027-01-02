package desktop

import (
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"testing"

	"ThroneCore/crown/desktop/telemetryclient"
	"ThroneCore/crown/telemetry"
)

// The only attestation provider in these tests always refuses, before
// looking at any file, endpoint or process. No successful registration.
func refusingPeer() *telemetryPeerPolicy {
	return &telemetryPeerPolicy{
		pin:    sha256.Sum256([]byte("inert")),
		device: telemetry.Device{AppVersion: "synthetic"},
		seal: func(context.Context, string, [32]byte, telemetry.Config) (telemetryPeerSeal, error) {
			return telemetryPeerSeal{}, os.ErrPermission
		},
		decision: func(int64, int64, string) (peerDecision, string) { return 0, "" },
	}
}

func TestOwnerRepositoryBuildGates(t *testing.T) {
	c := telemetryclient.New(t.Context(), telemetryclient.Options{})
	defer c.Close()
	cfg := telemetry.Std().Config()
	mode := "unconfigured"
	if cfg.Configured() {
		mode = "blocked"
	}
	if c.View().Mode != mode || c.RunScores() != nil || c.View().CanSend {
		t.Fatal("untrusted configuration activated")
	}
	t.Log("default client", mode)
	for _, reason := range []string{"ordinary", "no_pin", "no_seal", "no_decision", "no_version", "stand", "relay", "cancelled", "configured"} {
		t.Run(reason, func(t *testing.T) {
			w := requestOwnerFixture(t)
			p := refusingPeer()
			l := w.source.library
			l.peer = p
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			switch reason {
			case "ordinary":
				l.peer = nil
			case "no_pin":
				p.pin = [32]byte{}
			case "no_seal":
				p.seal = nil
			case "no_decision":
				p.decision = nil
			case "no_version":
				p.device = telemetry.Device{}
			case "stand":
				l.telemetryStand = func(context.Context) (*telemetryStandBinding, error) { t.Fatal("stand used"); return nil, nil }
			case "relay":
				l.options.allowPlan = localRelayPlan
			case "cancelled":
				cancel()
			}
			w.prepareTelemetryPeer(ctx)
			eligible := cfg.URL == "https://127.0.0.1:4141" && len(cfg.DomainHashes) == 1 && len(cfg.Keys) == 0
			if (w.peer != nil) != (reason == "configured" && eligible) {
				t.Fatal("unexpected reservation")
			}
			w.scheduleRefresh(ctx)
			if w.peerReady() != nil || w.stand != nil {
				t.Fatal("empty repository attempted launch")
			}
		})
	}
}

// The only request runs over the existing in-memory HTTP fixture. The test
// supplies the trusted decisions separately, after the real SQL commit.
func repositoryOwner(t *testing.T) (*profileWindow, *peerDecision) {
	t.Helper()
	c := telemetryclient.New(t.Context(), telemetryclient.Options{})
	c.Close()
	cfg := telemetry.Std().Config()
	if cfg.URL != "https://127.0.0.1:4141" || len(cfg.DomainHashes) != 1 || cfg.DomainHashes[0] != telemetry.DomainHash("one.example.test") || len(cfg.Keys) != 0 {
		t.Skip("requires synthetic owner-only linked values")
	}
	w := requestOwnerFixture(t)
	ownerReply(w, ownerFirst, "", libA)
	importText(t, w, ownerURL)
	ownerState(t, w)
	p := refusingPeer()
	d := peerGranted
	rev := w.list.generation
	p.decision = func(r, id int64, raw string) (peerDecision, string) {
		if r != rev || id != 1 || raw != ownerURL {
			return 0, ""
		}
		if d == peerGranted {
			return d, ownerFirst
		}
		return d, ""
	}
	w.source.library.peer = p
	w.prepareTelemetryPeer(t.Context())
	if w.peer == nil {
		t.Fatal("test policy not prepared")
	}
	t.Cleanup(func() { w.peer.cancel(); w.peer.wg.Wait() })
	return w, &d
}

func TestOwnerRepositoryCommitted(t *testing.T) {
	w, d := repositoryOwner(t)
	groups, ok := w.committedPeerGroups()
	if !ok {
		t.Fatal("missing committed source")
	}
	p := w.peer
	p.revision = w.list.generation
	p.ready = make(chan *telemetryPipe)
	p.members, ok = w.peerRoster(p.revision, groups)
	if !ok || len(p.members) != 1 || p.members[0].subscription != (telemetry.Subscription{URL: ownerURL, HWID: ownerFirst}) || !w.currentPeerLaunch() {
		t.Fatal("lost proven identity")
	}
	w.scheduleRefresh(t.Context())
	if p.ctx.Err() != nil || p.active {
		t.Fatal("duplicate roster changed reservation")
	}
	*d = peerRevoked
	if w.currentPeerLaunch() {
		t.Fatal("stale authorization during handshake")
	}
	m, ok := w.peerRoster(w.list.generation, groups)
	if !ok || len(m) != 1 || len(peerSubscriptions(m)) != 0 || len(w.list.requestIdentities) != 0 {
		t.Fatal("withdrawal did not clear proof")
	}
	*d = peerGranted
	if _, ok = w.peerRoster(w.list.generation, groups); ok {
		t.Fatal("grant reused withdrawn identity")
	}
	ownerState(t, w)
}

func TestOwnerRepositoryChangedWhilePending(t *testing.T) {
	for _, reason := range []string{"settings", "records", "revision", "archive", "wrong_url", "missing_row", "unexpected_row", "unknown", "withdrawn", "identity", "reopen", "pending_write", "lost_policy", "cancelled"} {
		t.Run(reason, func(t *testing.T) {
			w, d := repositoryOwner(t)
			p := w.peer
			groups, ok := w.committedPeerGroups()
			if !ok {
				t.Fatal("missing committed roster")
			}
			p.ready = make(chan *telemetryPipe)
			p.revision = w.list.generation
			p.members, ok = w.peerRoster(p.revision, groups)
			if !ok || !w.currentPeerLaunch() {
				t.Fatal("invalid baseline")
			}
			var sql string
			switch reason {
			case "settings":
				sql = "UPDATE crown_library SET prefs=x'7B7D'"
			case "records":
				sql = "UPDATE crown_records SET records=x'00'"
			case "revision":
				sql = "UPDATE crown_library SET revision=revision+1"
			case "archive":
				sql = "UPDATE groups SET archive=1"
			case "wrong_url":
				sql = "UPDATE groups SET url=url||'/other'"
			case "missing_row":
				sql = "DELETE FROM profiles; DELETE FROM groups_order; DELETE FROM groups"
			case "unexpected_row":
				sql = "INSERT INTO groups(id,name,url,profiles_json) VALUES(99,'extra','http://one.example.test/other','[]')"
			case "unknown":
				*d = 0
			case "withdrawn":
				*d = peerRevoked
			case "identity":
				a := w.list.requestIdentities[1]
				a.request.HWID = ownerNext
				w.list.requestIdentities[1] = a
			case "reopen":
				var err error
				w.list, err = w.source.load(t.Context(), nil)
				if err != nil {
					t.Fatal("unable to reopen synthetic library")
				}
			case "pending_write":
				w.importDone = make(chan importResult)
			case "lost_policy":
				w.source.library.peer = nil
			case "cancelled":
				p.cancel()
			}
			if sql != "" {
				if _, err := w.source.DB.Exec(sql); err != nil {
					t.Fatal("mutation failed", err)
				}
			}
			if w.currentPeerLaunch() {
				t.Fatal("stale reservation remained valid")
			}
			// Exercise the refusal path using a closed-by-owner in-memory pipe.
			pair := telemetryEndpoints(t)
			w.finishTelemetryLaunch(pair.telemetryPipe)
			if p.ctx.Err() == nil || p.active || p.ready != nil || pair.reaped.Load() != 1 || pair.last != 1 {
				t.Fatal("rejected pipe survived or attempted RPC")
			}
			if _, err := os.Lstat(filepath.Join(w.source.systemDir, "telemetry-peer")); !os.IsNotExist(err) {
				t.Fatal("state directory created")
			}
		})
	}
}

func TestOwnerRepositoryIncompleteWithdrawal(t *testing.T) {
	w, d := repositoryOwner(t)
	groups, ok := w.committedPeerGroups()
	if !ok {
		t.Fatal("missing baseline")
	}
	*d = peerRevoked
	for _, old := range []peerMember{
		{id: 2, subscription: telemetry.Subscription{URL: ownerURL + "/lost", HWID: ownerFirst}},
		{id: 1, subscription: telemetry.Subscription{URL: ownerURL + "/old", HWID: ownerFirst}},
	} {
		w.peer.members = []peerMember{old}
		if m, ok := w.peerRoster(w.list.generation, groups); ok || len(m) != 0 {
			t.Fatal("unrelated denial accepted as withdrawal")
		}
	}
}

func TestOwnerRepositoryInvalidRefresh(t *testing.T) {
	for _, reason := range []string{"url", "archive", "missing", "invalid_archive"} {
		t.Run(reason, func(t *testing.T) {
			w, _ := repositoryOwner(t)
			p := w.peer
			groups, ok := w.committedPeerGroups()
			if !ok {
				t.Fatal("missing roster")
			}
			p.members, ok = w.peerRoster(w.list.generation, groups)
			if !ok {
				t.Fatal("missing grant")
			}
			p.revision = w.list.generation
			p.ready = make(chan *telemetryPipe)
			sql := map[string]string{"url": "UPDATE groups SET url=url||'/different'", "archive": "UPDATE groups SET archive=1", "invalid_archive": "UPDATE groups SET archive=3", "missing": "DELETE FROM profiles; DELETE FROM groups_order; DELETE FROM groups"}[reason]
			if _, err := w.source.DB.Exec(sql); err != nil {
				t.Fatal("fixture failed", err)
			}
			w.scheduleRefresh(t.Context())
			if p.ctx.Err() == nil || p.active || len(w.list.requestIdentities) != 0 {
				t.Fatal("unverified commit retained access")
			}
		})
	}
}

func TestOwnerRepositoryRefusedSeal(t *testing.T) {
	w, _ := repositoryOwner(t)
	w.scheduleRefresh(t.Context())
	if w.peer.ready == nil || w.peer.revision != w.list.generation || len(w.peer.members) != 1 {
		t.Fatal("committed request did not reach preflight")
	}
	// The private policy refuses before any image access or launch.
	pipe := protectionReceive(t, w.peerReady())
	if pipe != nil {
		t.Fatal("unattested pipe")
	}
	w.finishTelemetryLaunch(pipe)
	w.scheduleRefresh(t.Context())
	if w.peer.ctx.Err() == nil || w.peer.ready != nil || w.peer.active {
		t.Fatal("refusal retried or activated")
	}
	if _, err := os.Lstat(filepath.Join(w.source.systemDir, "telemetry-peer")); !os.IsNotExist(err) {
		t.Fatal("unverified peer created storage")
	}
}

func TestOwnerRepositoryRevisionRetired(t *testing.T) {
	w, _ := repositoryOwner(t)
	p := w.peer
	p.revision = w.list.generation
	p.ready = make(chan *telemetryPipe)
	// A non-source edit writes a new library generation without scheduleRefresh.
	op, cancel := context.WithCancel(t.Context())
	defer cancel()
	next := w.list
	next.generation++
	result := make(chan choiceResult, 1)
	result <- choiceResult{list: next}
	w.cancelChoice = cancel
	w.choiceDone = result
	stop := make(chan bool, 1)
	go func() { stop <- w.serve(p.ctx, nil, nil, nil, 3) }()
	if protectionReceive(t, stop) || p.ctx.Err() == nil || op.Err() == nil || w.list.generation != next.generation {
		t.Fatal("stale authorization survived revision change")
	}
}
