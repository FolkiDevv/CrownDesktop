package telemetry

import (
	"bytes"
	"slices"
	"testing"
)

func TestRestoredSwitchAwaitsRoster(t *testing.T) {
	old, _ := testTelemetry(true)
	reconcile(old, own1)
	old.Emit("session_end", nil)
	_, blob, err := old.ExportState(t.Context(), 0, 0)
	if err != nil || len(blob) == 0 {
		t.Fatal("export")
	}
	for _, kind := range []string{"withdraw", "same", "replace", "lost"} {
		t.Run(kind, func(t *testing.T) {
			next, _ := testTelemetry(true)
			collected := 0
			next.net = func() NetContext { collected++; return NetContext{} }
			var transitions []Transition
			next.SetHooks(func(v Transition) { transitions = append(transitions, v) }, nil)
			if err := next.RestoreState(blob); err != nil {
				t.Fatal(err)
			}
			pairs, lifetime := next.RunnerConsent()
			next.Emit("session_end", nil)
			queued, err := next.Record("subscription_update", nil)
			id, offErr := next.EmitWhileOff("farewell", nil)
			t.Logf("TRACE restored_on=%t status=%t runner=%t collected=%d pairs=%d", next.Enabled(), next.Status().Enabled, lifetime != nil, collected, len(next.Pairs()))
			if next.Enabled() || next.Status().Enabled || len(pairs) != 0 || lifetime != nil || next.DeviceSet() || collected != 0 || queued || err != nil || id != "" || offErr != nil || next.ClearAfterFarewell() {
				t.Fatal("restore alone authorized work or cleanup")
			}
			_, again, err := next.ExportState(t.Context(), 0, 0)
			if err != nil || !bytes.Equal(again, blob) || len(transitions) != 0 || !slices.Equal(old.Pairs(), next.Pairs()) {
				t.Fatal("lost prior state")
			}
			switch kind {
			case "lost":
				if next.RestoreState(nil) == nil || next.Enabled() {
					t.Fatal("second restore")
				}
				return
			case "withdraw":
				if reconcile(next, foreign) != TurnedOff || reconcile(next, foreign) != NoChange || next.Enabled() || !slices.Equal(transitions, []Transition{TurnedOff}) || !slices.Equal(next.Pairs(), old.Pairs()) {
					t.Fatal("withdrawal was not unique")
				}
				return
			}
			url := own1
			if kind == "replace" {
				url = own2
			}
			if reconcile(next, url) != NoChange || !next.Enabled() || !next.Status().Enabled || len(transitions) != 0 || next.OnSince() != old.OnSince() {
				t.Fatal("wrong reconciliation")
			}
			pairs, lifetime = next.RunnerConsent()
			if lifetime == nil || !slices.Equal(pairs, Identities(subs(url), next.Config().DomainHashes)) {
				t.Fatal("stale authorization")
			}
			if reconcile(next, foreign) != TurnedOff || lifetime.Err() == nil {
				t.Fatal("runner not revoked")
			}
		})
	}
}
