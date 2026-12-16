package auto

import (
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"ThroneCore/crown/overlay"
	"ThroneCore/crown/regime"
	"ThroneCore/crown/selector/crownauto"
)

const (
	rule = overlay.ModeDefault
	wl   = overlay.ModeWhitelist
)

// FolkiDevv/Crown#141: 9 network changes with whitelists in both networks switched the rules 18 times; with the hold,
// none.
func TestNineNetworkChangesWithWhitelistsInBothSwitchNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.prober.set(netA, answer{result: whitelistNet, delay: time.Second})
		h.prober.set(netB, answer{result: whitelistNet, delay: time.Second})
		h.w.StartSession()
		h.step(2 * time.Second)
		core := h.attach()
		if core.Mode() != wl {
			t.Fatalf("the core started in %q", core.Mode())
		}
		for i := range 9 {
			next := netB
			if i%2 == 1 {
				next = netA
			}
			h.net.set(next)
			synctest.Wait()
			h.expectWanted(wl)
			h.step(5 * time.Second)
			h.expectWanted(wl)
		}
		h.expectSwitches(core)
		if got := len(h.prober.all()); got != 10 {
			t.Fatalf("%d checks, want one per network change and the first", got)
		}
		if got := h.journal.count("whitelist applied"); got != 10 {
			t.Fatalf("%d verdicts applied, want 10", got)
		}
	})
}

// FolkiDevv/Crown#141: a new network without a result keeps the rules in force for 10 s, then the smart rules until
// its verdict.
func TestNewNetworkWithoutResultHoldsTenSeconds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.prober.set(netA, answer{result: whitelistNet, delay: time.Second})
		release := make(chan struct{})
		h.prober.set(netB, answer{result: whitelistNet, release: release})
		h.w.StartSession()
		h.step(2 * time.Second)
		core := h.attach()

		h.net.set(netB)
		synctest.Wait()
		if !h.w.State().Held {
			t.Fatal("no hold after the change")
		}
		h.step(9900 * time.Millisecond)
		h.expectSwitches(core)
		h.step(200 * time.Millisecond)
		h.expectSwitches(core, rule)
		h.expectLogged("network 2 has no result after 10000 ms")
		if h.w.State().Held {
			t.Fatal("the hold outlived 10 s")
		}

		close(release)
		synctest.Wait()
		h.expectSwitches(core, rule, wl)
		h.expectVerdict(ptr(regime.Whitelist))
	})
}

// FolkiDevv/Crown#141: a network that comes back sooner than 2.5 s while its result is in force changes nothing and
// is not checked again.
func TestNetworkBackWithinSettleChangesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.prober.set(netA, answer{result: whitelistNet, delay: time.Second})
		release := make(chan struct{})
		h.prober.set(netB, answer{result: normalNet, release: release})
		h.w.StartSession()
		h.step(2 * time.Second)
		core := h.attach()

		h.net.set(netB)
		h.step(time.Second)
		h.net.set(netA)
		synctest.Wait()
		h.expectLogged("network 1 came back while its result whitelist was in force: nothing changes, no new check")
		if a, b := h.prober.count(netA), h.prober.count(netB); a != 1 || b != 1 {
			t.Fatalf("checks: %d of A, %d of B; want 1 and 1", a, b)
		}
		if h.w.State().Held {
			t.Fatal("the hold runs on")
		}

		// The check of B ends later: it is not the latest any more.
		close(release)
		synctest.Wait()
		h.expectLogged("result normal discarded, a newer check replaced it")
		h.step(30 * time.Second)
		h.expectSwitches(core)
		h.expectWanted(wl)
		if a := h.prober.count(netA); a != 1 {
			t.Fatalf("A checked %d times", a)
		}
	})
}

// FolkiDevv/Crown#141: back in a network checked in the last 30 min, its verdict applies after 2.5 s and its check
// confirms it.
func TestRecentVerdictAppliesAfterSettleAndCheckConfirms(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.prober.set(netA, answer{result: whitelistNet, delay: time.Second})
		h.prober.set(netB, answer{result: normalNet, delay: time.Second})
		h.w.StartSession()
		h.step(2 * time.Second)
		core := h.attach()

		h.net.set(netB)
		h.step(5 * time.Second)
		h.expectSwitches(core, rule)

		release := make(chan struct{})
		h.prober.set(netA, answer{result: whitelistNet, release: release})
		h.net.set(netA)
		h.step(2400 * time.Millisecond)
		h.expectSwitches(core, rule)
		h.step(200 * time.Millisecond)
		h.expectSwitches(core, rule, wl)
		h.expectLogged("network 1 held 2500 ms: its result whitelist from 8 s ago applied, its check confirms it")

		close(release)
		synctest.Wait()
		if got := h.journal.count("on network 1: whitelist applied"); got != 2 {
			t.Fatalf("A's check applied its verdict %d times, want 2 (the first and the confirmation)", got)
		}
		h.expectSwitches(core, rule, wl)
		h.expectVerdict(ptr(regime.Whitelist))
	})
}

// FolkiDevv/Crown#143: the check of the session's start that ends before the core starts gives the mode it starts
// in: no switch after it.
func TestSessionCheckBeforeCoreStartGivesTheInitialMode(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.prober.set(netA, answer{result: whitelistNet, delay: time.Second})
		h.w.StartSession()
		h.expectWanted(rule)
		h.step(2 * time.Second)
		h.expectWanted(wl)
		core := h.attach()
		h.step(time.Minute)
		h.expectSwitches(core)
		if !h.w.State().WhitelistRules {
			t.Fatal("the state says the whitelist rules do not run")
		}
	})
}

// FolkiDevv/Crown#143: the first network of a session holds the result of the last session, without the settle time,
// so a core that starts before the check ends does not go to the smart rules and back.
func TestFirstNetworkOfSessionHoldsTheLastResult(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.prober.set(netA, answer{result: whitelistNet, delay: time.Second})
		h.w.StartSession()
		h.step(2 * time.Second)
		h.w.StopSession()

		// The network changes while no session runs.
		h.net.set(netC)
		h.prober.set(netC, answer{result: whitelistNet, delay: 3 * time.Second})
		h.w.StartSession()
		synctest.Wait()
		h.expectLogged("the result of network 1 stays in force until 3 holds 0 ms and has its own result")
		h.expectWanted(wl)
		core := h.attach()
		h.step(4 * time.Second)
		h.expectSwitches(core)
		h.expectVerdict(ptr(regime.Whitelist))
		h.expectLogged("physical network 3 (eth3), cellular true")
	})
}

// traffic-modes «Результат проверки относится только к своей сети»: the user changed the mode during the check.
func TestModeChangedDuringCheckDiscardsTheResult(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		release := make(chan struct{})
		h.prober.set(netA, answer{result: normalNet, release: release})
		h.w.StartSession()
		synctest.Wait()
		h.w.SetTrafficMode(&whitelist, 2, false)
		close(release)
		synctest.Wait()
		h.expectLogged("check #1 on network 1: result normal discarded, the mode was changed by the user")
		h.expectVerdict(nil)
		if h.w.State().Warn {
			t.Fatal("a warning without a verdict")
		}
	})
}

// traffic-modes «Повтор проверки без вердикта»: the network went away during the check; retries after 5, 15, 30 and
// 60 s, each with its second look 3 s later, then none.
func TestNetworkGoneDuringCheckRetries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.prober.set(netA, answer{result: goneNet})
		h.w.StartSession()
		h.step(10 * time.Minute)
		var at []time.Duration
		for _, call := range h.prober.all() {
			at = append(at, call.at)
		}
		want := []time.Duration{0, 3, 8, 11, 26, 29, 59, 62, 122, 125}
		for i := range want {
			want[i] *= time.Second
		}
		if !slices.Equal(at, want) {
			t.Fatalf("checks at %v, want %v", at, want)
		}
		h.expectLogged("retry 1/4 after the network went away in network 1 in 5000 ms")
		h.expectLogged("retry 2/4 after the network went away in network 1 in 15000 ms")
		h.expectLogged("no more retries in network 1 (after the network went away)")
		h.expectVerdict(nil)
	})
}

// Whitelists with an allowed address silent get a second look 3 s later, and its verdict is taken.
func TestPartialWhitelistsGetASecondLook(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		partial := whitelistNet
		partial.Allowed = []regime.ProbeOutcome{regime.Reachable, regime.Timeout}
		h.prober.set(netA, answer{result: partial})
		h.w.StartSession()
		synctest.Wait()
		h.expectVerdict(nil)
		h.expectLogged("check #1 on network 1: partial, checking again in 3000 ms")
		h.prober.set(netA, answer{result: whitelistNet})
		h.step(3 * time.Second)
		h.expectLogged("check #1 on network 1 (second look): allowed 2/2, blocked 0/2 reachable")
		h.expectVerdict(ptr(regime.Whitelist))
		if calls := h.prober.all(); len(calls) != 2 || calls[1].at != 3*time.Second {
			t.Fatalf("checks %+v", calls)
		}
	})
}

// «No internet» rules a rebuild out only while the watcher checks: after a change to «Умный» nothing checks it again.
func TestNetworkUnusableOnlyWhileChecking(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.prober.set(netA, answer{result: noInternet})
		h.w.StartSession()
		synctest.Wait()
		if !h.w.State().NetworkUnusable {
			t.Fatal("no internet in «Авто» does not make the network unusable")
		}
		h.w.SetTrafficMode(&smart, 2, false)
		if h.w.State().NetworkUnusable {
			t.Fatal("a finding outside the checks rules a rebuild out")
		}
		h.w.SetTrafficMode(&smart, 3, true)
		if !h.w.State().NetworkUnusable {
			t.Fatal("a server for whitelists is checked, its finding counts")
		}
	})
}

// A retry that finds the network working takes its verdict; a network change cancels a retry waiting.
func TestRetryFindsTheNetworkWorkingAndNetworkChangeCancelsRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.prober.set(netA, answer{result: noInternet})
		h.w.StartSession()
		synctest.Wait()
		h.expectVerdict(ptr(regime.NoInternet))
		if !h.w.State().NetworkUnusable {
			t.Fatal("no internet does not make the network unusable")
		}
		h.prober.set(netA, answer{result: whitelistNet})
		h.step(5 * time.Second)
		h.expectVerdict(ptr(regime.Whitelist))
		h.expectLogged("(retry 1/4 after no internet) started")

		// No internet again in B, then a change before its retry: the retry never runs.
		h.prober.set(netB, answer{result: noInternet})
		h.net.set(netB)
		h.step(time.Second)
		h.net.set(netC)
		h.step(time.Minute)
		if got := h.prober.count(netB); got != 1 {
			t.Fatalf("B checked %d times after it was left", got)
		}
	})
}

// traffic-modes «Моменты проверки белых списков»: a hint that no server of «Авто» answers starts a check, at most 3
// in a row while the result stays the same. On the desktop every network counts as possibly mobile.
func TestNoneAliveHintChecksAtMostThreeInARow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.prober.set(netA, answer{result: normalNet})
		h.prober.set(netB, answer{result: normalNet})
		h.w.StartSession()
		synctest.Wait()
		core := h.attach()
		core.emit(crownauto.Event{Policy: "auto", Kind: crownauto.EventNoAnswer})
		h.step(5 * time.Minute)
		h.expectLogged("(hint 1/3 in this network: no server of the auto-selector answers, tier -1) started")
		h.expectLogged("hint 3/3")
		if got := h.journal.count("hint 4/3"); got != 0 {
			t.Fatal("a fourth hint check in a row")
		}
		if got := h.prober.count(netA); got != 4 {
			t.Fatalf("A checked %d times, want the session's check and 3 on hints", got)
		}
		// After a result after a normal one here, 15 s is the interval (regime.HintMinIntervalAfterNormalMs).
		calls := h.prober.all()
		if calls[1].at != 15*time.Second {
			t.Fatalf("first hint check at %v", calls[1].at)
		}

		// A new network starts the count again.
		h.net.set(netB)
		h.step(time.Minute)
		if got := h.prober.count(netB); got < 2 {
			t.Fatalf("B checked %d times, the hints did not start again", got)
		}
	})
}

// traffic-modes «Проверка после снятия белых списков»: «Авто» came back from a server for whitelists to an ordinary
// one by itself: one check.
func TestReturnToOrdinaryServerChecksOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.prober.set(netA, answer{result: whitelistNet})
		h.w.StartSession()
		synctest.Wait()
		core := h.attach()
		core.emit(onTier(1))
		h.step(2 * time.Minute)
		if got := h.prober.count(netA); got != 1 {
			t.Fatalf("A checked %d times on the whitelist tier with whitelists found", got)
		}
		h.prober.set(netA, answer{result: normalNet})
		core.emit(onTier(0))
		h.step(5 * time.Second)
		h.expectLogged("«Авто» returned to an ordinary server")
		h.expectSwitches(core, rule)
		h.step(5 * time.Minute)
		if got := h.prober.count(netA); got != 2 {
			t.Fatalf("A checked %d times, want one check on the return", got)
		}
	})
}

// The whitelist rules put the servers for whitelists of «Авто» first, so its selection stays on them when the ordinary
// servers answer again: their event (crownauto.EventTierAnswers) is the return, with its one check, and the rules of
// the routing profile follow a normal result.
func TestOrdinaryServersAnsweringAgainUnderTheWhitelistRulesCheckOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.prober.set(netA, answer{result: whitelistNet})
		h.w.StartSession()
		synctest.Wait()
		core := h.attach()
		if !core.prefers("auto") {
			t.Fatal("the whitelist rules run, the servers for whitelists are not first")
		}
		core.emit(onTier(1))
		h.step(2 * time.Minute)
		if got := h.prober.count(netA); got != 1 {
			t.Fatalf("A checked %d times on the whitelist tier with whitelists found", got)
		}
		h.prober.set(netA, answer{result: normalNet})
		core.emit(crownauto.Event{Policy: "auto", Kind: crownauto.EventTierAnswers, Tier: 0})
		h.step(5 * time.Second)
		h.expectLogged("«Авто» returned to an ordinary server")
		h.expectSwitches(core, rule)
		if core.prefers("auto") {
			t.Fatal("the servers for whitelists stay first under the rules of the routing profile")
		}
		h.step(5 * time.Minute)
		if got := h.prober.count(netA); got != 2 {
			t.Fatalf("A checked %d times, want one check on the return", got)
		}
	})
}

// The ordinary servers answer again under the whitelist rules, the check still finds whitelists, they go silent and
// answer again later: that second return gets its check too.
func TestEveryReturnOfTheOrdinaryServersGetsItsCheck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.prober.set(netA, answer{result: whitelistNet})
		h.w.StartSession()
		synctest.Wait()
		core := h.attach()
		core.emit(onTier(1))
		h.step(2 * time.Minute)
		answers := crownauto.Event{Policy: "auto", Kind: crownauto.EventTierAnswers, Tier: 0}
		core.emit(answers)
		h.step(2 * time.Minute)
		if got := h.prober.count(netA); got != 2 {
			t.Fatalf("A checked %d times, want one check on the first return", got)
		}
		core.emit(crownauto.Event{Policy: "auto", Kind: crownauto.EventTierSilent, Tier: 0})
		h.step(2 * time.Minute)
		if got := h.prober.count(netA); got != 2 {
			t.Fatalf("A checked %d times while the ordinary servers are silent", got)
		}
		core.emit(answers)
		h.step(2 * time.Minute)
		if got := h.prober.count(netA); got != 3 {
			t.Fatalf("A checked %d times, want one check on the second return", got)
		}
		h.expectSwitches(core)
	})
}

// The user's report «сеть перешла в БС, сервер БС выбран, роутинг остался Smart»: an ordinary server that failed
// for a while in an ordinary network moved «Авто» to a server for whitelists, and its 3 hint checks, all ordinary, used
// up the count of the network. When whitelists came later and «Авто» fell back again, no check ran and the rules of
// the routing profile stayed. Each fall back now gets its checks.
func TestEveryFallBackToTheWhitelistTierGetsItsCheck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.prober.set(netA, answer{result: normalNet, delay: 2 * time.Second})
		h.w.StartSession()
		synctest.Wait()
		core := h.attach()
		core.emit(onTier(0))
		h.step(5 * time.Minute)

		// An ordinary server fails for a while: «Авто» on a server for whitelists, the checks find an ordinary network.
		core.emit(onTier(1))
		h.step(2 * time.Minute)
		core.emit(onTier(0))
		h.step(2 * time.Minute)
		h.expectLogged("hint 3/3")
		h.expectSwitches(core)

		// Whitelists come: «Авто» falls back again, a check finds them and the whitelist rules follow.
		h.prober.set(netA, answer{result: whitelistNet, delay: 2 * time.Second})
		checks := h.prober.count(netA)
		core.emit(onTier(1))
		h.step(10 * time.Second)
		if got := h.prober.count(netA); got != checks+1 {
			t.Fatalf("A checked %d times after the fall back, want one check more than %d", got, checks)
		}
		h.expectSwitches(core, wl)
	})
}

// FolkiDevv/Crown#143: the end of the session (a disconnect or a failed start) cancels the check in flight.
func TestSessionEndCancelsTheCheck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.prober.set(netA, answer{result: whitelistNet, release: make(chan struct{})})
		h.w.StartSession()
		synctest.Wait()
		if !h.w.State().Checking {
			t.Fatal("no check runs")
		}
		h.w.StopSession()
		synctest.Wait()
		if calls := h.prober.all(); len(calls) != 1 || !calls[0].cancelled {
			t.Fatalf("checks %+v, want one cancelled", calls)
		}
		h.expectLogged("the session ended, the check in flight is cancelled")
		h.expectLogged("check #1 on network 1 cancelled, its result is discarded")
		if h.net.subscribed() != 0 {
			t.Fatal("still subscribed to the network")
		}
		state := h.w.State()
		if state.Session || state.Checking {
			t.Fatalf("state after the end %+v", state)
		}
		// Nothing is checked without a session: not a change, not a request.
		h.net.set(netB)
		h.w.RequestCheck("«Авто» chosen")
		h.step(20 * time.Minute)
		if got := len(h.prober.all()); got != 1 {
			t.Fatalf("%d checks without a session", got)
		}
	})
}

// traffic-modes «Моменты проверки белых списков»: every 15 minutes, in every network on the desktop.
func TestEveryNetworkIsCheckedEveryFifteenMinutes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.prober.set(netA, answer{result: normalNet})
		h.w.StartSession()
		h.step(31 * time.Minute)
		if got := h.prober.count(netA); got != 3 {
			t.Fatalf("A (not cellular) checked %d times in 31 min", got)
		}
		h.expectLogged("15-minute timer")
	})
}

// traffic-modes «Проверка сети при настройках для белых списков» and «Подсказка вне зоны белых списков»: the mode
// «Белые списки» is checked, the result is kept and routes nothing; the warning waits for a running core.
func TestWhitelistModeChecksForTheWarningOnly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.w.SetTrafficMode(&whitelist, 2, false)
		h.prober.set(netA, answer{result: normalNet})
		h.w.StartSession()
		synctest.Wait()
		state := h.w.State()
		if state.ZoneUse != regime.ZoneMode || state.Warn {
			t.Fatalf("before the core runs: zone %q, warn %v", state.ZoneUse, state.Warn)
		}
		core := h.attach()
		if !h.w.State().Warn {
			t.Fatal("no warning in a network without whitelists")
		}
		h.expectSwitches(core)

		// A server for whitelists chosen by hand in «Умный» counts too; «Умный» alone checks nothing.
		h.w.SetTrafficMode(&smart, 3, true)
		h.w.RequestCheck("a server for whitelists chosen")
		synctest.Wait()
		if state := h.w.State(); state.ZoneUse != regime.ZoneServer || !state.Warn {
			t.Fatalf("server for whitelists: zone %q, warn %v", state.ZoneUse, state.Warn)
		}
		h.w.SetTrafficMode(&smart, 4, false)
		h.w.RequestCheck("«Умный» chosen")
		synctest.Wait()
		h.expectLogged("skipped: the mode is «smart», not «Авто», and no configuration for whitelists is in effect")
		if got := h.prober.count(netA); got != 2 {
			t.Fatalf("A checked %d times", got)
		}
		if h.w.State().Warn {
			t.Fatal("a warning without a configuration for whitelists")
		}
		h.expectSwitches(core)
	})
}

// The user chose «Авто» back: the client asks for a check, the mode syncs at once.
func TestChoosingAutoSyncsAndChecks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.prober.set(netA, answer{result: whitelistNet})
		h.w.StartSession()
		synctest.Wait()
		core := h.attach()
		h.w.SetTrafficMode(&smart, 2, false)
		h.expectSwitches(core, rule)
		h.w.SetTrafficMode(&auto, 3, false)
		h.expectSwitches(core, rule, wl)
		h.w.RequestCheck("«Авто» chosen")
		synctest.Wait()
		h.expectLogged("(«Авто» chosen) started")
		if got := h.prober.count(netA); got != 2 {
			t.Fatalf("A checked %d times", got)
		}
	})
}

// The probes get the TUN's mark of the running core; a lost network cancels the check, and the next one is checked.
func TestMarkAndLostNetwork(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.prober.set(netA, answer{result: normalNet})
		h.w.StartSession()
		synctest.Wait()
		h.w.Attach(Running{Core: newCore(rule), Mark: 0x2024})
		h.w.RequestCheck("test")
		synctest.Wait()
		if calls := h.prober.all(); calls[0].mark != 0 || calls[1].mark != 0x2024 {
			t.Fatalf("marks %#x, %#x", calls[0].mark, calls[1].mark)
		}
		since := h.w.NetworkSince()
		if since.IsZero() {
			t.Fatal("no NetworkSince")
		}

		h.prober.set(netA, answer{result: normalNet, release: make(chan struct{})})
		h.w.RequestCheck("test")
		synctest.Wait()
		h.net.set(0)
		synctest.Wait()
		if calls := h.prober.all(); !calls[2].cancelled {
			t.Fatal("the check went on without a network")
		}
		if !h.w.NetworkSince().IsZero() || h.w.State().Network != 0 {
			t.Fatal("a network without one")
		}
		h.prober.set(netB, answer{result: normalNet})
		h.step(time.Second)
		h.net.set(netB)
		synctest.Wait()
		if got := h.prober.count(netB); got != 1 {
			t.Fatalf("B checked %d times", got)
		}
		if !h.w.NetworkSince().After(since) {
			t.Fatal("NetworkSince did not move with the network")
		}
		h.w.Detach()
		if h.w.State().WhitelistRules {
			t.Fatal("whitelist rules without a core")
		}
	})
}
