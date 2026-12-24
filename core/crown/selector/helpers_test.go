package selector_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"ThroneCore/crown/selector"
	"ThroneCore/crown/selector/sim"
)

const (
	ms  = time.Millisecond
	sec = time.Second
)

var params = selector.DefaultParams()

// names are prefix1 … prefixN.
func names(prefix string, n int) []string {
	list := make([]string, n)
	for i := range list {
		list[i] = fmt.Sprintf("%s%d", prefix, i+1)
	}
	return list
}

// auto is «Авто»: the ordinary servers, then the servers for whitelists.
func auto(ordinary, whitelist []string) selector.Config {
	return selector.Config{Policies: []selector.PolicyConfig{{Tag: "auto", Tiers: [][]string{ordinary, whitelist}}}}
}

func newSim(t *testing.T, cfg selector.Config, servers map[string]sim.Behavior) *sim.Sim {
	t.Helper()
	if servers == nil {
		servers = map[string]sim.Behavior{}
	}
	s, err := sim.New(cfg, servers)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// require fails the test with the tail of the journal when ok is false.
func require(t *testing.T, s *sim.Sim, ok bool, format string, args ...any) {
	t.Helper()
	if !ok {
		lines := strings.Split(strings.TrimRight(s.Dump(), "\n"), "\n")
		if len(lines) > 150 {
			lines = append([]string{"…"}, lines[len(lines)-150:]...)
		}
		t.Fatalf(format+"\njournal:\n%s", append(args, strings.Join(lines, "\n"))...)
	}
}

// passed reports whether policy went from one state straight to the other.
func passed(s *sim.Sim, policy string, from, to selector.State) bool {
	return passedAfter(s, policy, from, to, 0)
}

// passedAfter reports whether policy went from one state straight to the other at or after the time after.
func passedAfter(s *sim.Sim, policy string, from, to selector.State, after time.Duration) bool {
	states := s.States(policy)
	for i := 1; i < len(states); i++ {
		if states[i-1].State == from && states[i].State == to && states[i].At >= after {
			return true
		}
	}
	return false
}

// backupAnsweredWhileChecking reports whether a server other than o1 answered a check while «auto» was in Checking.
func backupAnsweredWhileChecking(s *sim.Sim) bool {
	checking := false
	servers := map[selector.ProbeID]string{}
	for _, e := range s.Journal {
		if a, ok := e.Action.(selector.Probe); ok {
			servers[a.ID] = a.Server
		}
		if e.Action == nil && e.Event == nil && e.Policy == "auto" {
			checking = e.State == selector.Checking
		}
		if done, ok := e.Event.(selector.ProbeDone); ok && done.OK && checking && servers[done.ID] != "o1" {
			return true
		}
	}
	return false
}

// visited reports whether policy entered state.
func visited(s *sim.Sim, policy string, state selector.State) bool {
	return slices.ContainsFunc(s.States(policy), func(st sim.StateAt) bool { return st.State == state })
}

// stateNow is the state of policy now.
func stateNow(s *sim.Sim, policy string) selector.PolicyStatus {
	p, _ := s.M.Snapshot().Policy(policy)
	return p
}

func serverNow(s *sim.Sim, tag string) selector.ServerStatus {
	status, _ := s.M.Snapshot().Server(tag)
	return status
}

// selectionAt is the time of the first Select of policy to server at or after from, and whether there is one.
func selectionAt(s *sim.Sim, policy, server string, from time.Duration) (time.Duration, selector.Reason, bool) {
	for _, e := range s.Journal {
		if a, ok := e.Action.(selector.Select); ok && a.Policy == policy && a.Server == server && e.At >= from {
			return e.At, a.Reason, true
		}
	}
	return 0, "", false
}

// selections are the servers the selection of policy moved to.
func selections(s *sim.Sim, policy string) (servers []string) {
	for _, move := range s.Selections(policy) {
		servers = append(servers, move.Server)
	}
	return servers
}

// probesOf are the times the checks of server started.
func probesOf(s *sim.Sim, server string) []time.Duration {
	var list []time.Duration
	for _, e := range s.Journal {
		if a, ok := e.Action.(selector.Probe); ok && a.Server == server {
			list = append(list, e.At)
		}
	}
	return list
}

// openOn opens n connections of policy at the time at.
func openOn(s *sim.Sim, policy string, at time.Duration, n int) {
	s.Do(at, func() {
		for range n {
			s.Open(policy)
		}
	})
}

func closedOn(s *sim.Sim, server string) []*sim.Conn {
	return slices.DeleteFunc(s.Closed(), func(c *sim.Conn) bool { return c.Server != server })
}
