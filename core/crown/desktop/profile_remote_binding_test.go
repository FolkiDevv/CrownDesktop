package desktop

import (
	"context"
	"testing"
	"time"

	store "ThroneCore/crown/desktop/telemetry"
	"ThroneCore/crown/desktop/telemetryclient"
)

// The poll worker must not read the window from another goroutine or
// obtain authority for a new registration by waiting for an old reply.
func TestStandSessionBinding(t *testing.T) {
	for _, name := range []string{"active", "disabled", "foreign", "busy", "closed", "withdraw", "rejoin"} {
		t.Run(name, func(t *testing.T) {
			w, p, _ := guardedUpdateOwner(t)
			original := w.telemetry.RemoteConsent()
			if original == nil || w.standBindings() != nil || w.stand.signedChanges || w.stand.bindings != nil {
				t.Fatal("ordinary stand acquired the poll path")
			}
			requests := make(standChangeBindings)
			w.stand.bindings = requests
			w.stand.signedChanges = true
			ctx, stop := context.WithTimeout(t.Context(), 4*time.Second)
			defer stop()
			supplied := original
			if name == "foreign" {
				supplied = ctx
			}
			result := make(chan store.Applier, 1)
			go func() { result <- requests.bind(supplied) }()
			var request standChangeBinding
			select {
			case request = <-w.standBindings():
			case <-ctx.Done():
				t.Fatal("no owner handoff")
			}
			switch name {
			case "disabled":
				w.stand.signedChanges = false
			case "busy":
				w.state.Phase = "connected"
			case "closed":
				stop()
			case "withdraw", "rejoin":
				toggleStandGroup(t, w, true)
				p.until(t, w, func(v telemetryclient.View) bool { return v.Mode == "farewell" })
				if name == "rejoin" {
					toggleStandGroup(t, w, false)
					p.until(t, w, func(v telemetryclient.View) bool { return v.CanSend })
					if w.telemetry.RemoteConsent() == nil || w.telemetry.RemoteConsent() == original {
						t.Fatal("missing replacement grant")
					}
				}
				if original.Err() == nil {
					t.Fatal("old consent survived a withdrawal")
				}
			}
			w.resolveStandBinding(ctx, request)
			select {
			case got := <-result:
				if name == "active" {
					a, ok := got.(*standApplier)
					if !ok || a.consent != original || a.pipe != w.stand.pipe || a.requests != w.stand.requests || a.records != w.batch.roster.records || a.canLog || a.canUpdate || a.canRepair {
						t.Fatal("applier not bound to the exact private owner")
					}
				} else if got != nil || w.stand.requests != nil {
					t.Fatal("unauthorized binding")
				}
			case <-time.After(time.Second):
				t.Fatal("poll stuck on an abandoned binding")
			}
		})
	}
}

func TestStandSessionBindingCanceled(t *testing.T) {
	requests := make(standChangeBindings)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan store.Applier, 1)
	go func() { done <- requests.bind(ctx) }()
	cancel()
	select {
	case got := <-done:
		if got != nil {
			t.Fatal("canceled handoff returned authority")
		}
	case <-time.After(time.Second):
		t.Fatal("closing without a renderer stalled the poll")
	}
}
