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
	s.At(6500*ms, S.ConnStalled{Server: "b1", Since: s.Time(1500 * ms), Policy: "p1"})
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
