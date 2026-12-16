package selector_test

import (
	"testing"
	"time"

	S "ThroneCore/crown/selector"
	"ThroneCore/crown/selector/sim"
)

// The table «Автовыбор» of ADR 0013, a test per transition: «Авто» over o1–o3 and the server for whitelists w1, all
// answering in 100 ms unless the case says otherwise.

func TestPolicyTransitions(t *testing.T) {
	hangsFrom := func(at time.Duration) sim.Behavior {
		return sim.Phases(sim.Answers(100*ms), sim.Phase{From: at, Then: sim.Hangs()})
	}
	refusesFrom := func(at time.Duration) sim.Behavior {
		return sim.Phases(sim.Answers(100*ms), sim.Phase{From: at, Then: sim.Refuses()})
	}
	cases := []struct {
		name     string
		servers  map[string]sim.Behavior
		events   map[time.Duration]S.Event
		until    time.Duration
		from, to S.State
		// after: the transition comes at or after it.
		after time.Duration
		// selected is the selection at the end.
		selected string
	}{
		{name: "start, the selected server answers: running", until: time.Second,
			from: S.Start, to: S.Running, selected: "o1"},
		{name: "start, the selected server fails: searching", servers: map[string]sim.Behavior{"o1": sim.Refuses()},
			until: time.Second, from: S.Start, to: S.Searching, selected: "o2"},
		{name: "running, one bad result: checking",
			servers: map[string]sim.Behavior{"o1": sim.Phases(sim.Answers(100*ms),
				sim.Phase{From: 20 * sec, Then: sim.Sequence(sim.Answers(100*ms), sim.Reply{})})},
			until: 30 * sec, from: S.Running, to: S.Checking, selected: "o1"},
		{name: "checking, the selected server answers: running",
			servers: map[string]sim.Behavior{"o1": sim.Phases(sim.Answers(100*ms),
				sim.Phase{From: 20 * sec, Then: sim.Sequence(sim.Answers(100*ms), sim.Reply{})})},
			until: 30 * sec, from: S.Checking, to: S.Running, selected: "o1"},
		{name: "checking, the selected server fails, a backup answered since: running on it",
			servers: map[string]sim.Behavior{"o1": hangsFrom(20 * sec)},
			until:   40 * sec, from: S.Checking, to: S.Running, selected: "o2"},
		{name: "checking, the selected server fails, no backup answered since: searching",
			servers: map[string]sim.Behavior{"o1": refusesFrom(20 * sec)},
			until:   40 * sec, from: S.Checking, to: S.Searching, selected: "o2"},
		{name: "searching, a server answers: running",
			servers: map[string]sim.Behavior{"o1": refusesFrom(20 * sec)},
			until:   40 * sec, from: S.Searching, to: S.Running, selected: "o2"},
		{name: "searching, nobody answers: silent",
			servers: map[string]sim.Behavior{
				"o1": refusesFrom(20 * sec), "o2": hangsFrom(20 * sec), "o3": hangsFrom(20 * sec), "w1": hangsFrom(20 * sec)},
			until: 60 * sec, from: S.Searching, to: S.Silent, selected: "o1"},
		{name: "silent, a server answers again: running",
			servers: map[string]sim.Behavior{
				"o1": hangsFrom(20 * sec), "o2": hangsFrom(20 * sec), "o3": hangsFrom(20 * sec),
				"w1": sim.Phases(sim.Answers(100*ms), sim.Phase{From: 20 * sec, Then: sim.Hangs()},
					sim.Phase{From: 60 * sec, Then: sim.Answers(100 * ms)})},
			until: 120 * sec, from: S.Silent, to: S.Running, selected: "w1"},
		{name: "running, the network is lost: offline", events: map[time.Duration]S.Event{20 * sec: S.NetworkLost{}},
			until: 30 * sec, from: S.Running, to: S.Offline, selected: "o1"},
		{name: "offline, the network is back: running",
			events: map[time.Duration]S.Event{20 * sec: S.NetworkLost{}, 25 * sec: S.NetworkBack{}},
			until:  30 * sec, from: S.Offline, to: S.Running, after: 25 * sec, selected: "o1"},
		{name: "silent, the network is lost: offline",
			servers: map[string]sim.Behavior{
				"o1": hangsFrom(20 * sec), "o2": hangsFrom(20 * sec), "o3": hangsFrom(20 * sec), "w1": hangsFrom(20 * sec)},
			events: map[time.Duration]S.Event{60 * sec: S.NetworkLost{}},
			until:  70 * sec, from: S.Silent, to: S.Offline, after: 60 * sec, selected: "o1"},
		{name: "running, the network changes: start", events: map[time.Duration]S.Event{20 * sec: S.NetworkChanged{}},
			until: 20 * sec, from: S.Running, to: S.Start, after: 20 * sec, selected: "o1"},
		{name: "start after a change of network, the selected server answers: running",
			events: map[time.Duration]S.Event{20 * sec: S.NetworkChanged{}},
			until:  30 * sec, from: S.Start, to: S.Running, after: 20 * sec, selected: "o1"},
		{name: "running, a wake from sleep: start", events: map[time.Duration]S.Event{20 * sec: S.Woke{}},
			until: 20 * sec, from: S.Running, to: S.Start, after: 20 * sec, selected: "o1"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := newSim(t, auto(names("o", 3), []string{"w1"}), c.servers)
			for at, ev := range c.events {
				s.At(at, ev)
			}
			s.Run(c.until)
			require(t, s, passedAfter(s, "auto", c.from, c.to, c.after), "no %s -> %s after %v: %v", c.from, c.to, c.after, s.States("auto"))
			require(t, s, s.M.Selected("auto") == c.selected, "selected %s, want %s", s.M.Selected("auto"), c.selected)
		})
	}
}

// «Проверка» holds the selection for one check at most.
func TestCheckingLastsOneCheckAtMost(t *testing.T) {
	s := newSim(t, auto(names("o", 3), []string{"w1"}), map[string]sim.Behavior{
		"o1": sim.Phases(sim.Answers(100*ms), sim.Phase{From: 20 * sec, Then: sim.Hangs()}),
	})
	s.Run(60 * sec)
	states := s.States("auto")
	for i, st := range states {
		if st.State != S.Checking || i+1 == len(states) {
			continue
		}
		took := states[i+1].At - st.At
		require(t, s, took <= params.ProbeTimeout, "checking took %v", took)
		return
	}
	require(t, s, false, "never checking: %v", states)
}

// The selection holds while the selected server is doubtful: the backups that answer before its check again do not
// take it.
func TestCheckingHoldsTheSelection(t *testing.T) {
	s := newSim(t, auto(names("o", 3), []string{"w1"}), map[string]sim.Behavior{
		"o1": sim.Phases(sim.Answers(100*ms), sim.Phase{From: 20 * sec, Then: sim.Sequence(sim.Answers(100*ms), sim.Reply{Hang: true}, sim.Reply{OK: true, Latency: 300 * ms})}),
	})
	s.Run(60 * sec)
	require(t, s, passed(s, "auto", S.Running, S.Checking), "never checking")
	require(t, s, backupAnsweredWhileChecking(s), "no backup answered while o1 was doubtful")
	require(t, s, len(s.Selections("auto")) == 0, "the selection moved: %v", s.Selections("auto"))
}
