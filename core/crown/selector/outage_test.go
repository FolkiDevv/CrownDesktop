package selector_test

import (
	"testing"
	"time"

	S "ThroneCore/crown/selector"
	"ThroneCore/crown/selector/sim"
)

// The path to every server and to the check host stalls for a few seconds (#219). Checks that start after it answer at
// once; what is sent into it is answered late or never, as TCP resends it.

// pathStall: every server answers after its latency, except the checks that start within [from, to), or within their
// latency before from. Lost: those stay silent, their packets resent too late. Otherwise they answer when the stall
// ends, after their latency: a check whose deadline is past by then fails.
func pathStall(latencies map[string]time.Duration, from, to time.Duration, lost bool) map[string]sim.Behavior {
	servers := map[string]sim.Behavior{}
	for tag, latency := range latencies {
		late := sim.Hangs()
		if !lost {
			late = func(at time.Duration) sim.Reply { return sim.Reply{OK: true, Latency: to - at + latency} }
		}
		servers[tag] = sim.Phases(sim.Answers(latency), sim.Phase{From: from - latency, Then: late},
			sim.Phase{From: to, Then: sim.Answers(latency)})
	}
	return servers
}

// stallTraffic is what the driver reports while the path stalls: the traffic through the servers of conns has had no
// answer since from (every 5 s, as the driver does), and the dials through the selected server, one every 250 ms, time
// out after the 5 s connect timeout of sing-box, also after the stall ended. Every other one comes without its start, as
// the router reports the dials of a nested group.
func stallTraffic(s *sim.Sim, conns []string, from, to time.Duration) {
	for at := from + 5*sec; at < to; at += 5 * sec {
		for _, tag := range conns {
			s.At(at, S.ConnStalled{Server: tag, Since: s.Time(from)})
		}
	}
	for start, known := from, true; start < to; start, known = start+250*ms, !known {
		s.Do(start+5*sec, func() {
			e := S.DialFailed{Server: s.M.Selected("auto"), TimedOut: true}
			if known {
				e.Started = s.Time(start)
			}
			s.At(s.Now(), e)
		})
	}
}

// The path stalls for 5, 9 or 15 s, starting anywhere in a watch interval of the selected server, so also while its
// check is in flight. The selected server's checks and dials sent into the stall miss even their whole time, and the
// backups checked after it answer. That proves nothing against the selected server: no other server answered a check
// started no later than the missed one. The selection may leave it; no connection closes, neither on it nor on a backup
// that carries some (the whitelist server of s5). Before #219 the connections of the selected server closed 6-16 s
// after the onset, those of the whitelist server up to a minute later. With 30 ordinary servers the search outlasts the
// stall, and the timed-out dials of the selected server would confirm its failure by themselves.
func TestPathStallClosesNothing(t *testing.T) {
	for _, ordinary := range []int{3, 30} {
		latencies := map[string]time.Duration{"w1": 100 * ms, "w2": 110 * ms}
		for i, tag := range names("o", ordinary) {
			latencies[tag] = time.Duration(80+5*i) * ms
		}
		pathStallClosesNothing(t, ordinary, latencies)
	}
}

func pathStallClosesNothing(t *testing.T, ordinary int, latencies map[string]time.Duration) {
	for _, lost := range []bool{true, false} {
		for _, stall := range []time.Duration{5 * sec, 9 * sec, 15 * sec} {
			for onset := 2 * time.Minute; onset < 2*time.Minute+params.WatchInterval; onset += 250 * ms {
				s := newSim(t, auto(names("o", ordinary), names("w", 2)), pathStall(latencies, onset, onset+stall, lost))
				for tag := range latencies { // the downloads of the stall freeze too, and none after it
					s.SetDownload(tag, sim.Phases(sim.Answers(300*ms), sim.Phase{From: onset - 300*ms, Then: sim.Hangs()},
						sim.Phase{From: onset + stall, Then: sim.Answers(300 * ms)}))
				}
				openOn(s, "auto", onset-10*sec, 2)
				s.Do(onset-10*sec, func() { s.OpenOn("auto", "w1") })
				stallTraffic(s, []string{"o1", "w1"}, onset, onset+stall)
				s.Run(onset + 3*time.Minute)

				for _, c := range s.Closed() {
					require(t, s, false, "%d ordinary, lost %v, stall %v at %v: a connection on %s closed at %v",
						ordinary, lost, stall, onset, c.Server, c.ClosedAt)
				}
			}
		}
	}
}

// The control (scenario 1): the selected server hangs for good while the others answer. Its connections close as soon
// as before #219, with the driver's stall reports and without: once its check with the whole ProbeTimeout misses, since
// the backups answered checks that started at its doubt, before that check. The limits are the latest closes before
// #219 over the same onsets (13.5 s and 15.75 s after the onset).
func TestHungServerStillClosesItsConnections(t *testing.T) {
	for _, stalls := range []bool{true, false} {
		limit := 15750 * ms
		if stalls {
			limit = 13500 * ms
		}
		for onset := 2 * time.Minute; onset < 2*time.Minute+params.WatchInterval; onset += 250 * ms {
			s := newSim(t, auto(names("o", 3), names("w", 2)), map[string]sim.Behavior{
				"o1": sim.Phases(sim.Answers(80*ms), sim.Phase{From: onset, Then: sim.Hangs()}),
				"o2": sim.Answers(90 * ms),
				"o3": sim.Answers(120 * ms),
			})
			openOn(s, "auto", onset-10*sec, 2)
			if stalls {
				for at := onset + 5*sec; at < onset+time.Minute; at += 5 * sec {
					s.At(at, S.ConnStalled{Server: "o1", Since: s.Time(onset)})
				}
			}
			s.Run(onset + time.Minute)

			closed := closedOn(s, "o1")
			require(t, s, len(closed) == 2, "stalls %v, onset %v: %d of 2 connections of o1 closed", stalls, onset,
				len(closed))
			for _, c := range closed {
				require(t, s, c.ClosedAt-onset <= limit, "stalls %v, onset %v: closed after %v, want within %v", stalls,
					onset, c.ClosedAt-onset, limit)
			}
		}
	}
}

// A server that failed for good, then answers again (recovering) and carries connections, meets a stall of the whole
// path. Its check with the whole ProbeTimeout misses in it. The proof of its first failure says nothing about this one:
// its new connections stay.
func TestRecoveringServerKeepsItsConnectionsInAStall(t *testing.T) {
	const hang, back, stall = 2 * time.Minute, 2*time.Minute + 30*sec, 2*time.Minute + 50*sec
	for onset := stall; onset < stall+params.RecoverInterval; onset += 250 * ms {
		servers := pathStall(map[string]time.Duration{"o2": 90 * ms, "o3": 120 * ms}, onset, onset+9*sec, true)
		// o1 comes back slower than the others: after the stall the selected o2 answers before o1 does.
		servers["o1"] = sim.Phases(sim.Answers(80*ms), sim.Phase{From: hang, Then: sim.Hangs()},
			sim.Phase{From: back, Then: pathStall(map[string]time.Duration{"o1": 300 * ms}, onset, onset+9*sec, true)["o1"]})
		s := newSim(t, auto(names("o", 3), nil), servers)
		openOn(s, "auto", hang-10*sec, 2)
		s.Do(back+5*sec, func() { s.OpenOn("auto", "o1") })
		s.Run(onset + 2*time.Minute)

		require(t, s, serverNow(s, "o1").State != S.Down, "onset %v: o1 is down at the end", onset)
		for _, c := range closedOn(s, "o1") {
			require(t, s, c.Opened < hang, "onset %v: a connection opened on o1 at %v, after its first failure, closed at %v",
				onset, c.Opened, c.ClosedAt)
		}
	}
}
