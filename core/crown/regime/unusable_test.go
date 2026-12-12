package regime

import "testing"

// Ports the networkUnusable cases of T/autoselector/ExhaustedPoolTest.kt of FolkiDevv/Crown.

func assertUnusable(t *testing.T, want bool, finding *Regime, ageMs int64) {
	t.Helper()
	if got := NetworkUnusable(finding, ageMs); got != want {
		t.Errorf("NetworkUnusable(%v, %d) = %v, want %v", deref(finding), ageMs, got, want)
	}
}

func TestOnlyNoInternetInThisNetworkRulesTheRebuildOut(t *testing.T) {
	assertUnusable(t, true, regimePtr(NoInternet), 0)
	assertUnusable(t, false, regimePtr(Normal), 0)
	assertUnusable(t, false, regimePtr(Whitelist), 0)
	// No finding: another traffic mode, or no check ended yet in this network.
	assertUnusable(t, false, nil, 0)
}

// The probes are answered by the network itself, and nothing re-checks a Wi-Fi network once the retries end.
func TestAnOldNoInternetFindingNoLongerRulesTheRebuildOut(t *testing.T) {
	if NoInternetTrustMs != 10*60_000 {
		t.Errorf("NoInternetTrustMs = %d, want 10 min", NoInternetTrustMs)
	}
	assertUnusable(t, true, regimePtr(NoInternet), NoInternetTrustMs-1)
	assertUnusable(t, false, regimePtr(NoInternet), NoInternetTrustMs)
	assertUnusable(t, false, regimePtr(NoInternet), -1)
}
