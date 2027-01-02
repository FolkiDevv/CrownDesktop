package telemetryclient

import (
	"context"
	"slices"
	"testing"

	"ThroneCore/crown/api"
	"ThroneCore/crown/telemetry"
	"ThroneCore/crown/telemetry/sender"
)

// Exercise different eligible identities without expanding the owner's
// exact single-URL guest fixture.
func TestConsentIdentityReplacement(t *testing.T) {
	for _, next := range []telemetry.Subscription{
		{URL: "https://stand.invalid/sub/another", HWID: own.HWID},
		{URL: own.URL, HWID: "SYNTHETIC00002"},
	} {
		s := stand{
			send: func(_ context.Context, _ *api.TelemetrySendLogRequest, r *api.TelemetrySendLogResponse) error {
				r.Outcome, r.Number = sender.LogSent, "OLD"
				return nil
			},
			runner: func(_ context.Context, r *api.TelemetryRunnerRequest, b *api.TelemetryRunnerBoard) error {
				if r.Score != 8 {
					t.Errorf("old score submitted to replacement %d", r.Score)
				}
				b.Nickname, b.Best, b.Rank = "New", 8, 1
				return nil
			},
		}
		c := s.start(t, own)
		waitFor(t, c, func(v View) bool { return v.Runner && v.CanSend })
		old := c.RunScores()
		c.Command("telemetrysend", nil)
		waitFor(t, c, func(v View) bool { return v.Number == "OLD" })
		c.SubscriptionsChanged([]telemetry.Subscription{next})
		v := waitFor(t, c, func(v View) bool { return v.Runner })
		if v.Number != "" || v.Board != nil || c.RunScores() == old || !slices.Equal(s.device.Pairs(), telemetry.Identities([]telemetry.Subscription{next}, config().DomainHashes)) {
			t.Fatal("identity reused consent")
		}
		c.FinishedRun(old, 90)
		c.FinishedRun(c.RunScores(), 8)
		waitFor(t, c, func(v View) bool { return v.BoardState == "ready" })
		c.Close()
	}
}
