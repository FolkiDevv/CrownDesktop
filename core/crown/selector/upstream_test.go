package selector_test

import (
	"testing"
	"time"

	S "ThroneCore/crown/selector"
	"ThroneCore/crown/selector/sim"
)

// The cases of the tests of the upstream auto-selector (throneproj/sing-box protocol/group/autoselector_*_test.go) and
// of the patches core-patches/sing-box/0001–0003, as a list of cases rather than code (ADR 0013):
//
//	failover: SkipsMembersThatFailTheCheck, WaitsForTheCheckBeforeMoving   TestPolicyTransitions, TestCheckingHoldsTheSelection
//	failover: KeepsSelectedMemberThatAnswersTheCheck                       TestPolicyTransitions ("checking, … answers")
//	failover: ChecksInBatchesDownTheRanking                                TestWavesGoDownTheRanking
//	failover: InterruptsTheRefutedMember                                   TestWhitelistsMidSessionMoveInOneRound
//	failover: ConfirmedMemberIsNotCrowdedOut (patch 0001)                  TestPolicyTransitions ("… a backup answered since")
//	failover: HoldsWhileNothingQualifies                                   TestNobodyAnswersHoldsAndSlowsDown
//	failover: FasterMemberMustHaveAnsweredItsLatestProbe                   TestSteadyNeedsTheHoldAfterTheLastBadResult
//	failover: ProbeOKKeepsTheLatestAnswer                                  TestLatencyIsSmoothedAndUntestedKeepsTheOneFromBefore
//	priority: PrefersHigherTierOverFaster                                  TestHigherTierBeatsAFasterLowerOne
//	priority: FailbackWaitsForChecksAndDelay, InterruptsOnlyOnTheWayDown   TestReturnUpWaitsForTheHoldAndClosesNothing
//	priority: FlappingPrimaryDoesNotChurn                                  TestFlappingServerWinsNothing
//	priority: IncumbentRidesOutASingleFailure                              TestOneBadResultMovesNothing
//	priority: ProbesHigherTiersWhileBelow                                  TestRunningWatchesTheSelectionAndOneBackupPerTier
//	priority: ConfirmsRecoveryOnlyWhileItAnswers                           TestRecoveringWorksAfterChecksInARowAndTheHold
//	priority: LatencyStrategyIgnoresPriority                               TestByLatencyIgnoresTiers
//	priority: DropsToNextTierOnFailedDial; dial: RoutedDialFailureMoves…   the opposite by ADR 0013: TestOneFailedDialGoesToABackup
//	health: CooldownBackoffAndRollback                                     TestDownPauseGrowsAndStartsOverWhenWorking
//	health: RollbackClearsOutageFailuresOnly, passive: OutageRollback…     TestNetworkBlipClosesNothing (Params.LossWindow)
//	health: RestoreWarmSeedsRankableHealth, SortTiersDeadBelowUntested     TestNetworkChangeForgetsTheHealth, TestStartTakesTheSavedSelection
//	patch 0003: CachedPickRestoredByDefault, …SkippedWhenRestoreSelected…  TestStartTakesTheSavedSelection
//
// Not cases of the model: the statistics of samples and baselines (one smoothed latency instead), the passive site
// memory, balancing, the chain upstream (correlated failures), the warm entries' age cut (the integration, #205), and
// patch 0002 with the direct network check (the network state comes from the Crown core: NetworkLost).

// The search checks a few of each tier at a time, down the ranking, each server once.
func TestWavesGoDownTheRanking(t *testing.T) {
	const onset = time.Minute
	servers := map[string]sim.Behavior{}
	ordinary := names("o", 12)
	for _, o := range ordinary {
		servers[o] = sim.Phases(sim.Answers(100*ms), sim.Phase{From: onset, Then: sim.Hangs()})
	}
	servers["o11"] = sim.Answers(400 * ms) // the slowest: ranked last
	cfg := S.Config{Policies: []S.PolicyConfig{{Tag: "auto", Tiers: [][]string{ordinary}}}}
	s := newSim(t, cfg, servers)
	s.Run(onset + time.Minute)

	at, why, ok := selectionAt(s, "auto", "o11", onset)
	require(t, s, ok && why == S.ReasonFailover, "never on o11")
	count := map[string]int{}
	for _, e := range s.Journal {
		if a, isProbe := e.Action.(S.Probe); isProbe && a.Urgent && e.At >= onset && e.At < at {
			count[a.Server]++
		}
	}
	for server, n := range count {
		require(t, s, n == 1 || server == "o1", "%s checked %d times in the search", server, n)
	}
	require(t, s, len(count) >= 9, "the search checked %v", count)
	require(t, s, at-onset <= params.WatchInterval+2*params.ProbeTimeout+4*params.WaveGap+time.Second, "o11 after %v", at-onset)
}

// A higher tier keeps the selection however faster a lower one is.
func TestHigherTierBeatsAFasterLowerOne(t *testing.T) {
	cfg := S.Config{Policies: []S.PolicyConfig{{Tag: "auto", Tiers: [][]string{{"p1"}, {"b1"}}}}}
	s := newSim(t, cfg, map[string]sim.Behavior{"p1": sim.Answers(900 * ms), "b1": sim.Answers(20 * ms)})
	s.Run(30 * time.Minute)
	require(t, s, len(s.Selections("auto")) == 0, "selections %v", s.Selections("auto"))
}

// By latency, the tiers do not count: a steadily faster server takes the selection.
func TestByLatencyIgnoresTiers(t *testing.T) {
	cfg := S.Config{Policies: []S.PolicyConfig{{Tag: "auto", Strategy: S.ByLatency, Tiers: [][]string{{"p1"}, {"b1"}}}}}
	s := newSim(t, cfg, map[string]sim.Behavior{"p1": sim.Answers(900 * ms), "b1": sim.Answers(20 * ms)})
	s.At(time.Minute, S.PreferTier{Policy: "auto", Tier: 1}) // no effect by latency
	s.Run(5 * time.Minute)
	selections := s.Selections("auto")
	require(t, s, len(selections) == 1 && selections[0].Server == "b1" && selections[0].Reason == S.ReasonFaster, "selections %v", selections)
}

// Start: the saved selection, or the best by the order and the latencies from before.
func TestStartTakesTheSavedSelection(t *testing.T) {
	cfg := auto(names("o", 3), []string{"w1"})
	cfg.Policies[0].Selected = "o2"
	s := newSim(t, cfg, nil)
	require(t, s, s.M.Selected("auto") == "o2", "selected %s", s.M.Selected("auto"))

	cfg.Policies[0].Selected = "gone"
	cfg.Latencies = map[string]time.Duration{"o3": 40 * ms, "o2": 90 * ms, "w1": 10 * ms}
	s = newSim(t, cfg, nil)
	require(t, s, s.M.Selected("auto") == "o3", "selected %s, want the fastest of the first tier", s.M.Selected("auto"))
}

// One health, two policies: «Авто» and «Авто · белые списки» over the same servers. A server is checked once for both,
// its failure is one record, and each policy moves by its own order.
func TestTwoPoliciesShareTheHealth(t *testing.T) {
	const onset = 2 * time.Minute
	cfg := S.Config{Policies: []S.PolicyConfig{
		{Tag: "auto", Tiers: [][]string{{"o1", "o2"}, {"w1"}}},
		{Tag: "auto-wl", Tiers: [][]string{{"o1", "o2"}, {"w1"}}, Preferred: 1},
	}}
	s := newSim(t, cfg, map[string]sim.Behavior{
		"o1": sim.Phases(sim.Answers(100*ms), sim.Phase{From: onset, Then: sim.Hangs()}),
	})
	s.Run(onset + time.Minute)

	require(t, s, s.M.Selected("auto") == "o2" && s.M.Selected("auto-wl") == "w1", "selected %s, %s",
		s.M.Selected("auto"), s.M.Selected("auto-wl"))
	require(t, s, len(s.Selections("auto-wl")) == 0, "auto-wl moved: %v", s.Selections("auto-wl"))
	inFlight := map[string]bool{}
	byID := map[S.ProbeID]string{}
	for _, e := range s.Journal {
		switch x := e.Action.(type) {
		case S.Probe:
			require(t, s, !inFlight[x.Server], "%s checked twice at once at %v", x.Server, e.At)
			inFlight[x.Server], byID[x.ID] = true, x.Server
		case S.Cancel:
			inFlight[byID[x.ID]] = false
		}
		if done, isDone := e.Event.(S.ProbeDone); isDone {
			inFlight[byID[done.ID]] = false
		}
	}
	// Both watch o1, o2 and w1 every 5 s; shared, that is one check of each per round.
	rounds := int(time.Minute / params.WatchInterval)
	require(t, s, s.Probes(10*sec, 70*sec) <= 3*rounds+2, "%d checks in a minute", s.Probes(10*sec, 70*sec))
}
