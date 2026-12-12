package regime

import (
	"fmt"
	"testing"
)

// Ports T/regime/SelectorHintTest.kt, SelectorHintLiftTest.kt and SelectorHintCellularTest.kt of FolkiDevv/Crown.
// The selectors are named by tag here, not by profile id.

const (
	autoTag                = "auto"
	autoWhitelistTag       = "auto-whitelist"
	hintNow          int64 = 1_000_000
)

// «Авто» running on an ordinary server of its first tier, after a full round.
var healthy = SelectorStatus{
	Phase:            SelectorRunning,
	SelectorTag:      autoTag,
	CorePhase:        "ready",
	MembersProbed:    4,
	MembersAlive:     3,
	RoundsCompleted:  2,
	SelectedPriority: 0,
}

func with(s SelectorStatus, change func(*SelectorStatus)) SelectorStatus {
	change(&s)
	return s
}

var (
	noneAlive  = with(healthy, func(s *SelectorStatus) { s.MembersAlive, s.SelectedPriority = 0, -1 })
	secondTier = with(healthy, func(s *SelectorStatus) { s.MembersAlive, s.SelectedPriority = 1, 1 })
)

// The SelectorHintTest input: «Авто» in a mobile network, nothing found yet, the last check a minute ago.
func hintInput(status SelectorStatus) HintInput {
	return HintInput{
		Status:           status,
		AutoTag:          autoTag,
		AutoWhitelistTag: autoWhitelistTag,
		Mode:             auto,
		HasNetwork:       true,
		Cellular:         true,
		ScreenOn:         true,
		NowMs:            hintNow,
		LastCheckMs:      ms(hintNow - HintMinIntervalMs),
	}
}

func change(in HintInput, f func(*HintInput)) HintInput {
	f(&in)
	return in
}

func assertHint(t *testing.T, want HintReason, in HintInput) {
	t.Helper()
	if got := HintDecide(in); got != want {
		t.Errorf("HintDecide(%s) = %q, want %q", describe(in), got, want)
	}
}

func describe(in HintInput) string {
	return fmt.Sprintf("%+v mode=%v last=%v returned=%v", in, deref(in.Mode), deref(in.LastCheckMs), deref(in.ReturnedMs))
}

// ---------------------------------------------------------------------------------------------------- SelectorHintTest

func TestNoServerAnsweringAsksForACheck(t *testing.T) {
	assertHint(t, HintNoneAlive, hintInput(noneAlive))
}

func TestServerForWhitelistsInAutoAsksForACheck(t *testing.T) {
	assertHint(t, HintWhitelistTier, hintInput(secondTier))
}

func TestHealthyFirstTierAsksNothing(t *testing.T) {
	assertHint(t, "", hintInput(healthy))
}

func TestServerForWhitelistsOnceWhitelistsAreFoundAsksNothing(t *testing.T) {
	assertHint(t, "", change(hintInput(secondTier), func(in *HintInput) { in.WhitelistsDetected = true }))
	// No server answering still counts: the whitelists may have ended, or the servers for them died.
	assertHint(t, HintNoneAlive, change(hintInput(noneAlive), func(in *HintInput) { in.WhitelistsDetected = true }))
}

func TestAutoWhitelistCountsOnlyWhenNoServerAnswers(t *testing.T) {
	// Its second tier holds the ordinary servers: running on one says nothing about whitelists.
	assertHint(t, "", hintInput(with(secondTier, func(s *SelectorStatus) { s.SelectorTag = autoWhitelistTag })))
	assertHint(t, HintNoneAlive, hintInput(with(noneAlive, func(s *SelectorStatus) { s.SelectorTag = autoWhitelistTag })))
}

func TestOtherSelectorsAndNoSelectorAskNothing(t *testing.T) {
	assertHint(t, "", hintInput(with(noneAlive, func(s *SelectorStatus) { s.SelectorTag = "other" })))
	assertHint(t, "", hintInput(SelectorStatus{Phase: SelectorIdle, SelectedPriority: -1}))
	assertHint(t, "", hintInput(SelectorStatus{}))
	assertHint(t, "", hintInput(with(noneAlive, func(s *SelectorStatus) { s.Phase = SelectorMeasuring })))
	assertHint(t, "", change(hintInput(noneAlive), func(in *HintInput) { in.AutoTag, in.AutoWhitelistTag = "", "" }))
	// A selector without a tag never matches a managed one that is not there.
	assertHint(t, "", change(hintInput(with(noneAlive, func(s *SelectorStatus) { s.SelectorTag = "" })),
		func(in *HintInput) { in.AutoWhitelistTag = "" }))
}

func TestSuspendedOrNotYetProbedCoreAsksNothing(t *testing.T) {
	assertHint(t, "", hintInput(with(noneAlive, func(s *SelectorStatus) { s.Suspended = true })))
	assertHint(t, "", hintInput(with(noneAlive, func(s *SelectorStatus) { s.CorePhase = "starting" })))
	assertHint(t, "", hintInput(with(noneAlive, func(s *SelectorStatus) { s.RoundsCompleted = 0 })))
	assertHint(t, "", hintInput(with(noneAlive, func(s *SelectorStatus) { s.MembersProbed = 0 })))
}

func TestPinnedServerForWhitelistsAsksNothing(t *testing.T) {
	assertHint(t, "", hintInput(with(secondTier, func(s *SelectorStatus) { s.Pinned = "wl-server" })))
}

func TestOnlyAutoInAMobileNetworkWithTheScreenOn(t *testing.T) {
	base := hintInput(noneAlive)
	assertHint(t, "", change(base, func(in *HintInput) { in.Mode = smart }))
	assertHint(t, "", change(base, func(in *HintInput) { in.Mode = nil }))
	assertHint(t, "", change(base, func(in *HintInput) { in.HasNetwork = false }))
	assertHint(t, "", change(base, func(in *HintInput) { in.Cellular = false }))
	assertHint(t, "", change(base, func(in *HintInput) { in.ScreenOn = false }))
}

func TestAtMostOnceAMinuteAfterAnyCheck(t *testing.T) {
	base := hintInput(noneAlive)
	assertHint(t, "", change(base, func(in *HintInput) { in.LastCheckMs = ms(hintNow - HintMinIntervalMs + 1) }))
	assertHint(t, HintNoneAlive, change(base, func(in *HintInput) { in.LastCheckMs = ms(hintNow - HintMinIntervalMs) }))
	assertHint(t, HintNoneAlive, change(base, func(in *HintInput) { in.LastCheckMs = nil }))
}

func TestACheckInFlightIsNotCancelled(t *testing.T) {
	assertHint(t, "", change(hintInput(noneAlive), func(in *HintInput) { in.CheckRunning = true }))
}

func TestSameResultRepeatsStopAfterTheLimit(t *testing.T) {
	assertHint(t, HintNoneAlive, change(hintInput(noneAlive), func(in *HintInput) { in.HintsInRow = HintMaxInRow - 1 }))
	assertHint(t, "", change(hintInput(noneAlive), func(in *HintInput) { in.HintsInRow = HintMaxInRow }))
}

// ---------------------------------------------------------------------------------------------------- SelectorHintLiftTest

// The SelectorHintLiftTest input: whitelists found in this Wi-Fi network, the last check a minute ago, «Авто» back
// from a server for whitelists a moment ago, after the last check.
func liftInput(status SelectorStatus) HintInput {
	in := hintInput(status)
	in.Cellular = false
	in.WhitelistsDetected = true
	in.ReturnedMs = ms(hintNow - 1_000)
	return in
}

func TestFirstTierSignalsTheWayBack(t *testing.T) {
	for _, c := range []struct {
		status SelectorStatus
		want   HintReason
	}{
		{healthy, HintOrdinaryTier},
		{with(healthy, func(s *SelectorStatus) { s.Pinned = "server" }), ""},
		{with(healthy, func(s *SelectorStatus) { s.RoundsCompleted = 0 }), ""},
		{with(healthy, func(s *SelectorStatus) { s.SelectedPriority = -1 }), ""},
	} {
		if got := HintSignal(c.status); got != c.want {
			t.Errorf("HintSignal(%+v) = %q, want %q", c.status, got, c.want)
		}
	}
}

func TestBackOnAnOrdinaryServerWithWhitelistsFoundChecksInWifiAndMobile(t *testing.T) {
	assertHint(t, HintOrdinaryTier, liftInput(healthy))
	assertHint(t, HintOrdinaryTier, change(liftInput(healthy), func(in *HintInput) { in.Cellular = true }))
}

func TestNoWayBackWithoutWhitelistsFound(t *testing.T) {
	assertHint(t, "", change(liftInput(healthy), func(in *HintInput) { in.WhitelistsDetected = false }))
	assertHint(t, "", change(liftInput(healthy), func(in *HintInput) { in.WhitelistsDetected, in.NormalDetected = false, true }))
}

func TestNoWayBackWhenPinnedBeforeTheFirstRoundOrForAutoWhitelist(t *testing.T) {
	assertHint(t, "", liftInput(with(healthy, func(s *SelectorStatus) { s.Pinned = "server" })))
	assertHint(t, "", liftInput(with(healthy, func(s *SelectorStatus) { s.RoundsCompleted = 0 })))
	assertHint(t, "", liftInput(with(healthy, func(s *SelectorStatus) { s.SelectorTag = autoWhitelistTag })))
	assertHint(t, "", liftInput(with(healthy, func(s *SelectorStatus) { s.SelectorTag = "other" })))
}

func TestWayBackOnlyInAutoWithTheScreenOnAndNoCheckRunning(t *testing.T) {
	base := liftInput(healthy)
	assertHint(t, "", change(base, func(in *HintInput) { in.Mode = smart }))
	assertHint(t, "", change(base, func(in *HintInput) { in.ScreenOn = false }))
	assertHint(t, "", change(base, func(in *HintInput) { in.CheckRunning = true }))
	assertHint(t, "", change(base, func(in *HintInput) { in.HasNetwork = false }))
}

func TestWayBackWaitsAMinuteAndStopsAfterTheLimit(t *testing.T) {
	base := liftInput(healthy)
	assertHint(t, "", change(base, func(in *HintInput) { in.LastCheckMs = ms(hintNow - HintMinIntervalMs + 1) }))
	assertHint(t, HintOrdinaryTier, change(base, func(in *HintInput) { in.LastCheckMs = nil }))
	assertHint(t, HintOrdinaryTier, change(base, func(in *HintInput) { in.HintsInRow = HintMaxInRow - 1 }))
	assertHint(t, "", change(base, func(in *HintInput) { in.HintsInRow = HintMaxInRow }))
}

// No server answering stays a hint of a mobile network only.
func TestNoneAliveStaysMobileOnly(t *testing.T) {
	ordinary := change(liftInput(healthy), func(in *HintInput) { in.WhitelistsDetected = false })
	assertHint(t, "", change(ordinary, func(in *HintInput) { in.Status = noneAlive }))
	assertHint(t, HintNoneAlive, change(ordinary, func(in *HintInput) { in.Status, in.Cellular = noneAlive, true }))
}

// The user's report of Crown 1.0.0-pre.16 on Wi-Fi: «Авто» fell back to a server for whitelists 3–7 s after whitelists
// came, and the routing stayed «Умный», since only a mobile network asked for a check on it. The fall back hints in
// any network.
func TestFallBackToTheWhitelistTierHintsInWiFi(t *testing.T) {
	wifi := change(liftInput(healthy), func(in *HintInput) { in.WhitelistsDetected, in.Status = false, secondTier })
	assertHint(t, HintWhitelistTier, wifi)
	assertHint(t, HintWhitelistTier, change(wifi, func(in *HintInput) { in.Cellular = true }))
	// Found already, nothing to check.
	assertHint(t, "", change(wifi, func(in *HintInput) { in.WhitelistsDetected = true }))
}

func TestTierChanged(t *testing.T) {
	seen := func(network int, tag string, reason HintReason) *TierSeen[int] {
		return &TierSeen[int]{Network: network, SelectorTag: tag, Reason: reason}
	}
	for _, c := range []struct {
		last *TierSeen[int]
		now  TierSeen[int]
		want bool
	}{
		{nil, *seen(1, autoTag, HintWhitelistTier), false},
		{seen(1, autoTag, HintOrdinaryTier), *seen(1, autoTag, HintWhitelistTier), true},
		{seen(1, autoTag, HintWhitelistTier), *seen(1, autoTag, HintOrdinaryTier), true},
		{seen(1, autoTag, HintWhitelistTier), *seen(1, autoTag, HintWhitelistTier), false},
		{seen(2, autoTag, HintOrdinaryTier), *seen(1, autoTag, HintWhitelistTier), false},
		{seen(1, autoWhitelistTag, HintOrdinaryTier), *seen(1, autoTag, HintWhitelistTier), false},
	} {
		if got := HintTierChanged(c.last, c.now); got != c.want {
			t.Errorf("HintTierChanged(%v, %+v) = %v, want %v", deref(c.last), c.now, got, c.want)
		}
	}
}

func TestAfterAnOrdinaryNetworkAHintAtWhitelistsWaitsFifteenSeconds(t *testing.T) {
	normal := change(liftInput(healthy), func(in *HintInput) {
		in.Cellular, in.WhitelistsDetected, in.NormalDetected = true, false, true
	})
	soon := hintNow - HintMinIntervalAfterNormalMs
	at := func(base HintInput, status SelectorStatus, last int64) HintInput {
		return change(base, func(in *HintInput) { in.Status, in.LastCheckMs = status, ms(last) })
	}
	assertHint(t, HintWhitelistTier, at(normal, secondTier, soon))
	assertHint(t, HintNoneAlive, at(normal, noneAlive, soon))
	assertHint(t, "", at(normal, secondTier, soon+1))
	// Without an ordinary network found here the minute holds.
	unknown := change(normal, func(in *HintInput) { in.NormalDetected = false })
	assertHint(t, "", at(unknown, secondTier, soon))
	assertHint(t, "", at(unknown, noneAlive, hintNow-HintMinIntervalMs+1))
	assertHint(t, HintWhitelistTier, at(unknown, secondTier, hintNow-HintMinIntervalMs))
}

func TestAnOrdinaryServerNeverLeftAsksNothing(t *testing.T) {
	base := liftInput(healthy)
	// Whitelists found while «Авто» still ran on an ordinary server: no return, no check, no hint spent.
	assertHint(t, "", change(base, func(in *HintInput) { in.ReturnedMs = nil }))
	assertHint(t, "", change(base, func(in *HintInput) { in.ReturnedMs, in.LastCheckMs = nil, nil }))
	// A return before any check of this session counts.
	assertHint(t, HintOrdinaryTier, change(base, func(in *HintInput) { in.ReturnedMs, in.LastCheckMs = ms(1), nil }))
}

func TestOneCheckPerReturnAfterTheLastCheck(t *testing.T) {
	base := liftInput(healthy)
	// The return came before the last check: that check already saw it.
	assertHint(t, "", change(base, func(in *HintInput) { in.ReturnedMs = ms(hintNow - HintMinIntervalMs - 1) }))
	assertHint(t, "", change(base, func(in *HintInput) { in.ReturnedMs = ms(hintNow - HintMinIntervalMs) }))
	// A return right after a check waits out the minute, then checks.
	early := change(base, func(in *HintInput) { in.LastCheckMs, in.ReturnedMs = ms(hintNow-10_000), ms(hintNow-5_000) })
	assertHint(t, "", early)
	assertHint(t, HintOrdinaryTier, change(early, func(in *HintInput) { in.NowMs = hintNow + 50_000 }))
}

func TestOnlyAReturnOfTheSameSelectorInTheSameNetworkFromTheServersForWhitelistsCounts(t *testing.T) {
	const network int64 = 5
	back := TierSeen[int64]{network, autoTag, HintOrdinaryTier}
	up := TierSeen[int64]{network, autoTag, HintWhitelistTier}
	for _, c := range []struct {
		last *TierSeen[int64]
		now  TierSeen[int64]
		want bool
	}{
		{&up, back, true},
		{nil, back, false},
		{&back, back, false},
		{&TierSeen[int64]{network, "other", HintWhitelistTier}, back, false},
		{&TierSeen[int64]{6, autoTag, HintWhitelistTier}, back, false},
		{&back, up, false},
	} {
		if got := HintReturned(c.last, c.now); got != c.want {
			t.Errorf("HintReturned(%v, %+v) = %v, want %v", deref(c.last), c.now, got, c.want)
		}
	}
}

func TestAResultInMemoryAnswersTheHintWithoutTheDatabase(t *testing.T) {
	for _, c := range []struct {
		reason HintReason
		regime *Regime
		want   bool
	}{
		{HintWhitelistTier, regimePtr(Whitelist), true},
		{HintOrdinaryTier, regimePtr(Normal), true},
		{HintWhitelistTier, regimePtr(Normal), false},
		{HintOrdinaryTier, regimePtr(Whitelist), false},
		// No internet stores nothing: the result in force is the stored one.
		{HintOrdinaryTier, regimePtr(NoInternet), false},
		{HintWhitelistTier, regimePtr(NoInternet), false},
		{HintOrdinaryTier, nil, false},
		{HintNoneAlive, regimePtr(Whitelist), false},
	} {
		if got := HintAnswered(c.reason, c.regime); got != c.want {
			t.Errorf("HintAnswered(%q, %v) = %v, want %v", c.reason, deref(c.regime), got, c.want)
		}
	}
}

// ---------------------------------------------------------------------------------------------------- SelectorHintCellularTest

// The watcher's poll asks the system whether the network is mobile only after HintDecide as if mobile found a
// reason: that must skip only what HintDecide refuses in the real network too. Every combination of what the stored
// state, the system and memory may say.
func TestAMobileNetworkOnlyAddsReasons(t *testing.T) {
	statuses := []SelectorStatus{healthy, noneAlive, secondTier}
	lastChecks := []*int64{nil, ms(hintNow - 1), ms(hintNow - 14_999), ms(hintNow - 15_000), ms(hintNow - 59_999),
		ms(hintNow - 60_000), ms(hintNow - 600_000)}
	returns := []*int64{nil, ms(hintNow - 30_000), ms(hintNow - 1)}
	bools := []bool{false, true}
	checked := 0
	for _, status := range statuses {
		for _, whitelists := range bools {
			for _, normal := range bools {
				for _, running := range bools {
					for hints := 0; hints <= 4; hints++ {
						for _, last := range lastChecks {
							for _, returned := range returns {
								in := HintInput{
									Status: status, AutoTag: autoTag, AutoWhitelistTag: autoWhitelistTag, Mode: auto,
									HasNetwork: true, ScreenOn: true, WhitelistsDetected: whitelists, CheckRunning: running,
									NowMs: hintNow, LastCheckMs: last, HintsInRow: hints, NormalDetected: normal,
									ReturnedMs: returned,
								}
								in.Cellular = false
								if HintDecide(in) == "" {
									continue
								}
								checked++
								in.Cellular = true
								if HintDecide(in) == "" {
									t.Errorf("a mobile network drops the reason of %s", describe(in))
								}
							}
						}
					}
				}
			}
		}
	}
	if checked == 0 {
		t.Error("no combination gives a reason outside a mobile network")
	}
}
