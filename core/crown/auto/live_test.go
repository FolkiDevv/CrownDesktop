package auto

import (
	"os"
	"testing"
	"time"

	"ThroneCore/crown/regime"
)

// TestLive runs a watcher over the real networks and probes in «Авто», without a core, for checking on a live machine:
//
//	CROWN_AUTO_LIVE=30s go test -run TestLive -v ./crown/auto
//
// It logs the current network, the check of the session's start, its verdict and the clash mode the watcher wants,
// then the state every 10 s. It changes nothing on the machine: no core, no TUN, no routes.
func TestLive(t *testing.T) {
	value := os.Getenv("CROWN_AUTO_LIVE")
	if value == "" {
		t.Skip("set CROWN_AUTO_LIVE to a duration to watch the real network")
	}
	duration, err := time.ParseDuration(value)
	if err != nil {
		t.Fatalf("CROWN_AUTO_LIVE: %v", err)
	}
	w := New(Options{Logf: t.Logf})
	w.SetTrafficMode(&auto, 1, false)
	report := func() {
		s := w.State()
		t.Logf("state: network %d (cellular %v) since %s, verdict %s, wanted mode %s, held %v, checking %v, last check %q at %s, warn %v, unusable %v, config v%d",
			s.Network, s.Cellular, s.NetworkSince.Format(time.TimeOnly), regimeKey(s.Verdict), s.WantedMode, s.Held,
			s.Checking, s.LastCheckReason, s.LastCheckAt.Format(time.TimeOnly), s.Warn, s.NetworkUnusable, s.ConfigVersion)
	}
	w.StartSession()
	defer w.StopSession()
	deadline := time.Now().Add(duration)
	for time.Now().Before(deadline) {
		time.Sleep(min(10*time.Second, time.Until(deadline)))
		report()
	}
	if s := w.State(); s.Verdict == nil || *s.Verdict == regime.NoInternet {
		t.Logf("no verdict of the current network in %v", duration)
	}
}
