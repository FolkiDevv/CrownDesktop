package desktop

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"ThroneCore/crown/desktop/storage"
	"ThroneCore/crown/telemetry"
)

const upgradeFlowID = "aBcDeF0123456789ABCDEF0123456789"

// Pin the synthetic Qt files after writing the original, mixed-case ID.
// Never run a transition dialog, discover a user's profile or create a peer.
func upgradeFlowOpen(t *testing.T, root, ref string) *QtReturn {
	t.Helper()
	scope, err := inspectTransition(root)
	qtClientOK(t, err)
	if scope.ref != ref {
		t.Fatal("changed return pin")
	}
	q, err := scope.acquire(t.Context(), ref == "")
	qtClientOK(t, err)
	t.Cleanup(func() { q.session.Close() })
	qtClientOK(t, storage.RequireHeld(q.session.Lock, scope.config))
	if q.point.Reference() == "" || q.point.Reference() != scope.ref {
		t.Fatal("wrong return point")
	}
	return q
}

func TestUpgradeFlowReopen(t *testing.T) {
	w := linkedDeviceWindow(t)
	root, c := transitionFixture(t)
	qtClientWrite(t, c.dir, "hwid", []byte(upgradeFlowID))
	l := w.source.library
	var ref string
	var previous *subscriptionDevice
	for i, tc := range []struct {
		facts    deviceFacts
		expected string
	}{
		{deviceFacts{platform: "linux"}, upgradeFlowID},
		{deviceFacts{platform: "linux"}, upgradeFlowID},
		{deviceFacts{platform: "linux", machineID: flowMachineID + "\n"}, flowMachineID},
	} {
		q := upgradeFlowOpen(t, root, ref)
		ref = q.point.Reference()
		before := c.files(t)
		rev := w.list.generation
		if previous != nil && previous.allow(rev, 1, ownerURL, upgradeFlowID) {
			t.Fatal("new lock revived stale authority")
		}
		// ownerReply's net.Pipe server rejects any different or duplicate
		// X-Hwid. Disable its legacy identity provider before every fetch.
		ownerReply(w, tc.expected, "", []string{libA, libB, libA}[i])
		l.identity = nil
		l.peer = refusingPeer()
		source, err := q.upgradeDevice(t.Context(), tc.facts, func(r, id int64, raw, hwid string) bool {
			return (r == rev || r == rev+1) && id == 1 && raw == ownerURL && hwid == tc.expected
		})
		qtClientOK(t, err)
		if source == nil || source.allow == nil || source.facts.hardwareID() != tc.expected {
			t.Fatal("missing Qt device identity")
		}
		l.peer.source = source
		importText(t, w, ownerURL)
		state := ownerState(t, w)
		g := state.Groups[0]
		binding, ok := w.list.requestIdentities[g.ID]
		if g.ID != 1 || g.URL != ownerURL || !g.TriedAt.IsZero() || w.list.generation != rev+1 || !ok ||
			binding.source != source || binding.revision != rev+1 || !binding.updatedAt.Equal(g.UpdatedAt) ||
			binding.request != (telemetry.Subscription{URL: ownerURL, HWID: tc.expected}) || w.peer != nil || w.stand != nil {
			t.Fatal("missing verified HTTP commit")
		}
		ownerDecision(t, w, peerGranted, tc.expected, true)
		qtClientOK(t, storage.RequireHeld(q.session.Lock, c.dir))
		qtClientOK(t, q.session.Close())
		if got, value := l.authorizedDevice(rev+1, 1, ownerURL, ""); got != nil || value != "" {
			t.Fatal("closed lock still authorizes requests")
		}
		if !reflect.DeepEqual(before, c.files(t)) {
			t.Fatal("upgrade modified Qt data")
		}
		for _, dir := range []string{c.dir, filepath.Join(q.point.Dir, "files")} {
			raw, err := os.ReadFile(filepath.Join(dir, "hwid"))
			qtClientOK(t, err)
			if string(raw) != upgradeFlowID {
				t.Fatal("original HWID spelling changed")
			}
		}
		previous = source
	}
}

func TestUpgradeFlowRefusal(t *testing.T) {
	_ = linkedDeviceWindow(t)
	root, c := transitionFixture(t)
	qtClientWrite(t, c.dir, "hwid", []byte(upgradeFlowID))
	q := upgradeFlowOpen(t, root, "")
	ctx := t.Context()
	facts := deviceFacts{platform: "linux"}
	allow := func(int64, int64, string, string) bool { return true }
	reject := func(name string, ctx context.Context, facts deviceFacts, grant func(int64, int64, string, string) bool) {
		t.Helper()
		before := c.files(t)
		source, err := q.upgradeDevice(ctx, facts, grant)
		if err == nil || source != nil || !reflect.DeepEqual(before, c.files(t)) {
			t.Fatalf("%s: accepted invalid authority or changed Qt files", name)
		}
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	reject("cancelled", cancelled, facts, allow)
	reject("missing grant", ctx, facts, nil)
	reject("caller-supplied persisted ID", ctx, deviceFacts{platform: "linux", persistedID: flowMachineID}, allow)
	// A valid but different live file must not replace the pinned value.
	qtClientWrite(t, c.dir, "hwid", []byte(flowMachineID))
	reject("changed live HWID", ctx, facts, allow)
	qtClientWrite(t, c.dir, "hwid", []byte(upgradeFlowID))
	qtClientOK(t, q.session.Close())
	reject("released lock", ctx, facts, allow)
}
