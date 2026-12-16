package selector_test

import (
	"slices"
	"testing"
	"time"

	S "ThroneCore/crown/selector"
	"ThroneCore/crown/selector/sim"
)

// udpOf is what the UDP check of server found, now.
func udpOf(s *sim.Sim, server string) S.UDP { return serverNow(s, server).UDP }

// moves are the MoveUDP actions so far.
func moves(s *sim.Sim) []S.MoveUDP {
	var list []S.MoveUDP
	for _, e := range s.Journal {
		if a, ok := e.Action.(S.MoveUDP); ok {
			list = append(list, a)
		}
	}
	return list
}

// The server for UDP is checked once it works, then once per UDPInterval while idle; the others are not checked.
func TestUDPCheckedOnTheServerForUDPOnly(t *testing.T) {
	s := newSim(t, auto(names("o", 3), []string{"w1"}), nil)
	s.Run(10*time.Minute + sec)
	require(t, s, udpOf(s, "o1") == S.UDPWorks, "o1 udp %s", udpOf(s, "o1"))
	first := s.UDPChecks("o1", 0, sec)
	require(t, s, first == 1, "o1 not checked at the start: %d", first)
	total := s.UDPChecks("", 0, 10*time.Minute+sec)
	require(t, s, total == s.UDPChecks("o1", 0, 10*time.Minute+sec), "other servers checked: %d", total)
	// One at the start, then one a minute.
	require(t, s, total <= 11, "%d UDP checks in 10 min", total)
	for _, tag := range []string{"o2", "o3", "w1"} {
		require(t, s, udpOf(s, tag) == S.UDPUnknown, "%s udp %s", tag, udpOf(s, tag))
	}
}

// A server whose TCP works and UDP does not: a silent UDP flow checks its UDP at once; its UDP flows move to the best
// server with UDP, its TCP connections and the selection stay; new UDP flows go to that server.
func TestBrokenUDPMovesUDPFlowsOnly(t *testing.T) {
	const broke, stall = 30 * sec, 35 * sec
	s := newSim(t, auto(names("o", 3), []string{"w1"}), map[string]sim.Behavior{"o2": sim.Answers(200 * ms), "o3": sim.Answers(300 * ms)})
	s.SetUDP("o1", sim.Phases(sim.Answers(50*ms), sim.Phase{From: broke, Then: sim.Hangs()}))
	var tcp, udp *sim.Conn
	s.Do(10*sec, func() { tcp, udp = s.Open("auto"), s.OpenUDP("auto") })
	s.At(stall, S.ConnStalled{Server: "o1", UDP: true, Since: s.Time(stall - 5*sec)})
	s.Run(2 * time.Minute)

	require(t, s, s.UDPChecks("o1", stall, stall+ms) == 1, "o1's UDP not checked at the stall")
	require(t, s, udp.Server == "o2" && len(udp.Moves) == 1, "udp flow on %s, moves %v", udp.Server, udp.Moves)
	gap := udp.Moves[0] - stall
	require(t, s, gap <= params.UDPTimeout+sec, "the flow moved %v after the stall", gap)
	require(t, s, !tcp.Closed && tcp.Server == "o1", "tcp closed %v on %s", tcp.Closed, tcp.Server)
	require(t, s, len(s.Selections("auto")) == 0, "selection moved: %v", s.Selections("auto"))
	require(t, s, s.M.Selected("auto") == "o1" && s.M.ForUDP("auto") == "o2", "tcp %s, udp %s", s.M.Selected("auto"), s.M.ForUDP("auto"))
	require(t, s, serverNow(s, "o1").State == S.Working, "o1 %s: a broken UDP is no failure", serverNow(s, "o1").State)
	require(t, s, udpOf(s, "o2") == S.UDPWorks, "o2's UDP not checked as the server for UDP: %s", udpOf(s, "o2"))
	// The stall was a UDP one: no TCP check of a server that answered.
	require(t, s, serverNow(s, "o1").LastBad.IsZero(), "the stall counted as a failure")
}

// The UDP of the selected server comes back: it takes the new UDP flows again within UDPInterval; the flows that moved
// stay where they are.
func TestUDPBackTakesNewFlowsOnly(t *testing.T) {
	const broke, back = 30 * sec, 90 * sec
	s := newSim(t, auto(names("o", 3), []string{"w1"}), map[string]sim.Behavior{"o2": sim.Answers(200 * ms), "o3": sim.Answers(300 * ms)})
	s.SetUDP("o1", sim.Phases(sim.Answers(50*ms), sim.Phase{From: broke, Then: sim.Refuses()}, sim.Phase{From: back, Then: sim.Answers(50 * ms)}))
	var udp *sim.Conn
	s.Do(10*sec, func() { udp = s.OpenUDP("auto") })
	s.At(35*sec, S.ConnStalled{Server: "o1", UDP: true})
	s.Run(back + params.UDPInterval + 2*sec)
	require(t, s, s.M.ForUDP("auto") == "o1", "udp still on %s after o1's UDP came back", s.M.ForUDP("auto"))
	require(t, s, udp.Server == "o2" && len(udp.Moves) == 1, "the moved flow went on to %s (%v)", udp.Server, udp.From)
}

// No server is taken for UDP while its UDP is broken and another's works: the choice walks past every broken one.
func TestBrokenUDPNotChosenWhileOneWorks(t *testing.T) {
	cfg := S.Config{Policies: []S.PolicyConfig{{Tag: "auto", Tiers: [][]string{{"o1", "o2", "o3"}}}}}
	s := newSim(t, cfg, map[string]sim.Behavior{"o2": sim.Answers(200 * ms), "o3": sim.Answers(300 * ms)})
	s.SetUDP("o1", sim.Refuses())
	s.SetUDP("o2", sim.Hangs())
	var flows []*sim.Conn
	for _, at := range []time.Duration{2 * sec, 5 * sec, 8 * sec, 12 * sec, 20 * sec} {
		s.Do(at, func() { flows = append(flows, s.OpenUDP("auto")) })
	}
	s.Run(30 * sec)
	require(t, s, s.M.ForUDP("auto") == "o3", "udp on %s", s.M.ForUDP("auto"))
	require(t, s, udpOf(s, "o1") == S.UDPBroken && udpOf(s, "o2") == S.UDPBroken && udpOf(s, "o3") == S.UDPWorks,
		"udp %s %s %s", udpOf(s, "o1"), udpOf(s, "o2"), udpOf(s, "o3"))
	for i, c := range flows {
		require(t, s, c.Server == "o3" && !c.Closed, "flow %d on %s", i, c.Server)
	}
	// Once o3's UDP is known to work, no new flow goes anywhere else.
	worksAt := time.Duration(-1)
	for _, e := range s.Journal {
		if d, ok := e.Event.(S.UDPChecked); ok && d.Server == "o3" && d.Works && worksAt < 0 {
			worksAt = e.At
		}
	}
	require(t, s, worksAt >= 0 && worksAt < 12*sec, "o3's UDP known at %v", worksAt)
	for i, c := range flows {
		if c.Opened > worksAt {
			require(t, s, len(c.Moves) == 0, "flow %d opened at %v on o3 and moved", i, c.Opened)
		}
	}
	require(t, s, s.M.Selected("auto") == "o1", "tcp selection moved to %s", s.M.Selected("auto"))
}

// When no other server has UDP, the flows stay: nothing moves to a server known broken.
func TestNoUDPAnywhereMovesNothing(t *testing.T) {
	cfg := S.Config{Policies: []S.PolicyConfig{{Tag: "auto", Tiers: [][]string{{"o1", "o2"}}}}}
	s := newSim(t, cfg, map[string]sim.Behavior{"o2": sim.Answers(200 * ms)})
	s.SetUDP("o1", sim.Refuses())
	s.SetUDP("o2", sim.Refuses())
	var udp *sim.Conn
	s.Do(sec, func() { udp = s.OpenUDP("auto") })
	s.Run(time.Minute)
	require(t, s, udpOf(s, "o1") == S.UDPBroken && udpOf(s, "o2") == S.UDPBroken, "udp %s %s", udpOf(s, "o1"), udpOf(s, "o2"))
	require(t, s, s.M.ForUDP("auto") == "o1", "udp on %s", s.M.ForUDP("auto"))
	require(t, s, udp.Server == "o1" && !udp.Closed, "the flow went to %s, closed %v", udp.Server, udp.Closed)
	// Only the flow that went to o2 while its UDP was unknown came back; none bounces since.
	n := len(moves(s))
	s.Run(5 * time.Minute)
	require(t, s, len(moves(s)) == n, "moves went on: %v", moves(s)[n:])
}

// Scenario 4 of the stand: the server of a long UDP flow hangs. The silent flow checks the server and its UDP at once;
// the flow moves to a server with UDP well within the goal of #207 (12 s median on the stand), the TCP failover
// closes the server's TCP connections.
func TestHungServerUDPFlowMoves(t *testing.T) {
	const onset = 62*sec + 500*ms // between two watch rounds
	const stallAfter = 5 * sec    // the driver's threshold
	s := newSim(t, auto(names("o", 3), []string{"w1"}), map[string]sim.Behavior{
		"o1": sim.Phases(sim.Answers(100*ms), sim.Phase{From: onset, Then: sim.Hangs()}),
		"o2": sim.Answers(200 * ms),
		"o3": sim.Answers(300 * ms),
	})
	s.SetUDP("o1", sim.Phases(sim.Answers(50*ms), sim.Phase{From: onset, Then: sim.Hangs()}))
	var tcp, udp *sim.Conn
	s.Do(10*sec, func() { tcp, udp = s.Open("auto"), s.OpenUDP("auto") })
	s.At(onset+stallAfter+sec, S.ConnStalled{Server: "o1", UDP: true, Since: s.Time(onset)})
	s.Run(onset + time.Minute)
	require(t, s, udp.Server == "o2" && len(udp.Moves) == 1 && !udp.Closed, "udp on %s, moves %v", udp.Server, udp.Moves)
	require(t, s, udp.Moves[0]-onset <= 12*sec, "the UDP flow moved %v after the hang", udp.Moves[0]-onset)
	require(t, s, tcp.Closed, "the TCP connection of the hung server stays")
	require(t, s, s.M.Selected("auto") == "o2", "selected %s", s.M.Selected("auto"))
}

// Even when a watch just missed, UDP can be checked in parallel with TCP confirmation.
func TestActiveUDPStallOverlappingWatch(t *testing.T) {
	for onset := 60 * sec; onset < 65*sec; onset += 250 * ms {
		hang := func() sim.Behavior {
			return sim.Phases(sim.Answers(100*ms), sim.Phase{From: onset, Then: sim.Hangs()})
		}
		s := newSim(t, auto(names("o", 3), names("w", 2)), map[string]sim.Behavior{"o1": hang()})
		s.SetUDP("o1", hang())
		var flow *sim.Conn
		s.Do(onset-sec, func() { flow = s.OpenUDP("auto") })
		s.At(onset+2*sec, S.ConnStalled{Server: "o1", UDP: true, Since: s.Time(onset)})
		s.Run(onset + 12*sec)
		require(t, s, !flow.Closed && len(flow.Moves) == 1 && flow.Moves[0]-onset <= 5*sec,
			"onset %v: moved at %v, closed %v", onset, flow.Moves, flow.Closed)
	}
}

// A stall says nothing new after a result of the server since the silence began: no extra check.
func TestStallAfterAResultChecksNothing(t *testing.T) {
	s := newSim(t, auto(names("o", 3), []string{"w1"}), nil)
	s.Run(62 * sec)
	last := probesOf(s, "o1")
	lastProbe := last[len(last)-1]
	udpAt := time.Duration(-1)
	for _, e := range s.Journal {
		if a, ok := e.Action.(S.CheckUDP); ok && a.Server == "o1" {
			udpAt = e.At
		}
	}
	// Silent since before the last check and the last UDP check: both answered since.
	since := min(lastProbe, udpAt) - sec
	s.At(62*sec+100*ms, S.ConnStalled{Server: "o1", UDP: true, Since: s.Time(since)})
	s.Run(62*sec + 200*ms)
	require(t, s, len(probesOf(s, "o1")) == len(last), "an extra check: %v", probesOf(s, "o1"))
	require(t, s, s.UDPChecks("o1", 62*sec, 63*sec) == 0, "an extra UDP check")
}

// A change of network forgets the UDP flags; a UDP check from before it says nothing.
func TestNetworkChangeForgetsUDP(t *testing.T) {
	s := newSim(t, auto(names("o", 3), []string{"w1"}), nil)
	s.SetUDP("o1", sim.Sequence(sim.Answers(50*ms), sim.Reply{Hang: true}))
	s.Run(sec)
	// The first check of o1's UDP hangs; the network changes before it times out.
	s.At(2*sec, S.NetworkChanged{})
	s.Run(10 * sec)
	require(t, s, udpOf(s, "o1") == S.UDPWorks, "o1 udp %s: the old check counted", udpOf(s, "o1"))
	checks := s.UDPChecks("o1", 2*sec, 10*sec)
	require(t, s, checks == 1, "o1's UDP checked %d times after the change", checks)
}

// A failed server that answers again has its UDP checked again: what was found before the failure is stale.
func TestRecoveredServerForgetsUDP(t *testing.T) {
	const onset, back = 20 * sec, 50 * sec
	cfg := S.Config{Policies: []S.PolicyConfig{{Tag: "auto", Tiers: [][]string{{"o1", "o2"}}}}}
	s := newSim(t, cfg, map[string]sim.Behavior{
		"o1": sim.Phases(sim.Answers(100*ms), sim.Phase{From: onset, Then: sim.Hangs()}, sim.Phase{From: back, Then: sim.Answers(100 * ms)}),
	})
	s.SetUDP("o1", sim.Refuses())
	s.Run(5 * sec)
	require(t, s, udpOf(s, "o1") == S.UDPBroken, "o1 udp %s", udpOf(s, "o1"))
	s.Run(back + time.Minute)
	status := serverNow(s, "o1")
	require(t, s, status.State != S.Down, "o1 %s", status.State)
	require(t, s, slices.ContainsFunc(s.Journal, func(e sim.Entry) bool {
		a, ok := e.Action.(S.CheckUDP)
		return ok && a.Server == "o1" && e.At > back
	}) || status.UDP == S.UDPUnknown, "o1's broken UDP kept after its failure: %s", status.UDP)
}

// A UDP flow that came back to a server whose UDP is broken (the failover of the other server left nothing else) moves
// again once a server with UDP works: the next failed check of the broken server moves it.
func TestFlowBackOnBrokenUDPMovesAgain(t *testing.T) {
	const down, back = 30 * sec, 60 * sec
	cfg := S.Config{Policies: []S.PolicyConfig{{Tag: "auto", Tiers: [][]string{{"o1", "o2"}}}}}
	s := newSim(t, cfg, map[string]sim.Behavior{
		"o2": sim.Phases(sim.Answers(200*ms), sim.Phase{From: down, Then: sim.Refuses()}, sim.Phase{From: back, Then: sim.Answers(200 * ms)}),
	})
	s.SetUDP("o1", sim.Refuses())
	var udp *sim.Conn
	s.Do(5*sec, func() { udp = s.OpenUDP("auto") })
	s.At(6*sec, S.ConnStalled{Server: "o1", UDP: true})
	s.Run(down - sec)
	require(t, s, udp.Server == "o2", "the flow on %s before o2 fails", udp.Server)
	// o2 fails: its flows reopen through the server for UDP, o1, the only one left.
	s.Do(down+sec, func() { s.M.Handle(s.Time(s.Now()), S.DialFailed{Server: "o2"}) })
	s.Run(back - sec)
	require(t, s, udp.Server == "o1", "the flow on %s while o2 is down", udp.Server)
	s.Run(back + 3*time.Minute)
	require(t, s, udp.Server == "o2", "the flow stays on %s with broken UDP: udp choice %s, o2 %s/%s", udp.Server,
		s.M.ForUDP("auto"), serverNow(s, "o2").State, udpOf(s, "o2"))
}

// UDP flows wait on a broken server and every other server's UDP was found broken before: the backups are checked
// again sooner (UDPRecheck), so one whose UDP came back takes the flows soon, not at some later minute.
func TestStaleBrokenBackupIsCheckedAgain(t *testing.T) {
	const stall, back = 35 * sec, 50 * sec
	cfg := S.Config{Policies: []S.PolicyConfig{{Tag: "auto", Tiers: [][]string{{"o1", "o2"}}}}}
	s := newSim(t, cfg, map[string]sim.Behavior{"o2": sim.Answers(200 * ms)})
	s.SetUDP("o1", sim.Phases(sim.Answers(50*ms), sim.Phase{From: 30 * sec, Then: sim.Refuses()}))
	s.SetUDP("o2", sim.Phases(sim.Refuses(), sim.Phase{From: back, Then: sim.Answers(50 * ms)}))
	var udp *sim.Conn
	s.Do(10*sec, func() { udp = s.OpenUDP("auto") })
	s.At(stall, S.ConnStalled{Server: "o1", UDP: true})
	s.Run(back - sec)
	require(t, s, udpOf(s, "o1") == S.UDPBroken && udpOf(s, "o2") == S.UDPBroken, "udp %s %s", udpOf(s, "o1"), udpOf(s, "o2"))
	s.Run(back + params.UDPRecheck + params.UDPTimeout)
	require(t, s, s.M.ForUDP("auto") == "o2" && udpOf(s, "o2") == S.UDPWorks, "udp on %s, o2 %s", s.M.ForUDP("auto"), udpOf(s, "o2"))
	require(t, s, udp.Server == "o2", "the flow on %s", udp.Server)
	// Once nothing waits, the checks are back to once a minute: o2 as the server for UDP, o1 as the selected server
	// with broken UDP.
	s.Run(7 * time.Minute)
	n := s.UDPChecks("", 2*time.Minute, 7*time.Minute)
	require(t, s, n <= 10, "%d UDP checks in 5 idle minutes", n)
}

// A subscription without UDP and no UDP flow: once every flag is broken, one UDP check a minute, not the faster
// re-checks that serve waiting flows.
func TestNoUDPAnywhereChecksOnceAMinute(t *testing.T) {
	cfg := S.Config{Policies: []S.PolicyConfig{{Tag: "auto", Tiers: [][]string{names("o", 5)}}}}
	s := newSim(t, cfg, nil)
	for _, tag := range names("o", 5) {
		s.SetUDP(tag, sim.Refuses())
	}
	s.Run(15 * time.Minute)
	n := s.UDPChecks("", 5*time.Minute, 15*time.Minute)
	require(t, s, n <= 11, "%d UDP checks in 10 minutes", n)
}

// A single UDP flow with nowhere to go stays silent for minutes; the driver reports it again every 30 s. A backup whose
// UDP comes back long after the first silence is still found, and the flow moves there.
func TestLongWaitingFlowFindsABackupBack(t *testing.T) {
	cfg := S.Config{Policies: []S.PolicyConfig{{Tag: "auto", Tiers: [][]string{{"o1", "o2", "o3"}}}}}
	s := newSim(t, cfg, map[string]sim.Behavior{"o2": sim.Answers(200 * ms), "o3": sim.Answers(300 * ms)})
	s.SetUDP("o1", sim.Phases(sim.Answers(50*ms), sim.Phase{From: 30 * sec, Then: sim.Refuses()}))
	s.SetUDP("o2", sim.Phases(sim.Refuses(), sim.Phase{From: 3 * time.Minute, Then: sim.Answers(50 * ms)}))
	s.SetUDP("o3", sim.Refuses())
	var udp *sim.Conn
	s.Do(10*sec, func() { udp = s.OpenUDP("auto") })
	since := map[string]time.Time{}
	for at := 35 * sec; at < 8*time.Minute; at += 30 * sec {
		s.Do(at, func() {
			if _, ok := since[udp.Server]; !ok {
				since[udp.Server] = s.Time(at - 5*sec)
			}
			s.At(s.Now(), S.ConnStalled{Server: udp.Server, UDP: true, Since: since[udp.Server]})
		})
	}
	s.Run(4 * time.Minute)
	require(t, s, udp.Server == "o2" && udpOf(s, "o2") == S.UDPWorks, "the flow on %s, o2 %s", udp.Server, udpOf(s, "o2"))
}

// The faster re-checks take WaveSize backups a round, one round per UDPRecheck, however many backups there are.
func TestRetryRoundsAreCapped(t *testing.T) {
	tags := names("o", 12)
	cfg := S.Config{Policies: []S.PolicyConfig{{Tag: "auto", Tiers: [][]string{tags}}}}
	s := newSim(t, cfg, nil)
	for _, tag := range tags {
		s.SetUDP(tag, sim.Refuses())
	}
	s.Do(5*sec, func() { s.OpenUDP("auto") })
	for at := 10 * sec; at < 5*time.Minute; at += 30 * sec {
		s.At(at, S.ConnStalled{Server: "o1", UDP: true, Since: s.Time(5 * sec)})
	}
	s.Run(5 * time.Minute)
	for from := 2 * time.Minute; from < 4*time.Minute; from += params.UDPRecheck {
		n := s.UDPChecks("", from, from+params.UDPRecheck)
		require(t, s, n <= params.WaveSize+1, "%d UDP checks in [%v, %v)", n, from, from+params.UDPRecheck)
	}
}
