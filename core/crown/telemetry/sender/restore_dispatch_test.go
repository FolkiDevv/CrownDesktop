package sender

import (
	"slices"
	"testing"
	"time"

	"ThroneCore/crown/telemetry"
)

// Use real switch, queue and sender state sections. Disable the scheduler
// before any transition. Inspect admission only, with no route or transport.
func TestRestoredDispatchWaitsForRoster(t *testing.T) {
	for _, kind := range []string{"active", "pending", "completed"} {
		t.Run(kind, func(t *testing.T) {
			makePeer := func() (*telemetry.Telemetry, *Sender) {
				now := func() time.Time { return t0 }
				tm := newTelemetry(t, now)
				s := New(tm, Options{Now: now})
				s.schedule.once.Do(func() {})
				return tm, s
			}
			old, prior := makePeer()
			setDevice(old, ownURL)
			if kind != "active" {
				setDevice(old, foreignURL)
			}
			if kind == "completed" && !prior.endFarewell() {
				t.Fatal("completion")
			}
			_, blob, err := old.ExportState(t.Context(), 0, 0)
			if err != nil {
				t.Fatal(err)
			}
			next, s := makePeer()
			if err := next.RestoreState(blob); err != nil {
				t.Fatal(err)
			}
			admitted := s.admit(kick{kind: kickDue})
			t.Logf("TRACE restored_on=%t pending=%t admission=%t pairs=%d", next.Enabled(), s.farewellPending(), admitted, len(next.Pairs()))
			if admitted || s.farewellPending() || next.Status().Farewell || next.Enabled() || len(s.schedule.kicks) != 0 || !slices.Equal(old.Pairs(), next.Pairs()) {
				t.Fatal("premature dispatch")
			}
			setDevice(next, foreignURL)
			setDevice(next, foreignURL)
			q := next.Pending(2, 1<<20)
			if kind == "completed" {
				if len(q) != 0 || s.admit(kick{kind: kickDue}) || len(next.Pairs()) != 0 {
					t.Fatal("completed replay")
				}
				return
			}
			if len(q) != 1 || q[0].ID == "" || q[0].ID != s.st.FarewellID || !next.Status().Farewell || !s.admit(kick{kind: kickDue}) || len(next.Pairs()) != 1 {
				t.Fatal("missing single farewell")
			}
			if kind == "pending" && q[0].ID != prior.st.FarewellID {
				t.Fatal("changed retry identity")
			}
			setDevice(next, ownURL)
			if !next.Enabled() || s.farewellPending() || len(next.Pending(2, 1<<20)) != 0 {
				t.Fatal("rejoin")
			}
		})
	}
}
