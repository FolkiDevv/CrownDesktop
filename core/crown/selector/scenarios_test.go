package selector_test

import (
	"fmt"
	"testing"
	"time"

	S "ThroneCore/crown/selector"
	"ThroneCore/crown/selector/sim"
)

// The end-to-end scenarios of #204.

// Whitelists switch on mid-session: every ordinary server hangs, the server for whitelists answers. However many
// ordinary servers there are, the selection reaches it in one round: the watch notices, the selected server is checked
// once more while the backups of every tier are checked with it, and the server for whitelists answered in between.
func TestWhitelistsMidSessionMoveInOneRound(t *testing.T) {
	const onset = 15 * time.Minute
	for _, n := range []int{3, 30, 300} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			ordinary := names("o", n)
			servers := map[string]sim.Behavior{}
			for _, o := range ordinary {
				servers[o] = sim.Phases(sim.Answers(100*ms), sim.Phase{From: onset, Then: sim.Hangs()})
			}
			s := newSim(t, auto(ordinary, []string{"w1"}), servers)
			openOn(s, "auto", onset-time.Second, 3)
			s.Run(onset + time.Minute)

			at, why, ok := selectionAt(s, "auto", "w1", onset)
			require(t, s, ok, "never selected w1")
			limit := params.WatchInterval + 2*params.ProbeTimeout + 100*ms
			require(t, s, at-onset <= limit && why == S.ReasonFailover, "w1 at +%v (%s), want failover by +%v", at-onset, why, limit)
			require(t, s, !passed(s, "auto", S.Searching, S.Silent), "went silent")
			probes := s.Probes(onset, at+time.Millisecond)
			require(t, s, probes <= 10, "%d checks to move, want 10 at most whatever the group", probes)
			// Its connections close once the failure is sure: its retry misses the whole ProbeTimeout too.
			closed := closedOn(s, "o1")
			sure := at + params.RetryPause + params.ProbeTimeout + 10*ms
			require(t, s, len(closed) == 3 && closed[0].ClosedAt > at && closed[0].ClosedAt <= sure,
				"connections of o1 closed: %d, want after %v by %v", len(closed), at, sure)
			require(t, s, len(s.Selections("auto")) == 1, "selections: %v", s.Selections("auto"))
		})
	}
}

// The same, with the «Авто» watcher putting the servers for whitelists first: the selection goes up to the server that
// answered after the change at once, without closing anything; the connections of the hung server close once its
// failure is confirmed. The verdict comes before the watch notices the hung server: within its first deadline.
func TestWhitelistsPreferredMoveUpWithoutClosing(t *testing.T) {
	const onset, verdict = 15 * time.Minute, 15*time.Minute + 500*time.Millisecond
	ordinary := names("o", 30)
	servers := map[string]sim.Behavior{}
	for _, o := range ordinary {
		servers[o] = sim.Phases(sim.Answers(100*ms), sim.Phase{From: onset, Then: sim.Hangs()})
	}
	s := newSim(t, auto(ordinary, []string{"w1"}), servers)
	openOn(s, "auto", onset-time.Second, 2)
	s.At(verdict, S.PreferTier{Policy: "auto", Tier: 1})
	s.Run(onset + 2*time.Minute)

	at, why, ok := selectionAt(s, "auto", "w1", onset)
	require(t, s, ok && why == S.ReasonUp && at-verdict <= 200*ms, "w1 at +%v (%s), want up within 200 ms of the change", at-verdict, why)
	notifies := s.Notifies("auto")
	require(t, s, len(notifies) > 0 && notifies[0].Kind == S.TierChanged && notifies[0].Tier == 1, "notifies %v", notifies)
	closed := closedOn(s, "o1")
	require(t, s, len(closed) == 2 && closed[0].ClosedAt > at, "connections of o1: %d closed, at %v", len(closed), closed)
}

// Nobody answers: the selection stays, the checks grow rarer, no connection closes, and the watcher hears it once.
func TestNobodyAnswersHoldsAndSlowsDown(t *testing.T) {
	const onset = time.Minute
	servers := map[string]sim.Behavior{}
	for _, tag := range []string{"o1", "o2", "o3", "w1"} {
		servers[tag] = sim.Phases(sim.Answers(100*ms), sim.Phase{From: onset, Then: sim.Hangs()})
	}
	s := newSim(t, auto(names("o", 3), []string{"w1"}), servers)
	openOn(s, "auto", onset-time.Second, 3)
	s.Run(onset + 30*time.Minute)

	require(t, s, len(s.Selections("auto")) == 0, "the selection moved: %v", s.Selections("auto"))
	require(t, s, len(s.Closed()) == 0, "%d connections closed", len(s.Closed()))
	require(t, s, stateNow(s, "auto").State == S.Silent, "state %s", stateNow(s, "auto").State)
	notifies := s.Notifies("auto")
	require(t, s, len(notifies) == 1 && notifies[0].Kind == S.NoAnswer, "notifies %v", notifies)
	early, late := s.Probes(onset, onset+5*time.Minute), s.Probes(onset+25*time.Minute, onset+30*time.Minute)
	require(t, s, late > 0 && late*2 < early, "checks in the first 5 minutes %d, in the last 5 %d: not rarer", early, late)
	o1 := append(probesOf(s, "o1"), onset+30*time.Minute)
	for i := 1; i < len(o1); i++ {
		if o1[i] > onset+10*time.Minute {
			gap := o1[i] - o1[i-1]
			require(t, s, gap <= params.SilentPauseMax, "o1 unchecked for %v", gap)
		}
	}
}

// The network blinks for a few seconds, reported 200 ms late, with a dial failing in between: the checks fail in the
// meantime, and NetworkLost takes their results back. No connection closes, and the selection is the same after.
func TestNetworkBlipClosesNothing(t *testing.T) {
	const blip = 2 * time.Minute
	s := newSim(t, auto(names("o", 3), []string{"w1"}), nil)
	openOn(s, "auto", blip-time.Second, 3)
	s.Do(blip+100*ms, func() { s.Dial("auto") })
	s.Blip(blip, blip+3*time.Second, 200*ms)
	s.Do(blip+300*ms, func() {
		for _, server := range s.M.Snapshot().Servers {
			require(t, s, server.State == S.Working && server.LastBad.IsZero(), "%s %s, failed at %v after the loss: not taken back",
				server.Tag, server.State, server.LastBad)
		}
	})
	s.Run(blip + 5*time.Minute)

	require(t, s, visited(s, "auto", S.Offline), "never offline")
	require(t, s, len(s.Closed()) == 0, "%d connections closed", len(s.Closed()))
	require(t, s, len(s.Selections("auto")) == 0, "the selection moved: %v", s.Selections("auto"))
	require(t, s, stateNow(s, "auto").State == S.Running, "state %s", stateNow(s, "auto").State)
}

// One bad result of a live server moves nothing.
func TestOneBadResultMovesNothing(t *testing.T) {
	s := newSim(t, auto(names("o", 3), []string{"w1"}), map[string]sim.Behavior{
		"o1": sim.Phases(sim.Answers(100*ms), sim.Phase{From: time.Minute, Then: sim.Sequence(sim.Answers(100*ms), sim.Reply{Hang: true}, sim.Reply{OK: true, Latency: 300 * ms})}),
	})
	openOn(s, "auto", 30*sec, 3)
	s.Run(5 * time.Minute)

	require(t, s, passed(s, "auto", S.Running, S.Checking), "the bad result went unnoticed")
	require(t, s, backupAnsweredWhileChecking(s), "no backup answered while o1 was doubtful")
	require(t, s, len(s.Selections("auto")) == 0 && len(s.Closed()) == 0, "selections %v, closed %d", s.Selections("auto"), len(s.Closed()))
}

// One failed dial: the attempt goes to a backup, the selection and the other connections stay.
func TestOneFailedDialGoesToABackup(t *testing.T) {
	s := newSim(t, auto(names("o", 3), []string{"w1"}), map[string]sim.Behavior{
		"o1": sim.Phases(sim.Answers(100*ms), sim.Phase{From: time.Minute, Then: sim.Sequence(sim.Answers(100*ms), sim.Reply{})}),
	})
	openOn(s, "auto", 30*sec, 3)
	var retried *sim.Conn
	s.Do(time.Minute, func() { retried = s.Dial("auto") })
	s.Run(5 * time.Minute)

	require(t, s, retried != nil && retried.Server == "o2", "the dial went to %v", retried)
	require(t, s, len(s.Selections("auto")) == 0 && len(s.Closed()) == 0, "selections %v, closed %d", s.Selections("auto"), len(s.Closed()))
	require(t, s, serverNow(s, "o1").State == S.Working, "o1 %s", serverNow(s, "o1").State)
}

// A server that works and fails by turns wins neither the return to a higher tier nor the move to a faster server.
func TestFlappingServerWinsNothing(t *testing.T) {
	t.Run("return", func(t *testing.T) {
		cfg := S.Config{Policies: []S.PolicyConfig{{Tag: "auto", Tiers: [][]string{{"p1"}, {"b1"}}}}}
		s := newSim(t, cfg, map[string]sim.Behavior{
			"p1": sim.Phases(sim.Refuses(), sim.Phase{From: 30 * sec, Then: sim.Flaps(50 * ms)}),
		})
		s.Run(20 * time.Minute)
		selections := s.Selections("auto")
		require(t, s, len(selections) == 1 && selections[0].Server == "b1", "selections %v", selections)
	})
	t.Run("faster", func(t *testing.T) {
		cfg := S.Config{Policies: []S.PolicyConfig{{Tag: "auto", Tiers: [][]string{{"a1", "f1"}}}}}
		s := newSim(t, cfg, map[string]sim.Behavior{"a1": sim.Answers(300 * ms), "f1": sim.Flaps(50 * ms)})
		s.Run(20 * time.Minute)
		require(t, s, len(s.Selections("auto")) == 0, "selections %v", s.Selections("auto"))
	})
}

// The return to a higher tier waits for the hold and closes nothing.
func TestReturnUpWaitsForTheHoldAndClosesNothing(t *testing.T) {
	const back = 30 * sec
	cfg := S.Config{Policies: []S.PolicyConfig{{Tag: "auto", Tiers: [][]string{{"p1"}, {"b1"}}}}}
	s := newSim(t, cfg, map[string]sim.Behavior{
		"p1": sim.Phases(sim.Refuses(), sim.Phase{From: back, Then: sim.Answers(50 * ms)}),
	})
	openOn(s, "auto", 10*sec, 3)
	s.Run(5 * time.Minute)

	selections := s.Selections("auto")
	require(t, s, len(selections) == 2 && selections[1].Server == "p1" && selections[1].Reason == S.ReasonFailback, "selections %v", selections)
	at, _, _ := selectionAt(s, "auto", "p1", back)
	lastBad := back - params.RetryPauseMax // at most
	for _, p := range probesOf(s, "p1") {
		if p < back {
			lastBad = p
		}
	}
	require(t, s, at >= lastBad+params.Settle, "back up at %v, the last failure at %v", at, lastBad)
	require(t, s, len(s.Closed()) == 0, "%d connections closed", len(s.Closed()))
}

// A change of the preferred tier moves the selection only to a server that answered after the change.
func TestPreferredTierTakesOnlyAServerThatAnsweredSince(t *testing.T) {
	const change = 2 * time.Minute
	t.Run("answers", func(t *testing.T) {
		s := newSim(t, auto(names("o", 3), []string{"w1"}), nil)
		s.At(change, S.PreferTier{Policy: "auto", Tier: 1})
		s.Run(change + time.Minute)
		at, why, ok := selectionAt(s, "auto", "w1", 0)
		require(t, s, ok && at > change && why == S.ReasonUp, "w1 at %v (%s)", at, why)
		require(t, s, stateNow(s, "auto").Preferred == 1, "preferred %d", stateNow(s, "auto").Preferred)
	})
	t.Run("answered before only", func(t *testing.T) {
		s := newSim(t, auto(names("o", 3), []string{"w1"}), map[string]sim.Behavior{
			"w1": sim.Phases(sim.Answers(100*ms), sim.Phase{From: change, Then: sim.Hangs()}),
		})
		s.At(change, S.PreferTier{Policy: "auto", Tier: 1})
		s.Run(change + 10*time.Minute)
		require(t, s, len(s.Selections("auto")) == 0, "selections %v", s.Selections("auto"))
	})
	t.Run("back to ordinary", func(t *testing.T) {
		cfg := auto(names("o", 3), []string{"w1"})
		cfg.Policies[0].Preferred = 1
		s := newSim(t, cfg, nil)
		require(t, s, s.M.Selected("auto") == "w1", "first selection %s", s.M.Selected("auto"))
		s.At(change, S.PreferTier{Policy: "auto", Tier: 0})
		s.Run(change + time.Minute)
		at, why, ok := selectionAt(s, "auto", "o1", 0)
		require(t, s, ok && at > change && why == S.ReasonUp, "o1 at %v (%s)", at, why)
	})
}

// A change of network: every server is untested, the latency from before only orders them, the selection is checked
// at once.
func TestNetworkChangeForgetsTheHealth(t *testing.T) {
	const change = 2 * time.Minute
	s := newSim(t, auto(names("o", 3), []string{"w1"}), map[string]sim.Behavior{
		"o2": sim.Answers(300 * ms), "o3": sim.Answers(50 * ms),
	})
	s.At(change, S.NetworkChanged{})
	s.Do(change, func() {
		for _, server := range s.M.Snapshot().Servers {
			require(t, s, server.State == S.Untested && server.LastGood.IsZero(), "%s %s after the change", server.Tag, server.State)
		}
		require(t, s, serverNow(s, "o3").Latency == 50*ms, "o3 forgot its latency")
		require(t, s, s.M.Fallback("auto", "o1") == "o3", "the faster before is not first: %s", s.M.Fallback("auto", "o1"))
		require(t, s, s.M.Selected("auto") == "o1", "selected %s", s.M.Selected("auto"))
	})
	s.Run(change + time.Minute)
	checked := false
	for _, p := range probesOf(s, "o1") {
		checked = checked || p == change
	}
	require(t, s, checked, "o1 not checked at the change")
}

// Sleep and wake: traffic confirmed the selected server just before the sleep, and the clock did not count the sleep.
// After the wake it is checked at once, and its failure moves the selection.
func TestWakeTreatsOldResultsAsStale(t *testing.T) {
	const sleep = 2 * time.Minute
	s := newSim(t, auto(names("o", 3), []string{"w1"}), map[string]sim.Behavior{
		"o1": sim.Phases(sim.Answers(100*ms), sim.Phase{From: sleep + 500*ms, Then: sim.Hangs()}),
	})
	s.At(sleep, S.ConnAnswered{Server: "o1"})
	s.At(sleep+time.Second, S.Woke{})
	s.Run(sleep + time.Minute)

	checked := false
	for _, p := range probesOf(s, "o1") {
		checked = checked || p == sleep+time.Second
	}
	require(t, s, checked, "o1 not checked at the wake")
	at, _, ok := selectionAt(s, "auto", "o2", sleep)
	require(t, s, ok && at-sleep-time.Second <= params.ProbeTimeout+100*ms, "o2 at %v", at)
}

// «Работа»: the selected server is checked every watch interval, the best backup of each tier every spare interval; a
// server that traffic just confirmed is not.
func TestRunningWatchesTheSelectionAndOneBackupPerTier(t *testing.T) {
	s := newSim(t, auto(names("o", 3), []string{"w1", "w2"}), map[string]sim.Behavior{"w2": sim.Answers(300 * ms)})
	s.Run(time.Minute)
	for server, interval := range map[string]time.Duration{"o1": params.WatchInterval, "o2": params.SpareInterval, "w1": params.SpareInterval} {
		probes := probesOf(s, server)
		for i := 1; i < len(probes); i++ {
			require(t, s, probes[i]-probes[i-1] == interval, "%s checked at %v", server, probes)
		}
		require(t, s, len(probes) >= int(time.Minute/interval)-1, "%s checked %d times in a minute", server, len(probes))
	}
	for _, server := range []string{"o3", "w2"} {
		require(t, s, len(probesOf(s, server)) == 1, "%s checked at %v", server, probesOf(s, server))
	}

	s = newSim(t, auto(names("o", 3), []string{"w1"}), nil)
	for at := 20 * sec; at < time.Minute; at += time.Second {
		s.At(at, S.ConnAnswered{Server: "o1"})
	}
	s.Run(time.Minute)
	for _, p := range probesOf(s, "o1") {
		require(t, s, p < 20*sec, "o1 checked at %v while traffic confirms it", p)
	}
}

// The connections of a failed server close only once the selected server has answered after the failure: while
// everything fails, nothing is closed, even when the selected server still counts as working.
func TestFailedServerClosesOnlyOnProof(t *testing.T) {
	const onset = time.Minute
	servers := map[string]sim.Behavior{}
	for _, tag := range []string{"o1", "o2", "o3", "w1"} {
		servers[tag] = sim.Phases(sim.Answers(100*ms), sim.Phase{From: onset, Then: sim.Hangs()})
	}
	s := newSim(t, auto(names("o", 3), []string{"w1"}), servers)
	s.Do(30*sec, func() { s.OpenOn("auto", "o2") })
	// Traffic confirms o1 just before everything goes silent, so its watch skips a round.
	s.At(onset-100*ms, S.ConnAnswered{Server: "o1"})
	s.Run(onset + 5*time.Minute)
	require(t, s, serverNow(s, "o2").State == S.Down, "o2 %s", serverNow(s, "o2").State)
	require(t, s, len(s.Closed()) == 0, "closed %d without proof", len(s.Closed()))

	// The same, but the selected server keeps answering: o2's connections close once it has.
	servers = map[string]sim.Behavior{"o2": sim.Phases(sim.Answers(100*ms), sim.Phase{From: onset, Then: sim.Hangs()})}
	s = newSim(t, auto(names("o", 3), []string{"w1"}), servers)
	s.Do(30*sec, func() { s.OpenOn("auto", "o2") })
	s.Run(onset + time.Minute)
	closed := closedOn(s, "o2")
	require(t, s, len(closed) == 1 && len(s.Selections("auto")) == 0, "closed %d, selections %v", len(closed), s.Selections("auto"))
}

// A stalled connection is no failure, only a reason to check its server now.
func TestStalledConnectionChecksNow(t *testing.T) {
	const stall = 62*sec + 500*ms // between two watch rounds
	s := newSim(t, auto(names("o", 3), []string{"w1"}), nil)
	s.At(stall, S.ConnStalled{Server: "o1"})
	s.Run(2 * time.Minute)
	checked := false
	for _, p := range probesOf(s, "o1") {
		checked = checked || p == stall
	}
	require(t, s, checked, "o1 not checked at the stall: %v", probesOf(s, "o1"))
	require(t, s, serverNow(s, "o1").State == S.Working && serverNow(s, "o1").LastBad.IsZero(), "the stall counted as a failure")
}

// A backup that is doubtful when the selected server fails is checked in the search, not passed over as silent.
func TestDoubtfulBackupIsSearched(t *testing.T) {
	const onset = 20 * sec
	cfg := S.Config{Policies: []S.PolicyConfig{{Tag: "auto", Tiers: [][]string{{"o1", "o2"}}}}}
	s := newSim(t, cfg, map[string]sim.Behavior{
		"o1": sim.Phases(sim.Answers(100*ms), sim.Phase{From: onset, Then: sim.Hangs()}),
		"o2": sim.Phases(sim.Answers(100*ms), sim.Phase{From: onset, Then: sim.Sequence(sim.Answers(100*ms), sim.Reply{Hang: true})}),
	})
	s.Run(onset + time.Minute)
	_, why, ok := selectionAt(s, "auto", "o2", onset)
	require(t, s, ok && why == S.ReasonFailover, "never on o2")
	require(t, s, len(s.Notifies("auto")) == 0, "notifies %v", s.Notifies("auto"))
}

// The check again of a doubtful server does not wait for a check that started before the doubt.
func TestCheckAgainDoesNotWaitForAnOlderCheck(t *testing.T) {
	const onset = 20 * sec
	s := newSim(t, auto(names("o", 3), []string{"w1"}), map[string]sim.Behavior{
		"o1": sim.Phases(sim.Answers(100*ms), sim.Phase{From: onset, Then: sim.Hangs()}),
	})
	s.At(onset+100*ms, S.DialFailed{Server: "o1"}) // the watch check of 20 s is in flight
	s.Run(onset + time.Minute)
	selections := s.Selections("auto")
	require(t, s, len(selections) == 1 && selections[0].Reason == S.ReasonFailover, "selections %v", selections)
	var at time.Duration
	for _, e := range s.Journal {
		if _, ok := e.Action.(S.Select); ok {
			at = e.At
		}
	}
	require(t, s, at-onset <= params.ProbeTimeout+200*ms, "failover at +%v, want within one check of the doubt", at-onset)
}

// A change of the preferred tier during Start waits for the selected server's first result, then moves up.
func TestPreferredTierDuringStart(t *testing.T) {
	s := newSim(t, auto(names("o", 3), []string{"w1"}), map[string]sim.Behavior{"o1": sim.Answers(300 * ms)})
	s.At(50*ms, S.PreferTier{Policy: "auto", Tier: 1})
	s.Run(time.Second)
	at, why, ok := selectionAt(s, "auto", "w1", 0)
	require(t, s, ok && why == S.ReasonUp && at >= 300*ms, "w1 at %v: %v", at, s.Selections("auto"))
}

// A wave the slots held back is asked for again, not lost.
func TestWaveHeldBackBySlotsIsNotLost(t *testing.T) {
	cfg := auto(names("o", 3), []string{"w1"})
	cfg.Params = S.DefaultParams()
	cfg.Params.MaxInFlight = 1
	s := newSim(t, cfg, map[string]sim.Behavior{"o1": sim.Answers(1 * sec)})
	s.At(50*ms, S.PreferTier{Policy: "auto", Tier: 1})
	s.Run(10 * sec)
	_, why, ok := selectionAt(s, "auto", "w1", 0)
	require(t, s, ok && why == S.ReasonUp, "w1 not taken: %v", s.Selections("auto"))
}

// A failover out of Silent, between its rounds, starts no wave of its own: the search is over.
func TestFailoverOutOfSilenceStartsNoWave(t *testing.T) {
	const onset = 20 * sec
	servers := map[string]sim.Behavior{}
	for _, tag := range []string{"o1", "o2", "o3"} {
		servers[tag] = sim.Phases(sim.Answers(100*ms), sim.Phase{From: onset, Then: sim.Hangs()})
	}
	servers["w1"] = sim.Phases(sim.Answers(100*ms), sim.Phase{From: onset, Then: sim.Hangs()})
	s := newSim(t, auto(names("o", 3), []string{"w1"}), servers)
	// Traffic through w1 answers right after the search gave up, before the first round of Silent.
	answered := false
	for at := onset; at < onset+time.Minute; at += 100 * ms {
		s.Do(at, func() {
			if !answered && stateNow(s, "auto").State == S.Silent {
				answered = true
				s.SetBehavior("w1", sim.Answers(100*ms))
				s.At(s.Now(), S.ConnAnswered{Server: "w1"})
			}
		})
	}
	s.Run(onset + 5*time.Minute)
	at, why, ok := selectionAt(s, "auto", "w1", onset)
	require(t, s, ok && why == S.ReasonFailover && passed(s, "auto", S.Silent, S.Running), "w1 at %v (%s)", at, why)
	for _, e := range s.Journal {
		if a, isProbe := e.Action.(S.Probe); isProbe && a.Urgent && e.At >= at && e.At < at+2*time.Minute {
			require(t, s, false, "urgent check of %s at %v after the failover at %v", a.Server, e.At, at)
		}
	}
}
