package selector_test

import (
	"slices"
	"testing"
	"time"

	"ThroneCore/crown/selector"
	"ThroneCore/crown/selector/sim"
)

// tierAnswers are the times of the TierAnswers of policy for tier.
func tierAnswers(s *sim.Sim, policy string, tier int) []time.Duration {
	var list []time.Duration
	for _, e := range s.Journal {
		if a, ok := e.Action.(selector.Notify); ok && a.Policy == policy && a.Kind == selector.TierAnswers && a.Tier == tier {
			list = append(list, e.At)
		}
	}
	return list
}

// «Авто» with the servers for whitelists first (#208): the ordinary servers do not answer in the whitelists, the
// policy still checks them now and then, and says once that they answer again when the whitelists end. The
// selection stays on the server for whitelists.
func TestOrdinaryServersAnswerAgainWhileWhitelistsFirst(t *testing.T) {
	const end = 20 * time.Minute
	servers := map[string]sim.Behavior{}
	for _, tag := range names("o", 3) {
		servers[tag] = sim.Phases(sim.Hangs(), sim.Phase{From: end, Then: sim.Answers(80 * ms)})
	}
	cfg := auto(names("o", 3), []string{"w1"})
	cfg.Policies[0].Preferred = 1
	s := newSim(t, cfg, servers)
	s.Run(end + 10*time.Minute)

	answers := tierAnswers(s, "auto", 0)
	require(t, s, len(answers) == 1, "TierAnswers of the ordinary tier at %v, want one", answers)
	require(t, s, answers[0] > end && answers[0]-end <= params.RetryPauseMax+params.WatchInterval+params.ProbeTimeout,
		"the ordinary servers answered again at +%v after the whitelists ended", answers[0]-end)
	require(t, s, s.M.Selected("auto") == "w1", "selected %s", s.M.Selected("auto"))
	require(t, s, len(tierAnswers(s, "auto", 1)) == 0, "TierAnswers of the preferred tier")
	// Now and then: the ordinary servers are not checked every few seconds while they fail.
	during := 0
	for _, tag := range names("o", 3) {
		for _, at := range probesOf(s, tag) {
			if at >= 5*time.Minute && at < end {
				during++
			}
		}
	}
	require(t, s, during <= 15, "%d checks of the ordinary servers in 15 minutes of whitelists", during)
}

// In the order of the config (no PreferTier) a tier coming back says nothing: the servers for whitelists that fail
// and answer again send no TierAnswers.
func TestNoTierAnswersInTheConfigOrder(t *testing.T) {
	const fault, back = time.Minute, 5 * time.Minute
	s := newSim(t, auto(names("o", 3), []string{"w1"}), map[string]sim.Behavior{
		"w1": sim.Phases(sim.Answers(100*ms), sim.Phase{From: fault, Then: sim.Hangs()}, sim.Phase{From: back, Then: sim.Answers(100 * ms)}),
	})
	s.Run(back + 10*time.Minute)
	for _, n := range s.Notifies("auto") {
		require(t, s, n.Kind != selector.TierAnswers, "notify %v", n)
	}
}

// A preference set while the ordinary servers still answer: no TierAnswers until they fail and answer again.
func TestTierAnswersAfterAFailureOnly(t *testing.T) {
	const verdict, fault, back = time.Minute, 2 * time.Minute, 10 * time.Minute
	servers := map[string]sim.Behavior{}
	for _, tag := range names("o", 3) {
		servers[tag] = sim.Phases(sim.Answers(80*ms), sim.Phase{From: fault, Then: sim.Hangs()}, sim.Phase{From: back, Then: sim.Answers(80 * ms)})
	}
	s := newSim(t, auto(names("o", 3), []string{"w1"}), servers)
	s.At(verdict, selector.PreferTier{Policy: "auto", Tier: 1})
	s.Run(back + 10*time.Minute)
	answers := tierAnswers(s, "auto", 0)
	require(t, s, len(answers) == 1 && answers[0] > back, "TierAnswers of the ordinary tier at %v, want one after %v", answers, back)
}

// The ordinary servers come back, fail again and come back again while the servers for whitelists go first: each
// return is a TierAnswers, with a TierSilent between them.
func TestTierSilentBetweenTwoReturns(t *testing.T) {
	const back, again, backAgain = 10 * time.Minute, 20 * time.Minute, 30 * time.Minute
	servers := map[string]sim.Behavior{}
	for _, tag := range names("o", 3) {
		servers[tag] = sim.Phases(sim.Hangs(), sim.Phase{From: back, Then: sim.Answers(80 * ms)},
			sim.Phase{From: again, Then: sim.Hangs()}, sim.Phase{From: backAgain, Then: sim.Answers(80 * ms)})
	}
	cfg := auto(names("o", 3), []string{"w1"})
	cfg.Policies[0].Preferred = 1
	s := newSim(t, cfg, servers)
	s.Run(backAgain + 10*time.Minute)

	var kinds []selector.NotifyKind
	var silentAt time.Duration
	for _, e := range s.Journal {
		if a, ok := e.Action.(selector.Notify); ok && a.Policy == "auto" && a.Tier == 0 &&
			(a.Kind == selector.TierAnswers || a.Kind == selector.TierSilent) {
			kinds = append(kinds, a.Kind)
			if a.Kind == selector.TierSilent {
				silentAt = e.At
			}
		}
	}
	want := []selector.NotifyKind{selector.TierAnswers, selector.TierSilent, selector.TierAnswers}
	require(t, s, slices.Equal(kinds, want), "tier 0 notifies %v, want %v", kinds, want)
	require(t, s, silentAt > again && silentAt < backAgain, "TierSilent at %v", silentAt)
	require(t, s, s.M.Selected("auto") == "w1", "selected %s", s.M.Selected("auto"))
}
