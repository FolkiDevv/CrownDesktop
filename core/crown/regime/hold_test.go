package regime

import "testing"

// Ports T/regime/RegimeHoldTest.kt of FolkiDevv/Crown.

const wifi2 = "wifi2"

func regimePtr(r Regime) *Regime { return &r }

func assertArrival(t *testing.T, want Arrival, network string, held, stored *string, known *Regime) {
	t.Helper()
	if got := HoldArrival(network, held, stored, known); got != want {
		t.Errorf("HoldArrival(%s, held %v, stored %v, known %v) = %s, want %s", network, deref(held), deref(stored), deref(known), got, want)
	}
}

func deref[T any](p *T) any {
	if p == nil {
		return nil
	}
	return *p
}

func TestAChangeAwayFromTheNetworkInForceStartsAHold(t *testing.T) {
	assertArrival(t, ArrivalStart, mobile, nil, netPtr(wifi), nil)
}

func TestWithoutAStoredResultOfAnotherNetworkThereIsNoHold(t *testing.T) {
	assertArrival(t, ArrivalNone, mobile, nil, nil, nil)
	// A gap without a network and back to the same one: the stored result is of it already.
	assertArrival(t, ArrivalNone, wifi, nil, netPtr(wifi), regimePtr(Whitelist))
}

func TestAQuickFlapBackToTheNetworkInForceChangesNothing(t *testing.T) {
	// wifi (whitelist, in force) -> mobile -> wifi again within the settle time.
	assertArrival(t, ArrivalStart, mobile, nil, netPtr(wifi), nil)
	assertArrival(t, ArrivalBack, wifi, netPtr(wifi), netPtr(wifi), regimePtr(Whitelist))
	assertArrival(t, ArrivalBack, wifi, netPtr(wifi), netPtr(wifi), regimePtr(Normal))
}

func TestBackToTheNetworkInForceWithoutAFindingOfThisRunIsChecked(t *testing.T) {
	assertArrival(t, ArrivalBackCheck, wifi, netPtr(wifi), netPtr(wifi), nil)
	assertArrival(t, ArrivalBackCheck, wifi, netPtr(wifi), netPtr(wifi), regimePtr(NoInternet))
}

func TestTwoQuickChangesKeepTheResultOfTheNetworkInForce(t *testing.T) {
	// wifi -> mobile -> wifi2 (another network): the hold keeps wifi's result, only the settle starts again.
	assertArrival(t, ArrivalStart, mobile, nil, netPtr(wifi), nil)
	assertArrival(t, ArrivalContinue, wifi2, netPtr(wifi), netPtr(wifi), nil)
}

func TestAResultOfTheNewNetworkStoredWhileTheOldOneCameBackEndsTheHold(t *testing.T) {
	// wifi (whitelist, in force) -> mobile; mobile's result is stored just as wifi comes back: mobile's result is in
	// force now, so wifi is not "back to its own result": it starts a hold of mobile's result and is checked.
	assertArrival(t, ArrivalStart, wifi, netPtr(wifi), netPtr(mobile), regimePtr(Whitelist))
	// The same race while going on to a third network: a hold of mobile's result, not of wifi's.
	assertArrival(t, ArrivalStart, wifi2, netPtr(wifi), netPtr(mobile), nil)
	// Stored result of the very network that arrives: no hold.
	assertArrival(t, ArrivalNone, mobile, netPtr(wifi), netPtr(mobile), nil)
}

func TestAResultWaitsUntilItsNetworkHeldTheSettleTime(t *testing.T) {
	for _, c := range []struct{ arrived, now, want int64 }{
		{1_000, 1_000, HoldSettleMs},
		{1_000, 2_000, 1_500},
		{1_000, 1_000 + HoldSettleMs, 0},
		{1_000, 60_000, 0},
	} {
		if got := HoldSettleWaitMs(c.arrived, c.now); got != c.want {
			t.Errorf("HoldSettleWaitMs(%d, %d) = %d, want %d", c.arrived, c.now, got, c.want)
		}
	}
}

// The Kotlin test compares MAX_MS with NetworkProber.DEADLINE_MS, the deadline of one check; the prober is not in
// this package yet, so its value (8 s in Crown) is spelled out.
func TestTheCapIsOneCheckLongAndLongerThanTheSettleTime(t *testing.T) {
	const proberDeadlineMs = 8_000
	if HoldMaxMs < proberDeadlineMs {
		t.Errorf("HoldMaxMs %d is shorter than one check (%d)", HoldMaxMs, proberDeadlineMs)
	}
	if HoldMaxMs <= HoldSettleMs {
		t.Errorf("HoldMaxMs %d is not longer than HoldSettleMs %d", HoldMaxMs, HoldSettleMs)
	}
	if HoldSettleMs != 2_500 || HoldMaxMs != 10_000 {
		t.Errorf("HoldSettleMs %d, HoldMaxMs %d, want 2500 and 10000 as in Crown", HoldSettleMs, HoldMaxMs)
	}
}

func TestDuringAHoldTheStoredResultCountsInAnyNetwork(t *testing.T) {
	whitelistInWifi := &Record[string]{Regime: regimePtr(Whitelist), Network: wifi}
	if !HoldWhitelistRules(whitelistInWifi, true, nil) {
		t.Error("a held whitelist result does not count without a network")
	}
	if HoldWhitelistRules(&Record[string]{Regime: regimePtr(Normal), Network: wifi}, true, nil) {
		t.Error("a held normal result routes with whitelist rules")
	}
	if HoldWhitelistRules(&Record[string]{Network: mobile}, true, nil) {
		t.Error("a held record without a result routes with whitelist rules")
	}
	if HoldWhitelistRules[string](nil, true, nil) {
		t.Error("no stored record routes with whitelist rules")
	}
}

func TestWithoutAHoldTheStoredResultCountsOnlyInItsNetwork(t *testing.T) {
	whitelistInWifi := &Record[string]{Regime: regimePtr(Whitelist), Network: wifi}
	if !HoldWhitelistRules(whitelistInWifi, false, netPtr(wifi)) {
		t.Error("the whitelist result does not count in its own network")
	}
	if HoldWhitelistRules(whitelistInWifi, false, netPtr(mobile)) {
		t.Error("the whitelist result counts in another network")
	}
	if HoldWhitelistRules(whitelistInWifi, false, nil) {
		t.Error("the whitelist result counts without a network")
	}
}
