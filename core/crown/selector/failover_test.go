package selector_test

import (
	"testing"
	"time"

	S "ThroneCore/crown/selector"
	"ThroneCore/crown/selector/sim"
)

// The failover of #206: the deadline of a check by the server's own latency, the cap on the checks while nobody
// answers, and the way back when the network returns.

// timeoutsOf are the deadlines of the checks of server, in order.
func timeoutsOf(s *sim.Sim, server string) []time.Duration {
	var list []time.Duration
	for _, e := range s.Journal {
		if a, ok := e.Action.(S.Probe); ok && a.Server == server {
			list = append(list, a.Timeout)
		}
	}
	return list
}

// A server first gets the whole ProbeTimeout; once its checks answered in this network, Factor times how long they
// take, within ProbeTimeoutMin and ProbeTimeout.
func TestDeadlineFollowsTheServersOwnChecks(t *testing.T) {
	cfg := S.Config{Policies: []S.PolicyConfig{{Tag: "auto", Tiers: [][]string{{"fast"}, {"mid"}, {"slow"}}}}}
	// A tier each: the best backup of every tier is watched.
	s := newSim(t, cfg, map[string]sim.Behavior{
		"fast": sim.Answers(50 * ms),
		"mid":  sim.Answers(400 * ms),
		"slow": sim.Answers(1200 * ms),
	})
	s.Run(30 * sec)

	for server, want := range map[string]time.Duration{
		"fast": params.ProbeTimeoutMin,
		"mid":  time.Duration(params.ProbeTimeoutFactor) * 400 * ms,
		"slow": params.ProbeTimeout,
	} {
		timeouts := timeoutsOf(s, server)
		require(t, s, len(timeouts) >= 2, "%s checked %d times", server, len(timeouts))
		require(t, s, timeouts[0] == params.ProbeTimeout, "%s: first deadline %v, want %v", server, timeouts[0], params.ProbeTimeout)
		last := timeouts[len(timeouts)-1]
		require(t, s, last == want, "%s: deadline %v, want %v", server, last, want)
	}
}

// The selected server hangs, a neighbour of its tier works: the selection moves one confirming deadline after the
// watch noticed it, not after two ProbeTimeouts, and nothing moves twice.
func TestHungServerLeavesInItsOwnDeadline(t *testing.T) {
	const onset = 2*time.Minute + 300*ms
	s := newSim(t, auto(names("o", 3), []string{"w1"}), map[string]sim.Behavior{
		"o1": sim.Phases(sim.Answers(80*ms), sim.Phase{From: onset, Then: sim.Hangs()}),
		"o2": sim.Answers(90 * ms),
		"o3": sim.Answers(120 * ms),
	})
	openOn(s, "auto", onset-time.Second, 3)
	s.Run(onset + time.Minute)

	at, why, ok := selectionAt(s, "auto", "o2", onset)
	require(t, s, ok && why == S.ReasonFailover, "never on o2")
	limit := params.WatchInterval + params.ProbeTimeoutMin + params.ConfirmTimeoutMin + 10*ms
	require(t, s, at-onset <= limit, "o2 at +%v, want within %v", at-onset, limit)
	doubt := checkingAt(s, onset)
	require(t, s, at-doubt <= params.ConfirmTimeoutMin+10*ms, "o2 %v after the doubt, want within one deadline", at-doubt)
	require(t, s, len(s.Selections("auto")) == 1, "selections: %v", s.Selections("auto"))
	require(t, s, len(closedOn(s, "o1")) == 3, "connections of o1 closed: %d", len(closedOn(s, "o1")))
}

// checkingAt is when the policy «auto» entered Checking at or after from.
func checkingAt(s *sim.Sim, from time.Duration) time.Duration {
	for _, st := range s.States("auto") {
		if st.State == S.Checking && st.At >= from {
			return st.At
		}
	}
	return -1
}

// The whole network grows slower, past the deadlines of the servers: with no server answering quickly, a missed short
// deadline confirms nothing and the server is checked again with the whole ProbeTimeout. The selection stays, nothing
// closes, and the policy never goes silent nor to another tier. A server that is slower too, though still within the
// floor of the deadline, proves nothing either.
func TestSlowerNetworkClosesNothing(t *testing.T) {
	for _, w1 := range []time.Duration{1300 * ms, params.ProbeTimeoutMin - 50*ms} {
		t.Run(w1.String(), func(t *testing.T) { slowerNetworkClosesNothing(t, w1) })
	}
}

func slowerNetworkClosesNothing(t *testing.T, w1 time.Duration) {
	const onset = 2 * time.Minute
	servers := map[string]sim.Behavior{}
	// Within Tolerance of each other in the tier, so no move «faster» either.
	for tag, slow := range map[string]time.Duration{"o1": 1500 * ms, "o2": 1450 * ms, "o3": 1550 * ms, "w1": w1} {
		servers[tag] = sim.Phases(sim.Answers(100*ms), sim.Phase{From: onset, Then: sim.Answers(slow)})
	}
	s := newSim(t, auto(names("o", 3), []string{"w1"}), servers)
	openOn(s, "auto", onset-time.Second, 3)
	s.Run(onset + 5*time.Minute)

	require(t, s, len(closedOn(s, "o1")) == 0, "connections of o1 closed: %d", len(closedOn(s, "o1")))
	require(t, s, stateNow(s, "auto").State == S.Running, "state %s", stateNow(s, "auto").State)
	require(t, s, serverNow(s, "o1").State != S.Down, "o1 %s", serverNow(s, "o1").State)
	// A move «faster» within the tier, while the smoothed latencies catch up, closes nothing and is allowed.
	for _, sel := range s.Selections("auto") {
		require(t, s, sel.Reason == S.ReasonFaster && sel.Server[0] == 'o', "selection %v", sel)
	}
	require(t, s, len(s.Notifies("auto")) == 0, "notifies: %v", s.Notifies("auto"))
	require(t, s, !visited(s, "auto", S.Searching) && !visited(s, "auto", S.Silent), "searched or went silent")
}

// The whole network grows slower in a big group: once some servers have confirmed it, a server checked later, with a
// pace from before, is not failed by its own deadline: none goes down.
func TestSlowerNetworkFailsNoLaterServer(t *testing.T) {
	const onset = 2 * time.Minute
	ordinary, whitelist := names("o", 12), names("w", 2)
	servers := map[string]sim.Behavior{}
	for _, tag := range append(append([]string{}, ordinary...), whitelist...) {
		servers[tag] = sim.Phases(sim.Answers(100*ms), sim.Phase{From: onset, Then: sim.Answers(1500 * ms)})
	}
	s := newSim(t, auto(ordinary, whitelist), servers)
	down := map[string]time.Duration{}
	for at := onset; at < onset+5*time.Minute; at += 100 * ms {
		s.Do(at, func() {
			for tag := range servers {
				if _, seen := down[tag]; !seen && serverNow(s, tag).State == S.Down {
					down[tag] = at
				}
			}
		})
	}
	s.Run(onset + 5*time.Minute)

	require(t, s, len(down) == 0, "went down: %v", down)
}

// A latency within the floor of the deadline moves nothing.
func TestSlowerWithinTheFloorMovesNothing(t *testing.T) {
	const onset = 2 * time.Minute
	servers := map[string]sim.Behavior{}
	for _, tag := range []string{"o1", "o2", "o3", "w1"} {
		servers[tag] = sim.Phases(sim.Answers(50*ms), sim.Phase{From: onset, Then: sim.Answers(params.ProbeTimeoutMin - 100*ms)})
	}
	s := newSim(t, auto(names("o", 3), []string{"w1"}), servers)
	openOn(s, "auto", onset-time.Second, 3)
	s.Run(onset + 5*time.Minute)

	require(t, s, !visited(s, "auto", S.Checking), "went checking")
	require(t, s, len(s.Closed()) == 0, "%d connections closed", len(s.Closed()))
}

// Nobody answers in a big group: every policy is silent within a minute, then no minute starts more than
// SilentChecksPerMinute checks, and the rounds still check the first tier of each policy.
func TestNobodyAnswersKeepsUnderTheCap(t *testing.T) {
	const onset = time.Minute
	ordinary, whitelist := names("o", 30), names("w", 2)
	servers := map[string]sim.Behavior{}
	for _, tag := range append(append([]string{}, ordinary...), whitelist...) {
		servers[tag] = sim.Phases(sim.Answers(100*ms), sim.Phase{From: onset, Then: sim.Hangs()})
	}
	cfg := S.Config{Policies: []S.PolicyConfig{
		{Tag: "auto", Tiers: [][]string{ordinary, whitelist}},
		{Tag: "auto-wl", Tiers: [][]string{whitelist, ordinary}},
	}}
	s := newSim(t, cfg, servers)
	openOn(s, "auto", onset-time.Second, 3)
	s.Run(onset + 15*time.Minute)

	quiet := time.Duration(-1)
	for _, st := range s.States("auto") {
		if st.State == S.Silent {
			quiet = st.At
		}
	}
	for _, st := range s.States("auto-wl") {
		if st.State == S.Silent && st.At > quiet {
			quiet = st.At
		}
	}
	require(t, s, quiet > 0, "never silent")
	// The search tries each server once: the retries of the servers it tried, after their pauses, do not hold it open,
	// so the cap holds from the second minute (the live s3 with 30 servers: 4 minutes without it).
	require(t, s, quiet <= onset+time.Minute, "silent only at %v", quiet)
	starts := probesOfAll(s)
	for from := quiet; from+time.Minute <= onset+15*time.Minute; from += 5 * sec {
		n := 0
		for _, at := range starts {
			if at >= from && at < from+time.Minute {
				n++
			}
		}
		require(t, s, n <= params.SilentChecksPerMinute, "%d checks in the minute from %v", n, from)
	}
	require(t, s, len(s.Selections("auto")) == 0 && len(s.Closed()) == 0, "selections %v, closed %d", s.Selections("auto"), len(s.Closed()))
	// The servers for whitelists, the first tier of the second policy, are still checked in every Silent round.
	w1 := probesOf(s, "w1")
	require(t, s, len(w1) > 0 && w1[len(w1)-1] > onset+10*time.Minute, "w1 last checked at %v", w1)
}

// Nobody answers in a big tier, then one server outside the first of the tier answers again (a block of some addresses
// only): the retries of the failed servers, within their half of the cap and the server checked longest ago first,
// still find it, wherever it is in the list. The rounds alone check the same first servers of the tier every time.
func TestNobodyAnswersThenOneServerFarDownTheTier(t *testing.T) {
	ordinary, whitelist := names("o", 30), names("w", 2)
	two := S.Config{Policies: []S.PolicyConfig{
		{Tag: "auto", Tiers: [][]string{ordinary, whitelist}},
		{Tag: "copy", Tiers: [][]string{whitelist, ordinary}},
	}}
	one := S.Config{Policies: []S.PolicyConfig{{Tag: "auto", Tiers: [][]string{ordinary}}}}
	const down = time.Minute
	for _, c := range []struct {
		cfg    S.Config
		server string
		back   time.Duration
	}{{one, "o10", 6 * time.Minute}, {one, "o24", 20 * time.Minute}, {two, "o22", 40 * time.Minute}, {two, "o30", 40 * time.Minute}} {
		servers := map[string]sim.Behavior{}
		for _, tag := range append(append([]string{}, ordinary...), whitelist...) {
			servers[tag] = sim.Phases(sim.Answers(100*ms), sim.Phase{From: down, Then: sim.Hangs()})
		}
		servers[c.server] = sim.Phases(sim.Answers(100*ms), sim.Phase{From: down, Then: sim.Hangs()},
			sim.Phase{From: c.back, Then: sim.Answers(100 * ms)})
		s := newSim(t, c.cfg, servers)
		s.Run(c.back + 2*params.RetryPauseMax)

		require(t, s, s.M.Selected("auto") == c.server, "%s back at %v: selected %s, %s checked at %v", c.server, c.back,
			s.M.Selected("auto"), c.server, probesOf(s, c.server))
	}
}

// probesOfAll are the times every check started.
func probesOfAll(s *sim.Sim) []time.Duration {
	var list []time.Duration
	for _, e := range s.Journal {
		if _, ok := e.Action.(S.Probe); ok {
			list = append(list, e.At)
		}
	}
	return list
}

// The cap lifts as soon as a server answers again: the selection comes back without waiting for the minute.
func TestCapLiftsWhenAServerAnswers(t *testing.T) {
	const onset, back = time.Minute, 6 * time.Minute
	servers := map[string]sim.Behavior{}
	for _, tag := range names("o", 30) {
		servers[tag] = sim.Phases(sim.Answers(100*ms), sim.Phase{From: onset, Then: sim.Hangs()}, sim.Phase{From: back, Then: sim.Answers(100 * ms)})
	}
	servers["w1"] = sim.Phases(sim.Answers(100*ms), sim.Phase{From: onset, Then: sim.Hangs()})
	s := newSim(t, auto(names("o", 30), []string{"w1"}), servers)
	s.Run(back + 5*time.Minute)

	require(t, s, stateNow(s, "auto").State == S.Running, "state %s", stateNow(s, "auto").State)
	notifies := s.Notifies("auto")
	require(t, s, len(notifies) == 2 && notifies[1].Kind == S.AnswersAgain, "notifies %v", notifies)
}

// The whole network is down for 20 minutes, then works again: «Авто» and its copy for the whitelists (the last tier
// first) come back without closing the connections opened meanwhile through the servers that work again, and without
// moving the copy's selection there and back.
func TestOutageEndsWithoutClosingFreshConnections(t *testing.T) {
	const down = time.Minute
	// Tiers past WaveSize+1 servers: the first check after the outage may be a background retry of a server off the
	// round. The end of the outage falls anywhere in the rounds and retries.
	for _, size := range []int{3, 5, 10} {
		for back := 20 * time.Minute; back < 23*time.Minute; back += 7 * time.Second {
			ordinary, whitelist := names("o", size), names("w", 3)
			cfg := S.Config{Policies: []S.PolicyConfig{
				{Tag: "auto", Tiers: [][]string{ordinary, whitelist}},
				{Tag: "copy", Tiers: [][]string{whitelist, ordinary}},
			}}
			servers := map[string]sim.Behavior{}
			for _, tag := range append(append([]string{}, ordinary...), whitelist...) {
				servers[tag] = sim.Phases(sim.Answers(100*ms), sim.Phase{From: down, Then: sim.Hangs()},
					sim.Phase{From: back, Then: sim.Answers(100 * ms)})
			}
			s := newSim(t, cfg, servers)
			for at := back + 2*time.Second; at < back+time.Minute; at += 2 * time.Second {
				s.Do(at, func() { s.Open("auto"); s.Open("copy") })
			}
			s.Run(back + 5*time.Minute)

			for _, c := range s.Closed() {
				require(t, s, c.Opened < down, "%d servers, back at %v: a connection opened at %v through %s closed at %v",
					size, back, c.Opened, c.Server, c.ClosedAt)
			}
			// The selection waits for one check of its own, not for the next round.
			answered := time.Duration(-1)
			for _, e := range s.Journal {
				if done, ok := e.Event.(S.ProbeDone); ok && done.OK && e.At >= back {
					answered = e.At
					break
				}
			}
			for _, tag := range []string{"auto", "copy"} {
				require(t, s, len(s.Selections(tag)) == 0, "%d servers, back at %v: %s moved: %v",
					size, back, tag, s.Selections(tag))
				running := time.Duration(-1)
				for _, st := range s.States(tag) {
					if st.At >= back && st.State == S.Running {
						running = st.At
						break
					}
				}
				require(t, s, answered >= 0 && running >= 0 && running-answered <= time.Second,
					"%d servers, back at %v: %s works again at %v, the first answer at %v", size, back, tag, running, answered)
			}
		}
	}
}

// lateFrom answers after latency, except the checks that start within [from, to): those answer at done(start).
func lateFrom(latency, from, to time.Duration, done func(start time.Duration) time.Duration) sim.Behavior {
	return func(at time.Duration) sim.Reply {
		if at >= from && at < to {
			return sim.Reply{OK: true, Latency: done(at)}
		}
		return sim.Reply{OK: true, Latency: latency}
	}
}

// A healthy selected server answers late for a moment, as in a real network: a resent SYN (1.2 s), or a port closed
// for 2 s that Windows retries until it opens. A watch check may miss its floor, but the check that confirms the doubt
// waits ConfirmTimeoutMin: nothing moves and nothing closes, wherever the moment falls among the checks.
func TestLateAnswerMovesNothing(t *testing.T) {
	for name, done := range map[string]func(onset time.Duration) func(time.Duration) time.Duration{
		"resent SYN": func(time.Duration) func(time.Duration) time.Duration {
			return func(time.Duration) time.Duration { return 1200 * ms }
		},
		"refused 2s": func(onset time.Duration) func(time.Duration) time.Duration {
			return func(start time.Duration) time.Duration { return onset + 2100*ms - start }
		},
	} {
		t.Run(name, func(t *testing.T) {
			for onset := 2 * time.Minute; onset < 2*time.Minute+params.WatchInterval; onset += 250 * ms {
				window := 3 * time.Second
				if name == "refused 2s" {
					window = 2 * time.Second
				}
				s := newSim(t, auto(names("o", 3), []string{"w1"}), map[string]sim.Behavior{
					"o1": lateFrom(80*ms, onset, onset+window, done(onset)),
					"o2": sim.Answers(90 * ms),
					"o3": sim.Answers(120 * ms),
				})
				openOn(s, "auto", onset-time.Second, 3)
				s.Run(onset + time.Minute)

				// The late answer raises the latency of o1: a move «faster» closes nothing and is allowed.
				for _, sel := range s.Selections("auto") {
					require(t, s, sel.Reason == S.ReasonFaster, "onset %v: selection %v", onset, sel)
				}
				require(t, s, len(closedOn(s, "o1")) == 0, "onset %v: connections of o1 closed", onset)
			}
		})
	}
}

// The selected server hangs while its healthy neighbour answers a resent SYN late: the selection moves to the
// neighbour, not down to the whitelist tier.
func TestHungServerLeavesToItsTierThroughALateAnswer(t *testing.T) {
	for onset := 2 * time.Minute; onset < 2*time.Minute+params.WatchInterval; onset += 250 * ms {
		s := newSim(t, auto([]string{"o1", "o2"}, []string{"w1"}), map[string]sim.Behavior{
			"o1": sim.Phases(sim.Answers(80*ms), sim.Phase{From: onset, Then: sim.Hangs()}),
			"o2": lateFrom(90*ms, onset, onset+10*time.Second, func(time.Duration) time.Duration { return 1200 * ms }),
			"w1": sim.Answers(100 * ms),
		})
		s.Run(onset + time.Minute)

		sel := s.Selections("auto")
		require(t, s, len(sel) == 1 && sel[0].Server == "o2", "onset %v: selections %v", onset, sel)
	}
}

// Traffic through the selected server proves it and puts off its check, but only by an interval from that traffic,
// not by a round: a hang right after the last answer is noticed as soon as a hang without traffic.
func TestWatchKeepsItsPaceAfterTraffic(t *testing.T) {
	for answered := 2 * time.Minute; answered < 2*time.Minute+params.WatchInterval; answered += 250 * ms {
		onset := answered + 100*ms
		s := newSim(t, auto(names("o", 3), []string{"w1"}), map[string]sim.Behavior{
			"o1": sim.Phases(sim.Answers(80*ms), sim.Phase{From: onset, Then: sim.Hangs()}),
			"o2": sim.Answers(90 * ms),
			"o3": sim.Answers(120 * ms),
		})
		s.At(answered, S.ConnAnswered{Server: "o1"})
		s.Run(onset + time.Minute)

		at, _, ok := selectionAt(s, "auto", "o2", onset)
		limit := params.WatchInterval + params.ProbeTimeoutMin + params.ConfirmTimeoutMin + 10*ms
		require(t, s, ok && at-answered <= limit, "traffic at %v: on o2 at %v, want within %v", answered, at, limit)
	}
}

// The watch is put off from the time the traffic was answered, not from the time the driver reported it (#222).
func TestWatchIsPutOffFromTheAnswer(t *testing.T) {
	s := newSim(t, auto(names("o", 3), []string{"w1"}), nil)
	s.At(22*sec+900*ms, S.ConnAnswered{Server: "o1", Sent: s.Time(22*sec - 50*ms), At: s.Time(22 * sec)})
	s.Run(40 * sec)
	var after []time.Duration
	for _, p := range probesOf(s, "o1") {
		if p > 22*sec {
			after = append(after, p)
		}
	}
	require(t, s, len(after) > 0 && after[0] == 22*sec+params.WatchInterval, "o1 checked at %v after the answer", after)
}

// An answer to what was sent before the selected server's check failed may have come before it hung: it neither makes
// the doubtful server work again nor puts its failover off (#222). An answer to what was sent after the failed check
// does: the server works.
func TestStaleAnswerDoesNotHideAHang(t *testing.T) {
	const onset = 2*time.Minute + 2*sec
	for _, stale := range []bool{true, false} {
		phases := []sim.Phase{{From: onset, Then: sim.Hangs()}}
		if !stale {
			// The checks of o1 miss for a while (the check host, not the server), and its traffic is answered meanwhile.
			phases = append(phases, sim.Phase{From: onset + 8*sec, Then: sim.Answers(80 * ms)})
		}
		s := newSim(t, auto(names("o", 3), []string{"w1"}), map[string]sim.Behavior{
			"o1": sim.Phases(sim.Answers(80*ms), phases...),
			"o2": sim.Answers(90 * ms),
		})
		injected := false
		for at := onset; at < onset+20*sec; at += 50 * ms {
			s.Do(at, func() {
				if injected || serverNow(s, "o1").State != S.Doubtful {
					return
				}
				injected = true
				sent := s.Time(onset - 200*ms)
				if !stale {
					sent = s.Time(s.Now() - 10*ms)
				}
				s.At(s.Now(), S.ConnAnswered{Server: "o1", Sent: sent, At: s.Time(s.Now())})
				s.Do(s.Now(), func() {
					want := S.Doubtful
					if !stale {
						want = S.Working
					}
					require(t, s, serverNow(s, "o1").State == want, "stale %v: o1 %s after the answer", stale, serverNow(s, "o1").State)
				})
			})
		}
		s.Run(onset + time.Minute)
		require(t, s, injected, "stale %v: o1 never doubtful", stale)
		at, _, moved := selectionAt(s, "auto", "o2", onset)
		if stale {
			limit := params.WatchInterval + params.ProbeTimeoutMin + params.ConfirmTimeoutMin + 10*ms
			require(t, s, moved && at-onset <= limit, "on o2 at %v, want within %v of the hang", at, limit)
		} else {
			require(t, s, !moved, "moved to o2 at %v though o1's traffic answered", at)
		}
	}
}

// Traffic answers through the selected server until it hangs, so its watch is put off and its traffic is reported
// silent before it fails. The silence still counts once it fails: it is checked at once with the whole time, and its
// connections close then, not after its pause (#222).
func TestSilenceBeforeTheFailureStillCounts(t *testing.T) {
	const onset = time.Minute + 30*ms
	s := newSim(t, auto(names("o", 3), []string{"w1"}), map[string]sim.Behavior{
		"o1": sim.Phases(sim.Answers(80*ms), sim.Phase{From: onset, Then: sim.Hangs()}),
		"o2": sim.Answers(90 * ms),
	})
	s.Do(30*sec, func() { s.OpenOn("auto", "o1") })
	// The driver reports the answers once a second, the latest one each time: the last answer before the hang comes
	// to the model after the silence began.
	for scan := 40*sec + 500*ms; scan <= onset+500*ms; scan += sec {
		answer := min(scan-50*ms, onset-30*ms)
		s.At(scan, S.ConnAnswered{Server: "o1", Sent: s.Time(answer - 50*ms), At: s.Time(answer)})
	}
	s.At(onset+stallAfter, S.ConnStalled{Server: "o1", Since: s.Time(onset)})
	s.Run(onset + time.Minute)

	at, _, moved := selectionAt(s, "auto", "o2", onset)
	closed := closedOn(s, "o1")
	require(t, s, moved && len(closed) == 1, "moved %v at %v, closed %d", moved, at, len(closed))
	require(t, s, closed[0].ClosedAt-at <= params.ProbeTimeout+100*ms, "o1's connection closed at %v, %v after the move at %v",
		closed[0].ClosedAt, closed[0].ClosedAt-at, at)
}

// stallAfter is the driver's: how long its traffic waits before it reports a silence.
const stallAfter = 5 * sec

// At worst the next scan sees the active stream after two seconds. Even with the watch postponed
// by the last answer, a measured, fast server then has time for both checks within five seconds.
func TestActiveHangChecksEarlyAndStillConfirms(t *testing.T) {
	const onset = 62 * sec
	ordinary := names("o", 3)
	for _, allOrdinary := range []bool{false, true} {
		servers := map[string]sim.Behavior{}
		for _, tag := range ordinary {
			if tag == "o1" || allOrdinary {
				servers[tag] = sim.Phases(sim.Answers(80*ms), sim.Phase{From: onset, Then: sim.Hangs()})
			}
		}
		target := "o2"
		if allOrdinary {
			target = "w1"
		}
		s := newSim(t, auto(ordinary, names("w", 2)), servers)
		openOn(s, "auto", onset-sec, 1)
		s.At(onset-50*ms, S.ConnAnswered{Server: "o1"})
		s.At(onset+2*sec, S.ConnStalled{Server: "o1", Since: s.Time(onset)})
		s.Run(onset + 10*sec)
		at, why, ok := selectionAt(s, "auto", target, onset)
		require(t, s, ok && why == S.ReasonFailover && at-onset <= 4500*ms,
			"failover to %s at +%v", target, at-onset)
		require(t, s, checkingAt(s, onset) == onset+3*sec && at-checkingAt(s, onset) >= params.ConfirmTimeoutMin,
			"selection changed before the confirming check")
		require(t, s, len(s.Selections("auto")) == 1, "extra switches: %v", s.Selections("auto"))
		closed := closedOn(s, "o1")
		require(t, s, len(closed) == 1 && closed[0].ClosedAt == at+params.ProbeTimeout, "missing full confirmation")
	}
}

// An answer to what was sent before the network changed, or while there is none, is from the old network: the server
// stays untested. One to what was sent after the change is a result (#222).
func TestAnswerFromBeforeTheNetworkIsStale(t *testing.T) {
	const change = time.Minute
	servers := map[string]sim.Behavior{}
	for _, tag := range []string{"o1", "o2", "o3", "w1"} {
		servers[tag] = sim.Phases(sim.Answers(100*ms), sim.Phase{From: change, Then: sim.Hangs()})
	}
	s := newSim(t, auto(names("o", 3), []string{"w1"}), servers)
	s.At(change, S.NetworkChanged{})
	s.At(change+200*ms, S.ConnAnswered{Server: "o1", Sent: s.Time(change - sec), At: s.Time(change + 100*ms)})
	s.Do(change+200*ms, func() {
		require(t, s, serverNow(s, "o1").State == S.Untested, "o1 %s after an answer from before the change", serverNow(s, "o1").State)
	})
	s.At(change+300*ms, S.NetworkLost{})
	s.At(change+400*ms, S.ConnAnswered{Server: "o1", Sent: s.Time(change + 350*ms)})
	s.Do(change+400*ms, func() {
		require(t, s, serverNow(s, "o1").State == S.Untested, "o1 %s after an answer without a network", serverNow(s, "o1").State)
	})
	s.At(change+500*ms, S.NetworkBack{})
	s.At(change+700*ms, S.ConnAnswered{Server: "o1", Sent: s.Time(change + 600*ms)})
	s.Do(change+700*ms, func() {
		require(t, s, serverNow(s, "o1").State == S.Working, "o1 %s after an answer in the new network", serverNow(s, "o1").State)
	})
	s.Run(change + 2*sec)
}

// The client asks to check again while nobody answers (the GUI does after 1, 2, 4… minutes of NoAnswer), with 30
// servers and the copy for whitelists: the request starts a round, within the cap, instead of starting every server
// over. The cap holds through the outage, and when the network comes back nothing moves and nothing closes.
func TestRecheckWhileNobodyAnswersKeepsTheCap(t *testing.T) {
	const down = time.Minute
	for _, back := range []time.Duration{20*time.Minute + 3*sec, 20*time.Minute + 41*sec, 21*time.Minute + 17*sec} {
		ordinary, whitelist := names("o", 30), names("w", 2)
		servers := map[string]sim.Behavior{}
		for _, tag := range append(append([]string{}, ordinary...), whitelist...) {
			servers[tag] = sim.Phases(sim.Answers(100*ms), sim.Phase{From: down, Then: sim.Hangs()},
				sim.Phase{From: back, Then: sim.Answers(100 * ms)})
		}
		cfg := S.Config{Policies: []S.PolicyConfig{
			{Tag: "auto", Tiers: [][]string{ordinary, whitelist}},
			{Tag: "copy", Tiers: [][]string{whitelist, ordinary}},
		}}
		s := newSim(t, cfg, servers)
		for _, at := range []time.Duration{4, 5, 7, 11, 19} {
			s.At(at*time.Minute, S.Recheck{})
		}
		// The traffic through the selected server is reported silent every few seconds, as on the stand: a sure failure
		// is not checked again for it.
		for at := down + 5*sec; at < back; at += 5 * sec {
			s.At(at, S.ConnStalled{Server: "o1", Since: s.Time(down - sec)})
		}
		for at := back + 2*sec; at < back+time.Minute; at += 2 * sec {
			s.Do(at, func() { s.Open("auto"); s.Open("copy") })
		}
		s.Run(back + 3*time.Minute)

		starts := probesOfAll(s)
		for from := down + 3*time.Minute; from+time.Minute <= back; from += 5 * sec {
			n := 0
			for _, at := range starts {
				if at >= from && at < from+time.Minute {
					n++
				}
			}
			require(t, s, n <= params.SilentChecksPerMinute, "back at %v: %d checks in the minute from %v", back, n, from)
		}
		// The silent traffic does not spend the cap on the selected server: the rounds check the others.
		o1, all := 0, 0
		for _, at := range starts {
			if at >= down+3*time.Minute && at < back {
				all++
			}
		}
		for _, at := range probesOf(s, "o1") {
			if at >= down+3*time.Minute && at < back {
				o1++
			}
		}
		require(t, s, 4*o1 <= all, "back at %v: o1 checked %d times of %d in the outage", back, o1, all)
		for _, tag := range []string{"auto", "copy"} {
			require(t, s, len(s.Selections(tag)) == 0, "back at %v: %s moved: %v", back, tag, s.Selections(tag))
		}
		for _, c := range s.Closed() {
			require(t, s, c.Opened < down, "back at %v: a connection opened at %v through %s closed", back, c.Opened, c.Server)
		}
	}
}

// A healthy selected server on a lossy path answers two checks in a row too late (the live s7: 1.0 s and 1.5 s
// missed while the others answered). The selection may leave it, but its connections stay: a missed short deadline
// may be a lost packet, and its next check, with the whole ProbeTimeout, answers.
func TestLateAnswersCloseNothing(t *testing.T) {
	for onset := 2 * time.Minute; onset < 2*time.Minute+params.WatchInterval; onset += 250 * ms {
		s := newSim(t, auto(names("o", 3), []string{"w1"}), map[string]sim.Behavior{
			"o1": lateFrom(80*ms, onset, onset+3*time.Second, func(time.Duration) time.Duration { return 1700 * ms }),
			"o2": sim.Answers(90 * ms),
			"o3": sim.Answers(120 * ms),
		})
		openOn(s, "auto", onset-time.Second, 3)
		s.Run(onset + time.Minute)

		require(t, s, len(closedOn(s, "o1")) == 0, "onset %v: connections of o1 closed", onset)
	}
}

// The same late server carries an upload longer than the stall threshold (the server answers only at its end): the
// driver reports the silent traffic while the server is down. That only checks it now, with the whole ProbeTimeout:
// it answers, and its connections stay.
func TestStalledUploadOnALateServerClosesNothing(t *testing.T) {
	for onset := 2 * time.Minute; onset < 2*time.Minute+params.WatchInterval; onset += 250 * ms {
		s := newSim(t, auto(names("o", 3), []string{"w1"}), map[string]sim.Behavior{
			"o1": lateFrom(80*ms, onset, onset+3*time.Second, func(time.Duration) time.Duration { return 1700 * ms }),
			"o2": sim.Answers(90 * ms),
			"o3": sim.Answers(120 * ms),
		})
		openOn(s, "auto", onset-time.Second, 3)
		// Reported while o1 is down: after its second missed check (at most a watch interval and two deadlines after
		// the onset), before its retry.
		stall := onset + params.WatchInterval + params.ProbeTimeoutMin + params.ConfirmTimeoutMin + 100*ms
		s.SetDownload("o1", sim.Answers(3*sec))
		s.At(stall, S.ConnStalled{Server: "o1", Since: s.Time(onset - time.Second)})
		s.Run(onset + time.Minute)

		require(t, s, len(closedOn(s, "o1")) == 0, "onset %v: connections of o1 closed", onset)
	}
}
