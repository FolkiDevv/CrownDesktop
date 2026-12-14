package selector

import (
	"fmt"
	"testing"
	"time"
)

// What the servers of a subscription and the servers themselves must not be able to do.

func TestNewRejectsEmptyTags(t *testing.T) {
	for name, cfg := range map[string]Config{
		"server": {Policies: []PolicyConfig{{Tag: "auto", Tiers: [][]string{{"o1", ""}}}}},
		"policy": {Policies: []PolicyConfig{{Tag: "", Tiers: [][]string{{"o1"}}}}},
	} {
		if _, err := New(cfg); err == nil {
			t.Errorf("%s without a tag accepted", name)
		}
	}
}

// probes are the checks started by actions, by server.
func probes(actions []Action) map[string]Probe {
	list := map[string]Probe{}
	for _, a := range actions {
		if pr, ok := a.(Probe); ok {
			list[pr.Server] = pr
		}
	}
	return list
}

// Urgent checks, which a server can cause at will (a stalled connection, a failed dial), neither cancel the
// background checks of the other servers nor keep them from starting while slots are free.
func TestUrgentChecksLeaveTheBackgroundAlone(t *testing.T) {
	m, err := New(Config{Policies: []PolicyConfig{{Tag: "auto", Tiers: [][]string{{"o1", "o2", "o3"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	answer := func(now time.Time, actions []Action, ok map[string]bool) []Action {
		var out []Action
		for _, pr := range probes(actions) {
			if good, has := ok[pr.Server]; has {
				out = append(out, m.Handle(now, ProbeDone{ID: pr.ID, OK: good, Latency: 100 * time.Millisecond})...)
			}
		}
		return out
	}
	// o3 fails twice at once: down, its retry due after RetryPause.
	actions := answer(t0, m.Handle(t0, Tick{}), map[string]bool{"o1": true, "o2": true, "o3": false})
	answer(t0, actions, map[string]bool{"o3": false})
	if s := m.byTag["o3"]; s.state != Down {
		t.Fatalf("setup: o3 %s", s.state)
	}
	stall := m.Handle(at(2*time.Second), ConnStalled{Server: "o1"})
	if pr, ok := probes(stall)["o1"]; !ok || !pr.Urgent {
		t.Fatalf("setup: o1 not checked at once: %v", stall)
	}
	retry := m.Handle(at(5500*time.Millisecond), Tick{})
	if _, ok := probes(retry)["o3"]; !ok {
		t.Fatalf("the retry of o3 waits for the urgent check of o1: %v", retry)
	}
	answer(at(5800*time.Millisecond), retry, map[string]bool{"o2": true}) // the watch
	if m.byTag["o2"].probe != nil {
		t.Fatalf("setup: o2 still checked")
	}
	for _, a := range m.Handle(at(6*time.Second), ConnStalled{Server: "o2"}) {
		if c, ok := a.(Cancel); ok && c.ID == probes(retry)["o3"].ID {
			t.Fatalf("the urgent check of o2 cancelled the retry of o3")
		}
	}
	// A failed server waits for its pause: a stall of it checks nothing.
	answer(at(6200*time.Millisecond), retry, map[string]bool{"o3": false})
	if s := m.byTag["o3"]; s.state != Down || s.probe != nil {
		t.Fatalf("setup: o3 %s, checked %v", s.state, s.probe != nil)
	}
	if pr, ok := probes(m.Handle(at(6500*time.Millisecond), ConnStalled{Server: "o3"}))["o3"]; ok {
		t.Fatalf("a stall checked the failed o3 again: %v", pr)
	}
}

// However many policies and tiers, every policy in «Старт» checks its selected server at once: the checks of the
// backups of the others do not take its slot.
func TestStartChecksEverySelectedServer(t *testing.T) {
	var cfg Config
	for i := 1; i <= 4; i++ {
		var tiers [][]string
		for tier := range 3 {
			var list []string
			for j := 1; j <= 5; j++ {
				list = append(list, fmt.Sprintf("p%d-t%d-%d", i, tier, j))
			}
			tiers = append(tiers, list)
		}
		cfg.Policies = append(cfg.Policies, PolicyConfig{Tag: fmt.Sprint("p", i), Tiers: tiers})
	}
	m, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	started := probes(m.Handle(t0, Tick{}))
	for _, p := range m.policies {
		if pr, ok := started[p.selected.tag]; !ok || !pr.Urgent {
			t.Errorf("%s: its selected %s not checked at once", p.tag, p.selected.tag)
		}
	}
}

// steadyServer is a server that works steadily at now, with latency, measured in this network or not.
func steadyServer(m *Machine, tag string, now time.Time, latency time.Duration, measured bool) *server {
	s := m.byTag[tag]
	s.state, s.streak, s.lastGood, s.changedAt = Working, m.p.RecoverChecks, now, t0
	s.latency, s.measured = latency, measured
	return s
}

// A latency from before this network only orders the servers: a server that has not answered a check since cannot win
// «быстрее» with it.
func TestFasterNeedsLatenciesOfThisNetwork(t *testing.T) {
	m, err := New(Config{Policies: []PolicyConfig{{Tag: "auto", Tiers: [][]string{{"a1", "f1"}}, Selected: "a1"}}})
	if err != nil {
		t.Fatal(err)
	}
	now := at(5 * time.Minute)
	m.now = now
	p := m.policies[0]
	steadyServer(m, "a1", now, 300*time.Millisecond, true)
	f1 := steadyServer(m, "f1", now, 10*time.Millisecond, false)
	if s, why := p.better(); s != nil {
		t.Fatalf("f1 won %s with the latency from before", why)
	}
	f1.measured = true
	if s, why := p.better(); s != f1 || why != ReasonFaster {
		t.Fatalf("setup: measured f1 does not win faster: %v %s", s, why)
	}
}

// A server of a higher tier that failed its check of the wave does not take the selection without the hold, however
// it answers afterwards.
func TestUpNeedsNoFailureInTheWave(t *testing.T) {
	m, err := New(Config{Policies: []PolicyConfig{{Tag: "auto", Tiers: [][]string{{"h1"}, {"o1"}}, Selected: "o1"}}})
	if err != nil {
		t.Fatal(err)
	}
	wave := at(time.Minute)
	now := wave.Add(2 * time.Second)
	m.now = now
	p := m.policies[0]
	steadyServer(m, "o1", now, 100*time.Millisecond, true)
	h1 := steadyServer(m, "h1", now, 100*time.Millisecond, true)
	h1.streak = 1
	p.ep = &episode{at: wave, failover: true, tried: map[*server]bool{h1: true}}
	if s, why := p.better(); s != h1 || why != ReasonUp {
		t.Fatalf("setup: h1 does not go up: %v %s", s, why)
	}
	h1.lastBad = wave.Add(time.Second)
	if s, why := p.better(); s != nil {
		t.Fatalf("h1 that failed in the wave won %s", why)
	}
}
