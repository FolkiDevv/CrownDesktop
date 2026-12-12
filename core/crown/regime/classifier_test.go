package regime

import (
	"slices"
	"testing"
)

// Ports T/regime/RegimeClassifierTest.kt of FolkiDevv/Crown, without the DataStore encoding of the record.

func repeat(o ProbeOutcome, n int) []ProbeOutcome { return slices.Repeat([]ProbeOutcome{o}, n) }

func list(o ...ProbeOutcome) []ProbeOutcome { return o }

func assertRegime(t *testing.T, want Regime, allowed, blocked []ProbeOutcome) {
	t.Helper()
	if got := Classify(allowed, blocked); got != want {
		t.Errorf("Classify(%v, %v) = %s, want %s", allowed, blocked, got, want)
	}
}

// ---------------------------------------------------------------------------------------------------- the three outcomes

func TestWhitelistsWhenAllowedAnswerAndBlockedDoNot(t *testing.T) {
	assertRegime(t, Whitelist, repeat(Reachable, 4), repeat(Unreachable, 4))
}

func TestNormalWhenEverythingAnswers(t *testing.T) {
	assertRegime(t, Normal, repeat(Reachable, 4), repeat(Reachable, 4))
}

func TestNoInternetWhenNothingAnswers(t *testing.T) {
	assertRegime(t, NoInternet, repeat(Unreachable, 4), repeat(Unreachable, 4))
}

// ---------------------------------------------------------------------------------------------------- edge cases

func TestOneAllowedAddressIsEnoughForWhitelists(t *testing.T) {
	assertRegime(t, Whitelist, list(Unreachable, Timeout, Reachable, Unreachable), repeat(Timeout, 4))
}

func TestOneBlockedAddressMakesTheNetworkNormal(t *testing.T) {
	assertRegime(t, Normal, repeat(Reachable, 4), list(Timeout, Unreachable, Unreachable, Reachable))
	// Partly reachable allowed addresses do not change that.
	assertRegime(t, Normal, list(Reachable, Timeout, Unreachable, Unreachable), list(Reachable))
}

func TestOnlyBlockedAddressesAnsweringIsNormalNotWhitelists(t *testing.T) {
	assertRegime(t, Normal, repeat(Timeout, 4), list(Reachable, Unreachable))
}

func TestTimeoutsCountAsUnreachable(t *testing.T) {
	assertRegime(t, NoInternet, repeat(Timeout, 4), repeat(Timeout, 4))
	assertRegime(t, Whitelist, list(Timeout, Reachable), list(Timeout, Timeout))
	assertRegime(t, NoInternet, list(Timeout, Unreachable), list(Unreachable, Timeout))
}

func TestEmptySetsAreNoInternet(t *testing.T) {
	assertRegime(t, NoInternet, nil, nil)
	assertRegime(t, Whitelist, list(Reachable), nil)
}

// ---------------------------------------------------------------------------------------------------- network gone

func TestARequestLostWithTheNetworkMakesTheCheckInconclusive(t *testing.T) {
	// Two allowed addresses answered before the drop: this alone would read as whitelists.
	allowed := list(Reachable, Reachable, NetworkGone, NetworkGone)
	blocked := repeat(NetworkGone, 4)
	assertRegime(t, Whitelist, allowed, blocked)
	if !Inconclusive(allowed, blocked) {
		t.Error("a check with network_gone outcomes is conclusive")
	}
	if Inconclusive(repeat(Reachable, 4), repeat(Timeout, 4)) {
		t.Error("timeouts make the check inconclusive")
	}
	if Inconclusive(repeat(Unreachable, 4), repeat(Unreachable, 4)) {
		t.Error("unreachable addresses make the check inconclusive")
	}
	if NetworkGone.Reachable() {
		t.Error("network_gone is reachable")
	}
}

// networkGoneErrorsAreToldFromAddressErrors is in failures_test.go.

// ---------------------------------------------------------------------------------------------------- the stored record

func TestRegimeKeys(t *testing.T) {
	for _, r := range []Regime{Normal, Whitelist, NoInternet} {
		if got := ParseRegime(string(r)); got == nil || *got != r {
			t.Errorf("ParseRegime(%q) = %v", r, got)
		}
	}
	for _, key := range []string{"", "pending", "unknown", "WHITELIST"} {
		if got := ParseRegime(key); got != nil {
			t.Errorf("ParseRegime(%q) = %s, want nil", key, *got)
		}
	}
	if Normal != "normal" || Whitelist != "whitelist" || NoInternet != "no_internet" {
		t.Error("regime keys differ from Crown's DataStore keys")
	}
}

func TestWhitelistsOnlyCountInTheirOwnNetwork(t *testing.T) {
	whitelist, normal := Whitelist, Normal
	ten, eleven := int64(10), int64(11)
	record := Record[int64]{Regime: &whitelist, Network: 10}
	for _, c := range []struct {
		record  Record[int64]
		current *int64
		want    bool
	}{
		{record, &ten, true},
		{record, &eleven, false},
		{record, nil, false},
		{Record[int64]{Regime: &normal, Network: 10}, &ten, false},
		{Record[int64]{Regime: nil, Network: 10}, &ten, false},
	} {
		if got := c.record.WhitelistsIn(c.current); got != c.want {
			t.Errorf("%+v.WhitelistsIn(%v) = %v, want %v", c.record, c.current, got, c.want)
		}
	}
}
