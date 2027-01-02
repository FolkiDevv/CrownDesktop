package desktop

import (
	"path/filepath"
	"testing"
	"time"

	"ThroneCore/crown/api"
	"ThroneCore/crown/desktop/telemetryclient"
)

// Delay the restore reply while the owner commits a withdrawal. The old
// roster must never be dispatched, even for one SetDevice before removal.
func TestRosterChangedDuringRestore(t *testing.T) {
	for _, rejoin := range []bool{false, true} {
		name := "withdraw"
		if rejoin {
			name = "withdraw-and-rejoin"
		}
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "copy")
			w, p := enabledOwner(t, dir)
			closeStandOwner(t, w, p)
			w = clientFixture(t, dir)
			q := attachOwnerPeer(t, w)
			select {
			case f := <-q.frames:
				if _, ok := f.in.(*api.TelemetryRestoreStateRequest); !ok {
					t.Fatal("expected restore")
				}
				toggleStandGroup(t, w, true)
				if rejoin {
					toggleStandGroup(t, w, false)
				}
				q.respond(t, f)
			case <-time.After(3 * time.Second):
				t.Fatal("missing restore")
			}
			select {
			case f := <-q.frames:
				r, ok := f.in.(*api.TelemetrySetDeviceRequest)
				if !ok || len(r.Subscriptions) != 0 {
					t.Fatal("superseded positive roster reached peer")
				}
				if string(standBytes(t, w.stand.files, intentFile)) != "v1 revoking" || w.telemetry.Registered() {
					t.Fatal("missing intent or early registration")
				}
				q.respond(t, f)
			case <-time.After(3 * time.Second):
				t.Fatal("missing withdrawal")
			}
			if q.farewells != 1 || q.device.Enabled() {
				t.Fatal("wrong first reconciliation")
			}
			want, calls := "farewell", 1
			if rejoin {
				want, calls = "enabled", 2
			}
			q.until(t, w, func(v telemetryclient.View) bool { return v.Mode == want })
			if q.registrations != calls || q.farewells != 1 || q.device.Enabled() != rejoin || w.telemetry.View().Runner != rejoin {
				t.Fatal("incorrect rejoin")
			}
			t.Logf("TRACE delayed reply registrations=%d transitions=%d rejoin=%t mode=%s", calls, q.farewells, rejoin, want)
			closeStandOwner(t, w, q)
		})
	}
}
