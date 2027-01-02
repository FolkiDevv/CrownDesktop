package selector_test

import (
	"testing"
	"time"

	S "ThroneCore/crown/selector"
	"ThroneCore/crown/selector/sim"
)

// used: traffic goes through server until then, so it is worth a check of the others.
func used(s *sim.Sim, server string, until time.Duration) {
	for at := s.Now() + sec; at < until; at += time.Minute {
		s.At(at, S.ConnAnswered{Server: server, Sent: s.Time(at), At: s.Time(at)})
	}
}

// After a freeze the selection goes back up a tier only to a server that let a download through since, not to one whose
// source gave no verdict: its small checks pass, as those of the frozen one did.
func TestUnprovenServerIsNotReturnedTo(t *testing.T) {
	for name, download := range map[string]sim.Behavior{"no verdict": sim.Refuses(), "frozen": sim.Hangs()} {
		s := newSim(t, auto([]string{"o1", "o2"}, []string{"w1", "w2"}), map[string]sim.Behavior{
			"w2": sim.Phases(sim.Answers(20*ms), sim.Phase{From: 5 * sec, Then: sim.Hangs()}),
		})
		s.SetDownload("o1", sim.Hangs())
		s.SetDownload("o2", download)
		s.At(70*sec, S.ConnStalled{Server: "o1", Since: s.Time(65 * sec)})
		used(s, "w1", 40*time.Minute)
		s.Run(10 * time.Minute)
		sels := s.Selections("auto")
		require(t, s, len(sels) == 1 && sels[0].Server == "w1", "%s: selections %v", name, sels)
		s.SetDownload("o2", sim.Answers(50*ms))
		s.Run(30 * time.Minute)
		sels = s.Selections("auto")
		require(t, s, len(sels) == 2 && sels[1].Server == "o2", "%s: never returned: %v", name, sels)
	}
}

// Nothing uses the connection after a freeze: no other server is asked for a download for it, until something does.
func TestNoChecksWithoutTraffic(t *testing.T) {
	s := newSim(t, auto([]string{"o1", "o2"}, []string{"w1"}), map[string]sim.Behavior{"o2": sim.Phases(sim.Refuses(), sim.Phase{From: 5 * time.Minute, Then: sim.Answers(50 * ms)})})
	s.SetDownload("o1", sim.Hangs())
	s.At(70*sec, S.ConnStalled{Server: "o1", Since: s.Time(65 * sec)})
	s.Run(8 * time.Hour)
	require(t, s, s.M.Selected("auto") == "w1" && s.Downloads("", 10*time.Minute, 8*time.Hour) == 0,
		"%s, %d downloads", s.M.Selected("auto"), s.Downloads("", 10*time.Minute, 8*time.Hour))
	used(s, "w1", 8*time.Hour+time.Minute)
	s.Run(8*time.Hour + time.Minute)
	require(t, s, s.M.Selected("auto") == "o2", "%s", s.M.Selected("auto"))
}

// A check of a backup that runs when the search begins is no reason to pass that backup by for a lower tier.
func TestSearchDoesNotSkipServerBeingChecked(t *testing.T) {
	s := newSim(t, auto([]string{"o1", "o2"}, []string{"w1"}), map[string]sim.Behavior{
		"o1": sim.Answers(40 * ms), "o2": sim.Answers(500 * ms), "w1": sim.Answers(20 * ms),
	})
	s.SetDownload("o1", sim.Hangs())
	s.At(26100*ms, S.ConnStalled{Server: "o1", Since: s.Time(21100 * ms)}) // froze at 30.1 s, o2 is checked at 30.0 s
	s.Run(50 * sec)
	sels := s.Selections("auto")
	require(t, s, len(sels) == 1 && sels[0].Server == "o2", "selections %v", sels)
}

// One frozen download of a server another policy has selected closes nothing: that policy's search decides.
func TestOneFrozenDownloadClosesNothingOfAnotherPolicy(t *testing.T) {
	s := newSim(t, S.Config{Policies: []S.PolicyConfig{
		{Tag: "p1", Tiers: [][]string{{"s1", "s2"}}, Selected: "s1"},
		{Tag: "p2", Tiers: [][]string{{"s2", "s1"}}, Selected: "s2"},
	}}, nil)
	s.SetDownload("s1", sim.Phases(sim.Hangs(), sim.Phase{From: 14*sec - 10*ms, Then: sim.Answers(50 * ms)}))
	s.At(10*sec, S.ConnStalled{Server: "s1", Since: s.Time(5 * sec)})
	s.Run(5 * time.Minute)
	for _, e := range s.Journal {
		if a, ok := e.Action.(S.CloseConns); ok {
			require(t, s, false, "%v closed at %v", a, e.At)
		}
	}
	require(t, s, len(s.Selections("p1"))+len(s.Selections("p2")) == 0, "moved")
}

// Every server freezes, and the traffic waits no more: the checks end.
func TestChecksEndWithTheTraffic(t *testing.T) {
	s := newSim(t, auto(names("o", 4), names("w", 2)), nil)
	for _, tag := range append(names("o", 4), names("w", 2)...) {
		s.SetDownload(tag, sim.Hangs())
	}
	s.At(10*sec, S.ConnStalled{Server: "o1", Since: s.Time(5 * sec)})
	s.Run(24 * time.Hour)
	require(t, s, len(s.Selections("auto")) == 0, "moved")
	require(t, s, s.Downloads("", 15*time.Minute, 24*time.Hour) == 0 && s.Downloads("", 0, 15*time.Minute) < 60,
		"%d checks, %d of them late", s.Downloads("", 0, 24*time.Hour), s.Downloads("", 15*time.Minute, 24*time.Hour))
}

// Two policies share a backup. The search of one starts the check of it again; the other, which has no server, waits for
// the new check and does not report that nobody answers.
func TestSharedBackupIsCheckedAgain(t *testing.T) {
	s := newSim(t, S.Config{Policies: []S.PolicyConfig{
		{Tag: "p2", Tiers: [][]string{{"a1", "s2"}}, Selected: "a1"},
		{Tag: "p1", Tiers: [][]string{{"b1", "s2"}}, Selected: "b1"},
	}}, map[string]sim.Behavior{
		"a1": sim.Phases(sim.Answers(40*ms), sim.Phase{From: 9 * sec, Then: sim.Refuses()}),
		"b1": sim.Answers(40 * ms), "s2": sim.Answers(2 * sec),
	})
	s.SetDownload("b1", sim.Hangs())
	s.At(6500*ms, S.ConnStalled{Server: "b1", Since: s.Time(1500 * ms)})
	s.Run(20 * sec)
	require(t, s, len(s.Notifies("p2")) == 0 && s.M.Selected("p2") == "s2", "%s, %v", s.M.Selected("p2"), s.Notifies("p2"))
}

// What the traffic asked while the search ran is answered by the move: the server left is not checked and closed again.
func TestMoveAnswersTheQuestion(t *testing.T) {
	s := newSim(t, auto([]string{"o1"}, []string{"w1"}), nil)
	s.SetDownload("o1", sim.Hangs())
	s.At(10*sec, S.ConnStalled{Server: "o1", Since: s.Time(5 * sec)})
	s.At(16*sec, S.ConnStalled{Server: "o1", Since: s.Time(11 * sec)})
	s.Run(70 * sec)
	closed := 0
	for _, e := range s.Journal {
		if a, ok := e.Action.(S.CloseConns); ok && a.Server == "o1" {
			closed++
		}
	}
	require(t, s, s.M.Selected("auto") == "w1" && closed == 1 && s.Downloads("o1", 0, 70*sec) == 2,
		"%s, closed %d times, %d downloads", s.M.Selected("auto"), closed, s.Downloads("o1", 0, 70*sec))
}

// The whole network is away for a while: both downloads through the selected server freeze, it loses a check, and the others
// answer afterwards. That is no reason to leave it for its traffic.
func TestAwayNetworkIsNotTheServer(t *testing.T) {
	for from := 10 * sec; from < 11*sec; from += 100 * ms {
		for back := from + 6900*ms; back < from+7500*ms; back += 50 * ms {
			away := func(ok sim.Behavior) sim.Behavior {
				return sim.Phases(ok, sim.Phase{From: from, Then: sim.Hangs()}, sim.Phase{From: back, Then: ok})
			}
			servers := map[string]sim.Behavior{}
			for i, tag := range names("o", 3) {
				servers[tag] = away(sim.Answers(time.Duration(50+10*i) * ms))
			}
			s := newSim(t, auto(names("o", 3), nil), servers)
			for tag := range servers {
				s.SetDownload(tag, away(sim.Answers(300*ms)))
			}
			s.At(from+ms, S.ConnStalled{Server: "o1", Since: s.Time(from - 5*sec)})
			s.Run(time.Minute)
			for _, move := range s.Selections("auto") {
				require(t, s, move.Reason != S.ReasonStalls, "away from %v to %v: %v", from, back, move)
			}
		}
	}
}

// A search cut short found nothing out: what asked for it asks again after the same pause, and not after a longer one.
func TestInterruptedSearchDoesNotLengthenThePause(t *testing.T) {
	refused := S.DialFailed{Server: "o1"}
	for name, c := range map[string]struct {
		site       bool
		cut        []S.Event     // what cuts the search short
		after      time.Duration // the question that began it, when
		from, back time.Duration // the others do not answer the checks sent between them
	}{
		"a site, a doubt":   {true, []S.Event{refused}, 4*sec + 20*ms, 3900 * ms, 4100 * ms},
		"a site, a failure": {true, []S.Event{refused, refused}, 4*sec + 20*ms, 3900 * ms, 4100 * ms},
		"a site, a tier":    {true, []S.Event{S.PreferTier{Policy: "auto", Tier: 1}}, 4*sec + 20*ms, 3900 * ms, 4100 * ms},
		"a freeze, a doubt": {false, []S.Event{refused}, 8*sec - 20*ms, 3 * sec, 9 * sec}, // while the second download ends
	} {
		var asked []time.Duration
		others := func(at time.Duration) sim.Reply {
			if n := len(asked); n > 0 && at > asked[n-1]+c.from && at < asked[n-1]+c.back {
				return sim.Reply{Hang: true}
			}
			return sim.Reply{OK: true, Latency: 50 * ms}
		}
		s := newSim(t, auto(names("o", 2), []string{"w1"}), map[string]sim.Behavior{"o2": others, "w1": sim.Hangs()})
		if !c.site {
			s.SetDownload("o1", sim.Hangs())
		}
		for at := 10 * sec; at < 2*time.Minute && len(asked) < 3; at += sec {
			sel, since := s.M.Selected("auto"), s.Time(at-5*sec)
			switch {
			case c.site && (at == 10*sec || len(s.Selections("auto")) > 0): // one connection waits, and those that open after a move
				s.At(at, S.SiteSilent{Server: sel, Policy: "auto", Host: "site", Since: since})
			case !c.site && at%(16*sec) == 10*sec:
				s.At(at, S.ConnStalled{Server: "o1", Since: since})
			}
			s.Run(at)
			sites := 0
			for _, e := range s.Journal {
				if _, ok := e.Action.(S.CheckSite); ok {
					sites++
				}
			}
			if sites > len(asked) || (!c.site && s.Downloads("o1", 0, at+ms) > 2*len(asked)) { // the search asks once more
				asked = append(asked, at)
				if c.site {
					s.At(at+4*sec, S.SiteChecked{Server: sel, Policy: "auto", Host: "site", Silent: true, Started: s.Time(at)})
				}
				s.At(at+sec, S.PreferTier{Policy: "auto"})
				for i, ev := range c.cut {
					if _, dial := ev.(S.DialFailed); dial {
						ev = S.DialFailed{Server: sel}
					}
					s.At(at+c.after+time.Duration(i)*ms, ev)
				}
			}
		}
		require(t, s, len(asked) == 3 && asked[2]-asked[1] <= asked[1]-asked[0]+sec, "%s: asked at %v", name, asked)
	}
}

// The network changes, or goes away and comes back, during a doubt: the search that waited for its end is of the old one.
func TestHeldSearchEndsWithItsNetwork(t *testing.T) {
	for _, evs := range [][]S.Event{{S.NetworkChanged{}}, {S.NetworkLost{}, S.NetworkBack{}}} {
		s := newSim(t, auto(names("o", 3), nil), nil)
		s.SetDownload("o1", sim.Hangs())
		s.At(10*sec, S.ConnStalled{Server: "o1", Since: s.Time(5 * sec)}) // froze at 14 s
		s.At(16*sec, S.DialFailed{Server: "o1"})
		for i, ev := range evs {
			s.At(16*sec+time.Duration(10+i)*ms, ev)
		}
		s.Run(time.Minute)
		require(t, s, len(s.Selections("auto")) == 0 && s.Downloads("", 16*sec, time.Minute) == 0,
			"%T: %d downloads, moved %v", evs[0], s.Downloads("", 16*sec, time.Minute), s.Selections("auto"))
	}
}

// The selected server fails during the search: the ordinary failover goes as it does without one, up to the better server that
// answers a moment later.
func TestFailureDuringTheSearch(t *testing.T) {
	for name, fails := range map[string]sim.Behavior{"before another answers": sim.Refuses(), "after another answered": sim.Hangs()} {
		for _, search := range []bool{false, true} {
			s := newSim(t, auto(names("o", 2), []string{"w1"}), map[string]sim.Behavior{
				"o1": sim.Phases(sim.Answers(50*ms), sim.Phase{From: 16 * sec, Then: fails}), "o2": sim.Answers(800 * ms),
				"w1": sim.Answers(50 * ms),
			})
			s.At(12*sec, S.DialFailed{Server: "o2"}) // it is not steady: only the episode of the failure takes it
			if search {
				s.SetDownload("o1", sim.Hangs())
				s.At(10*sec, S.ConnStalled{Server: "o1", Since: s.Time(5 * sec)}) // froze at 14 s
			}
			s.At(16*sec, S.DialFailed{Server: "o1"})
			s.At(16200*ms, S.DialFailed{Server: "o1"})
			s.Run(17500 * ms)
			sels := s.Selections("auto")
			require(t, s, len(sels) == 2 && sels[0].Reason == S.ReasonFailover && sels[1].Reason == S.ReasonUp,
				"fails %s, search %v: %v", name, search, sels)
		}
	}
}

// The best servers all freeze: each search goes on below the ones that froze in the last, until it finds the one that works.
func TestSearchesGoDownTheList(t *testing.T) {
	s := newSim(t, auto(names("o", 25), nil), nil)
	for _, tag := range names("o", 24) {
		s.SetDownload(tag, sim.Hangs())
	}
	for at := 10 * sec; at < 20*time.Minute && len(s.Selections("auto")) == 0; at += 10 * sec {
		s.At(at, S.ConnStalled{Server: "o1", Since: s.Time(at - 5*sec)})
		s.Run(at)
	}
	require(t, s, s.M.Selected("auto") == "o25", "%s, %d downloads", s.M.Selected("auto"), s.Downloads("", 0, s.Now()))
}

// A lost check ends the search before another server has answered. The connection that waits is reported once, and the
// frozen server is left all the same.
func TestInterruptedSearchStartsAgain(t *testing.T) {
	s := newSim(t, auto(names("o", 2), nil), map[string]sim.Behavior{
		"o1": sim.Phases(sim.Answers(100*ms), sim.Phase{From: 20 * sec, Then: sim.Hangs()}, sim.Phase{From: 20500 * ms, Then: sim.Answers(100 * ms)}),
		"o2": sim.Phases(sim.Answers(100*ms), sim.Phase{From: 12 * sec, Then: sim.Answers(1400 * ms)}),
	})
	s.SetDownload("o1", sim.Hangs())
	s.SetDownload("o2", sim.Answers(6*sec))
	s.At(12500*ms, S.ConnStalled{Server: "o1", Since: s.Time(7500 * ms)})
	s.Run(2 * time.Minute)
	require(t, s, s.M.Selected("auto") == "o2", "stays on the frozen server")
}

// No other server could say anything of a site: that does not make it one that answers nowhere.
func TestSiteNobodyWasAskedFor(t *testing.T) {
	s := newSim(t, auto(names("o", 2), nil), map[string]sim.Behavior{
		"o2": sim.Phases(sim.Refuses(), sim.Phase{From: 2 * sec, Then: sim.Answers(50 * ms)}), // recovering when it is needed
	})
	s.SetDownload("o1", sim.Answers(6*sec))
	s.At(10*sec, S.SiteSilent{Server: "o1", Policy: "auto", Host: "site", Since: s.Time(5 * sec)})
	s.At(14*sec, S.SiteChecked{Server: "o1", Policy: "auto", Host: "site", Started: s.Time(10 * sec), Silent: true})
	s.At(18*sec, S.DownloadChecked{Server: "o1", Started: s.Time(14 * sec), Found: S.DownloadMute})
	for at := 30 * sec; at < 5*time.Minute; at += 10 * sec {
		s.At(at, S.SiteSilent{Server: "o1", Policy: "auto", Host: "site", Since: s.Time(at - 5*sec)})
	}
	s.Run(5 * time.Minute)
	asked := 0
	for _, e := range s.Journal {
		if _, ok := e.Action.(S.CheckSite); ok {
			asked++
		}
	}
	require(t, s, asked > 1, "asked %d times", asked)
}

// The search of one policy waits for the end of a doubt while another policy starts the check of their common backup again:
// the first one then waits for the new check.
func TestHeldSearchWaitsForSharedBackup(t *testing.T) {
	s := newSim(t, S.Config{Policies: []S.PolicyConfig{
		{Tag: "p1", Tiers: [][]string{{"a1", "a2", "s"}}, Selected: "a1"},
		{Tag: "p2", Tiers: [][]string{{"b1", "s"}}, Selected: "b1"},
	}}, map[string]sim.Behavior{
		"a1": sim.Answers(400 * ms), "a2": sim.Answers(50 * ms), "b1": sim.Answers(50 * ms), "s": sim.Answers(3 * sec),
	})
	for _, tag := range []string{"a1", "a2", "b1"} {
		s.SetDownload(tag, sim.Hangs())
	}
	s.At(20*sec, S.ConnStalled{Server: "a1", Since: s.Time(15 * sec)})      // froze at 24 s: the search checks s
	s.At(22800*ms, S.ConnStalled{Server: "b1", Since: s.Time(17800 * ms)})  // froze at 26.8 s: s is checked again
	s.At(26600*ms, S.DialFailed{Server: "a1", Started: s.Time(26600 * ms)}) // a doubt until 27 s
	s.Run(28*sec + 500*ms)
	require(t, s, len(s.Selections("p1")) == 0, "moved without the check: %v", s.Selections("p1"))
	s.Run(32 * sec)
	require(t, s, s.M.Selected("p1") == "s", "%s", s.M.Selected("p1"))
}
