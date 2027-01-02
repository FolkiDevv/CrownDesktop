package desktop

import (
	"bytes"
	"context"
	"net"
	"strings"
	"sync/atomic"
	"testing"

	"ThroneCore/crown/desktop/telemetryclient"
	"ThroneCore/crown/telemetry"
)

const flowMachineID = "0123456789aBcDeF0123456789abcdef"

func linkedDeviceWindow(t *testing.T) *profileWindow {
	t.Helper()
	client := telemetryclient.New(t.Context(), telemetryclient.Options{})
	client.Close()
	cfg := telemetry.Std().Config()
	if cfg.URL != "https://127.0.0.1:4141" || len(cfg.DomainHashes) != 1 || cfg.DomainHashes[0] != telemetry.DomainHash("one.example.test") || len(cfg.Keys) != 0 {
		t.Skip("requires synthetic owner-only linked values")
	}
	return requestOwnerFixture(t)
}

type deviceFlowCase struct {
	name, global, group, redirect string
	deny, missing                 bool
}

type deviceFlowGate struct {
	allowed                  bool
	decision                 peerDecision
	claim                    string
	before, after, decisions int
}

// The HTTP server accepts only the expected effective header. Its legacy
// resolver is removed before every import. No peer can start during setup.
func importedDevice(t *testing.T, tc deviceFlowCase) (*profileWindow, *deviceFlowGate) {
	t.Helper()
	w := linkedDeviceWindow(t)
	l, db := w.source.library, w.source.DB
	expected := flowMachineID
	if tc.group != "" {
		ownerReply(w, "", "", libA)
		l.identity = nil
		importText(t, w, ownerURL)
		ownerState(t, w)
		if _, err := db.Exec(`ALTER TABLE groups ADD COLUMN sub_options_json TEXT NOT NULL DEFAULT '{}'`); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`UPDATE groups SET sub_options_json=json_object('hwid',?,'send_hwid',1) WHERE id=1`, tc.group); err != nil {
			t.Fatal(err)
		}
	}
	if tc.global != "" {
		if _, err := db.Exec("INSERT INTO settings VALUES('sub_custom_hwid_params',?)", "HWID = "+tc.global); err != nil {
			t.Fatal(err)
		}
		expected = tc.global
	}
	if tc.group != "" {
		expected = tc.group
	}
	rev := w.list.generation
	gate := &deviceFlowGate{allowed: !tc.deny, decision: peerGranted, claim: expected}
	header := expected
	if tc.deny || tc.missing {
		header = ""
	}
	ownerReply(w, header, tc.redirect, libB)
	l.identity = nil
	l.peer = refusingPeer()
	l.peer.source = &subscriptionDevice{facts: deviceFacts{platform: "linux", machineID: flowMachineID}}
	if !tc.missing {
		l.peer.source.allow = func(r, id int64, raw, hwid string) bool {
			if id != 1 || raw != ownerURL || hwid != expected || r != rev && r != rev+1 {
				t.Error("wrong request authority input")
				return false
			}
			if r == rev {
				gate.before++
			} else {
				gate.after++
			}
			return gate.allowed
		}
	}
	l.peer.decision = func(r, id int64, raw string) (peerDecision, string) {
		if r != rev+1 || id != 1 || raw != ownerURL {
			t.Error("wrong independent peer decision input")
			return 0, ""
		}
		gate.decisions++
		if gate.decision == peerGranted {
			return peerGranted, gate.claim
		}
		return gate.decision, ""
	}
	importText(t, w, ownerURL)
	g := ownerState(t, w).Groups[0]
	if w.list.generation != rev+1 || !g.TriedAt.IsZero() || g.ID != 1 || g.URL != ownerURL ||
		w.peer != nil || w.stand != nil || gate.decisions != 0 || l.identity != nil {
		t.Fatal("missing HTTP commit or premature peer consultation")
	}
	if !tc.missing && gate.before == 0 || !tc.deny && !tc.missing && tc.redirect == "" && gate.before < 2 {
		t.Fatal("missing request or commit approval")
	}
	var revision int64
	var prefs, records []byte
	if db.QueryRow(readLibrary).Scan(&revision, &prefs, &records) != nil || revision != rev+1 {
		t.Fatal("missing SQL revision")
	}
	frames, err := w.frames(profileProtocol)
	if err != nil || len(frames) == 0 {
		t.Fatal("missing UI projection")
	}
	for _, secret := range []string{flowMachineID, ownerFirst, ownerNext} {
		if bytes.Contains(bytes.ToLower(records), bytes.ToLower([]byte(secret))) ||
			bytes.Contains(bytes.ToLower(prefs), bytes.ToLower([]byte(secret))) ||
			strings.Contains(strings.ToLower(strings.Join(frames, "")), strings.ToLower(secret)) {
			t.Fatal("request identity escaped into persisted records or UI")
		}
	}
	w.prepareTelemetryPeer(t.Context())
	p := w.peer
	if p == nil || p.active || p.ready != nil {
		t.Fatal("missing inert peer policy")
	}
	t.Cleanup(func() { p.cancel(); p.wg.Wait() })
	groups, ok := w.committedPeerGroups()
	if !ok || len(groups) != 1 || groups[0].ID != 1 || groups[0].URL != ownerURL || !groups[0].UpdatedAt.Equal(g.UpdatedAt) {
		t.Fatal("unverified committed group")
	}
	if _, ok = w.peerRoster(rev, groups); ok {
		t.Fatal("accepted pre-commit revision")
	}
	prior := gate.after
	members, ok := w.peerRoster(rev+1, groups)
	if header == "" || tc.redirect != "" {
		if ok || len(members) != 0 || len(w.list.requestIdentities) != 0 {
			t.Fatal("unapproved request became peer evidence")
		}
		return w, gate
	}
	want := telemetry.Subscription{URL: ownerURL, HWID: expected}
	binding, found := w.list.requestIdentities[1]
	if !found || len(w.list.requestIdentities) != 1 || binding.revision != rev+1 || binding.group != 1 || binding.request != want ||
		!binding.updatedAt.Equal(g.UpdatedAt) || !ok || len(members) != 1 || members[0].id != 1 || members[0].subscription != want ||
		gate.decisions == 0 || gate.after == prior {
		t.Fatal("committed effective HWID or independent grant lost")
	}
	// Registration remains an inert reservation. Never call updateTelemetryPeer.
	p.ready = make(chan *telemetryPipe)
	p.revision, p.members = rev+1, members
	if !w.currentPeerLaunch() || p.active {
		t.Fatal("handoff lost a current identity")
	}
	return w, gate
}

func TestDeviceFlowRequest(t *testing.T) {
	for _, tc := range []deviceFlowCase{
		{name: "linux"},
		{name: "global", global: ownerFirst},
		{name: "group_over_global", global: ownerFirst, group: ownerNext},
		{name: "facts_without_authority", missing: true},
		{name: "denied", deny: true},
		{name: "denied_override", global: ownerFirst, group: ownerNext, deny: true},
		{name: "foreign_redirect", redirect: "http://two.example.test/sub/b"},
	} {
		t.Run(tc.name, func(t *testing.T) { importedDevice(t, tc) })
	}
}

func TestDeviceFlowHandoff(t *testing.T) {
	for _, reason := range []string{"source", "decision", "mismatch"} {
		t.Run(reason, func(t *testing.T) {
			w, gate := importedDevice(t, deviceFlowCase{global: ownerFirst, group: ownerNext})
			switch reason {
			case "source":
				gate.allowed = false
			case "decision":
				gate.decision = peerRevoked
			case "mismatch":
				gate.claim = ownerFirst
			}
			if w.currentPeerLaunch() || len(w.list.requestIdentities) != 0 {
				t.Fatal("stale authorization at handoff")
			}
			gate.allowed, gate.decision, gate.claim = true, peerGranted, ownerNext
			if w.currentPeerLaunch() {
				t.Fatal("revoked proof resurrected without another accepted request")
			}
		})
	}
}

// Revoke only after the in-memory server has accepted the exact header
// and started returning the body. The SQL transaction must not publish it.
type deviceFlowResponse struct {
	net.Conn
	read *atomic.Bool
}

func (c deviceFlowResponse) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if n > 0 {
		c.read.Store(true)
	}
	return n, err
}

func TestDeviceFlowRevokedBeforeCommit(t *testing.T) {
	w := linkedDeviceWindow(t)
	l := w.source.library
	var before int64
	var prefs, records []byte
	if w.source.DB.QueryRow(readLibrary).Scan(&before, &prefs, &records) != nil {
		t.Fatal("baseline")
	}
	ownerReply(w, flowMachineID, "", libA)
	l.identity = nil
	l.peer = refusingPeer()
	var received, denied atomic.Bool
	dial := l.options.Fetcher.DialContext
	l.options.Fetcher.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		c, err := dial(ctx, network, address)
		if err != nil {
			return nil, err
		}
		return deviceFlowResponse{c, &received}, nil
	}
	l.peer.source = &subscriptionDevice{facts: deviceFacts{platform: "linux", machineID: flowMachineID}, allow: func(revision, group int64, raw, hwid string) bool {
		if revision != before || group != 1 || raw != ownerURL || hwid != flowMachineID {
			t.Error("invalid commit grant")
			return false
		}
		if received.Load() {
			denied.Store(true)
			return false
		}
		return true
	}}
	importText(t, w, ownerURL)
	var after int64
	var gotPrefs, gotRecords []byte
	if !denied.Load() || !received.Load() || w.list.generation != before || len(w.list.requestIdentities) != 0 ||
		w.source.DB.QueryRow(readLibrary).Scan(&after, &gotPrefs, &gotRecords) != nil || after != before || !bytes.Equal(gotPrefs, prefs) || !bytes.Equal(gotRecords, records) {
		t.Fatal("revoked request reached the repository")
	}
}
