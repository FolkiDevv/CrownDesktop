package selector_test

import (
	"testing"
	"time"

	S "ThroneCore/crown/selector"
	"ThroneCore/crown/selector/sim"
)

// Two five-second silences ten seconds apart, as on Android. The HTTP checks
// and even a request in between answer. The faster server would normally win,
// and existing connections on the evicted server close so HTTP/2 apps reconnect.
func TestTrafficStallsDespiteGoodChecks(t *testing.T) {
	s := newSim(t, auto(names("o", 2), nil), map[string]sim.Behavior{
		"o1": sim.Answers(50 * ms), "o2": sim.Answers(250 * ms),
	})
	var existing *sim.Conn
	s.Do(sec, func() { existing = s.Open("auto") })
	s.At(10*sec, S.ConnStalled{Server: "o1", Since: s.Time(5 * sec)})
	s.At(13*sec, S.ConnAnswered{Server: "o1"})
	s.At(20*sec, S.ConnStalled{Server: "o1", Since: s.Time(15 * sec)})
	s.Run(20*sec + 100*ms)
	require(t, s, s.M.Selected("auto") == "o1", "moved without a fresh answer")
	s.Run(21 * sec)
	require(t, s, s.Open("auto").Server == "o2", "new traffic still uses o1")
	require(t, s, existing.Closed, "stalling server kept old connections open after eviction")
	// Long past Settle: faster probe latency must not pull traffic back onto a server that stalled in this network.
	s.Run(5 * time.Minute)
	require(t, s, len(s.Selections("auto")) == 1 && s.M.Selected("auto") == "o2", "switched back to stalled server")
	require(t, s, serverNow(s, "o1").LastBad.IsZero(), "stalls counted as failed checks")
}

// QUIC can stall repeatedly while the small DNS checks work. Only UDP moves.
func TestRepeatedUDPStallsDespiteDNSAnswers(t *testing.T) {
	s := newSim(t, auto(names("o", 2), nil), nil)
	var flow *sim.Conn
	s.Do(sec, func() { flow = s.OpenUDP("auto") })
	for _, at := range []time.Duration{10 * sec, 17 * sec, 25 * sec} {
		s.At(at, S.ConnStalled{Server: "o1", UDP: true, Since: s.Time(at - sec)})
	}
	s.Run(24 * sec)
	require(t, s, len(flow.Moves) == 0, "moved on two short waits")
	s.Run(26 * sec)
	require(t, s, flow.Server == "o2" && s.M.ForUDP("auto") == "o2", "UDP still on o1")
	require(t, s, s.M.Selected("auto") == "o1", "UDP stalls moved TCP")
	s.Run(90 * sec)
	require(t, s, s.M.ForUDP("auto") == "o1" && len(flow.Moves) == 1, "no recovery or moved the old flow back")
}

func TestTrafficStallsNeedFreshBackup(t *testing.T) {
	s := newSim(t, auto(names("o", 2), nil), map[string]sim.Behavior{
		"o2": sim.Phases(sim.Answers(50*ms), sim.Phase{From: 5 * sec, Then: sim.Hangs()}),
	})
	for _, at := range []time.Duration{10 * sec, 20 * sec, 30 * sec} {
		s.At(at, S.ConnStalled{Server: "o1", Since: s.Time(at - 5*sec)})
	}
	s.Run(time.Minute)
	require(t, s, len(s.Selections("auto")) == 0, "switched to a stale backup")
}

func TestIndependentTrafficStallsOnly(t *testing.T) {
	for _, ev := range []S.Event{
		S.NetworkChanged{}, S.Woke{}, S.NetworkLost{},
	} {
		s := newSim(t, auto(names("o", 2), nil), nil)
		s.At(10*sec, S.ConnStalled{Server: "o1", Since: s.Time(5 * sec)})
		s.At(12*sec, ev)
		s.At(13*sec, S.NetworkBack{})
		s.At(16*sec, S.ConnStalled{Server: "o1", Since: s.Time(11 * sec)})
		s.At(22*sec, S.ConnStalled{Server: "o1", Since: s.Time(17 * sec)})
		s.At(27*sec, S.ConnStalled{Server: "o1", Since: s.Time(17 * sec)})
		s.At(33*sec, S.ConnStalled{Server: "o1", UDP: true, Since: s.Time(28 * sec)})
		s.At(85*sec, S.ConnStalled{Server: "o1", Since: s.Time(80 * sec)})
		s.Run(90 * sec)
		require(t, s, len(s.Selections("auto")) == 0 && s.M.ForUDP("auto") == "o1", "combined unrelated stalls after %T", ev)
	}
}

func TestLateDNSAnswerCannotUndoTrafficMove(t *testing.T) {
	s := newSim(t, auto(names("o", 2), nil), nil)
	s.SetUDP("o1", sim.Answers(2*sec))
	s.At(52*sec, S.ConnStalled{Server: "o1", Since: s.Time(51 * sec), UDP: true})
	s.At(57*sec, S.ConnStalled{Server: "o1", Since: s.Time(56 * sec), UDP: true})
	s.At(62*sec, S.ConnStalled{Server: "o1", Since: s.Time(61 * sec), UDP: true})
	s.At(63*sec, S.UDPChecked{Server: "o1", Works: true, Started: s.Time(62 * sec)})
	s.Run(64 * sec)
	require(t, s, s.M.ForUDP("auto") == "o2", "late DNS reply reversed the move")
}

// The reports of three connections that froze one after another, as a Mac sent them: the last one, 5 s after the one
// before it, came 1.5 ms early by the clock of the machine. No other report follows it while no new connection opens.
func TestStallReportsATickEarly(t *testing.T) {
	for _, c := range []struct {
		last time.Duration
		want string
	}{{29867100 * time.Microsecond, "o2"}, {27 * sec, "o1"}} { // the second overlaps the wait before it
		s := newSim(t, auto(names("o", 2), nil), nil)
		for _, r := range [][2]time.Duration{{11 * sec, 13868500 * time.Microsecond}, {17 * sec, 19866100 * time.Microsecond},
			{17 * sec, 24868600 * time.Microsecond}, {21800 * ms, c.last}} {
			s.At(r[1], S.ConnStalled{Server: "o1", Since: s.Time(r[0])})
		}
		s.Run(40 * sec)
		require(t, s, s.M.Selected("auto") == c.want, "the last report at %v: not on %s", c.last, c.want)
	}
}

func TestStallWaveHonorsTier(t *testing.T) {
	s := newSim(t, auto(names("o", 2), []string{"w1"}), map[string]sim.Behavior{
		"o1": sim.Answers(50 * ms), "o2": sim.Answers(250 * ms), "w1": sim.Answers(100 * ms),
	})
	for _, at := range []time.Duration{10 * sec, 20 * sec} {
		s.At(at, S.ConnStalled{Server: "o1", Since: s.Time(at - 5*sec)})
	}
	s.Run(21 * sec)
	require(t, s, s.M.Selected("auto") == "o2", "missed preferred backup in same wave")
}

func TestStallWaveLooksPastStalledBackups(t *testing.T) {
	s := newSim(t, auto(names("o", 5), nil), nil)
	for i, tag := range names("o", 4) {
		for _, offset := range []time.Duration{6 * sec, 12 * sec} {
			at := time.Duration(i)*13*sec + offset
			s.At(at, S.ConnStalled{Server: tag, Since: s.Time(at - 5*sec)})
		}
	}
	s.Run(53 * sec)
	require(t, s, s.M.Selected("auto") == "o5", "stalled servers consumed the backup wave")
}

func TestStallsPreservePreferredTierSearch(t *testing.T) {
	s := newSim(t, auto(names("o", 2), []string{"w1"}), map[string]sim.Behavior{"w1": sim.Answers(500 * ms)})
	s.At(10*sec, S.ConnStalled{Server: "o1", Since: s.Time(5 * sec)})
	s.At(15*sec-ms, S.PreferTier{Policy: "auto", Tier: 1})
	s.At(15*sec, S.ConnStalled{Server: "o1", Since: s.Time(10 * sec)})
	s.Run(16 * sec)
	require(t, s, s.M.Selected("auto") == "w1" && len(s.Selections("auto")) == 1, "lost in-flight preferred tier check")
}

func TestHardFailureCanReturnToStalledServer(t *testing.T) {
	s := newSim(t, auto(names("o", 2), nil), map[string]sim.Behavior{
		"o2": sim.Phases(sim.Answers(50*ms), sim.Phase{From: 17 * sec, Then: sim.Refuses()}),
	})
	for _, at := range []time.Duration{10 * sec, 15 * sec} {
		s.At(at, S.ConnStalled{Server: "o1", Since: s.Time(at - 5*sec)})
	}
	s.Run(16 * sec)
	require(t, s, s.M.Selected("auto") == "o2", "consecutive waits sharing a boundary did not count")
	s.Run(25 * sec)
	require(t, s, s.M.Selected("auto") == "o1" && s.M.ForUDP("auto") == "o1", "hold blocked real failover")
}

func TestStallsIgnoreOutOfOrderReports(t *testing.T) {
	s := newSim(t, auto(names("o", 2), nil), nil)
	for _, since := range []time.Duration{5 * sec, 4 * sec, 10 * sec} {
		s.At(10*sec, S.ConnStalled{Server: "o1", Since: s.Time(since)})
	}
	s.At(11*sec, S.ConnStalled{Server: "o1", Since: s.Time(3 * sec)})
	s.Run(12 * sec)
	require(t, s, len(s.Selections("auto")) == 0, "counted duplicate or reordered reports")
}

// Repeated stall evictions back off exponentially so tier failback does not thrash every minute.
func TestStallEvictionsBackOffOnFailback(t *testing.T) {
	s := newSim(t, auto([]string{"o1"}, []string{"w1"}), nil)
	for _, at := range []time.Duration{10 * sec, 20 * sec} {
		s.At(at, S.ConnStalled{Server: "o1", Since: s.Time(at - 5*sec)})
	}
	s.Run(21 * sec)
	require(t, s, s.M.Selected("auto") == "w1", "did not leave o1 on first eviction")
	s.Run(75 * sec)
	require(t, s, s.M.Selected("auto") == "w1", "returned to o1 before first Settle")
	s.Run(90 * sec)
	require(t, s, s.M.Selected("auto") == "o1", "tier failback never retried o1 after first Settle")

	// Second eviction on o1 backs off to 2*Settle (120s).
	for _, at := range []time.Duration{96 * sec, 105 * sec} {
		s.At(at, S.ConnStalled{Server: "o1", Since: s.Time(at - 5*sec)})
	}
	s.Run(106 * sec)
	require(t, s, s.M.Selected("auto") == "w1", "did not leave o1 on second eviction")
	s.Run(190 * sec)
	require(t, s, s.M.Selected("auto") == "w1", "returned to o1 after only one Settle on second eviction")
	s.Run(240 * sec)
	require(t, s, s.M.Selected("auto") == "o1", "never retried o1 after backed-off hold")
}

// When the first wave of stall-search backups all fail, the search continues to later waves.
func TestStallSearchAdvancesToSecondWave(t *testing.T) {
	hang := sim.Phases(sim.Answers(50*ms), sim.Phase{From: 5 * sec, Then: sim.Refuses()})
	s := newSim(t, auto(names("o", 5), nil), map[string]sim.Behavior{
		"o1": sim.Answers(50 * ms),
		"o2": hang,
		"o3": hang,
		"o4": hang,
		"o5": sim.Answers(200 * ms),
	})
	for _, at := range []time.Duration{10 * sec, 20 * sec} {
		s.At(at, S.ConnStalled{Server: "o1", Since: s.Time(at - 5*sec)})
	}
	s.Run(25 * sec)
	require(t, s, s.M.Selected("auto") == "o5", "stall search stopped after wave 1: selected %s", s.M.Selected("auto"))
}

// When the selected server loses UDP, ForUDP skips a recently evicted stalling server when a clean server exists.
func TestUDPSelectionSkipsStalledServerWhenCleanExists(t *testing.T) {
	s := newSim(t, auto(names("o", 3), nil), map[string]sim.Behavior{
		"o1": sim.Answers(50 * ms), "o2": sim.Answers(150 * ms), "o3": sim.Answers(250 * ms),
	})
	s.SetUDP("o2", sim.Refuses())
	for _, at := range []time.Duration{10 * sec, 20 * sec} {
		s.At(at, S.ConnStalled{Server: "o1", Since: s.Time(at - 5*sec)})
	}
	s.Run(25 * sec)
	require(t, s, s.M.Selected("auto") == "o2", "selected %s", s.M.Selected("auto"))
	require(t, s, s.M.ForUDP("auto") == "o3", "UDP bounced back to stalled o1: %s", s.M.ForUDP("auto"))
}

// An early active-stall report (<5s) upgrades to a full 5s wait instead of being discarded,
// and an overlapping connection still silent 5s after the previous report counts as continued silence.
func TestEarlyActiveStallUpgradeAndContinuedSilence(t *testing.T) {
	t.Run("early upgrade then second wait", func(t *testing.T) {
		s := newSim(t, auto(names("o", 2), nil), nil)
		s.At(10*sec, S.ConnStalled{Server: "o1", Since: s.Time(9 * sec)}) // 1s early
		s.At(15*sec, S.ConnStalled{Server: "o1", Since: s.Time(9 * sec)}) // upgraded to 6s full (same wait)
		s.Run(16 * sec)
		require(t, s, s.M.Selected("auto") == "o1", "single upgraded wait switched early")
		s.At(21*sec, S.ConnStalled{Server: "o1", Since: s.Time(16 * sec)}) // 2nd full 5s wait
		s.Run(22 * sec)
		require(t, s, s.M.Selected("auto") == "o2", "upgraded full wait was discarded")
	})
	t.Run("parallel connection still silent after cooldown", func(t *testing.T) {
		s := newSim(t, auto(names("o", 2), nil), nil)
		s.At(10*sec, S.ConnStalled{Server: "o1", Since: s.Time(5 * sec)}) // conn1 5s wait
		s.At(16*sec, S.ConnStalled{Server: "o1", Since: s.Time(6 * sec)}) // conn2 10s wait, started 1s after conn1
		s.Run(17 * sec)
		require(t, s, s.M.Selected("auto") == "o2", "10s continued silence on second connection was discarded")
	})
	t.Run("stalls 31s apart still trigger within 60s window", func(t *testing.T) {
		s := newSim(t, auto(names("o", 2), nil), nil)
		s.At(10*sec, S.ConnStalled{Server: "o1", Since: s.Time(5 * sec)})
		s.At(41*sec, S.ConnStalled{Server: "o1", Since: s.Time(36 * sec)})
		s.Run(42 * sec)
		require(t, s, s.M.Selected("auto") == "o2", "31s-spaced stalls missed eviction window")
	})
	t.Run("older flow full wait after newer early active stall", func(t *testing.T) {
		s := newSim(t, auto(names("o", 2), nil), nil)
		s.At(10*sec, S.ConnStalled{Server: "o1", UDP: true, Since: s.Time(9 * sec)})  // newer active flow (1s)
		s.At(15*sec, S.ConnStalled{Server: "o1", UDP: true, Since: s.Time(6 * sec)})  // older flow hits full wait (9s)
		s.At(21*sec, S.ConnStalled{Server: "o1", UDP: true, Since: s.Time(16 * sec)}) // second full wait (5s)
		s.Run(22 * sec)
		require(t, s, s.M.ForUDP("auto") == "o2", "older flow full wait after newer early stall was dropped")
	})
}

// Repeated QUIC-only UDP stalls (while DNS:53 keeps passing) back off the periodic re-enable check.
func TestRepeatedUDPStallsBackOffRecheck(t *testing.T) {
	s := newSim(t, auto(names("o", 2), nil), nil)
	for _, at := range []time.Duration{10 * sec, 17 * sec, 25 * sec} {
		s.At(at, S.ConnStalled{Server: "o1", UDP: true, Since: s.Time(at - sec)})
	}
	s.Run(26 * sec)
	require(t, s, s.M.ForUDP("auto") == "o2", "first UDP eviction failed")
	// 1st eviction recovers after 1*UDPInterval (60s -> 85s).
	s.Run(90 * sec)
	require(t, s, s.M.ForUDP("auto") == "o1", "first UDP eviction did not recover")
	// 2nd eviction at 110s backs off to 2*UDPInterval (120s -> 230s).
	for _, at := range []time.Duration{96 * sec, 103 * sec, 110 * sec} {
		s.At(at, S.ConnStalled{Server: "o1", UDP: true, Since: s.Time(at - sec)})
	}
	s.Run(111 * sec)
	require(t, s, s.M.ForUDP("auto") == "o2", "second UDP eviction failed")
	s.Run(190 * sec)
	require(t, s, s.M.ForUDP("auto") == "o2", "re-enabled broken QUIC server after only one UDPInterval")
	s.Run(240 * sec)
	require(t, s, s.M.ForUDP("auto") == "o1", "never retried after backed-off UDP interval")
}

// Zombie connections left on a non-selected server close once that server stalls repeatedly while the selected one works.
func TestNonSelectedStallingServerClosesZombieConnections(t *testing.T) {
	s := newSim(t, auto(names("o", 2), nil), map[string]sim.Behavior{
		"o1": sim.Answers(250 * ms),
		"o2": sim.Phases(sim.Hangs(), sim.Phase{From: 5 * sec, Then: sim.Answers(50 * ms)}),
	})
	var zombie *sim.Conn
	s.Do(sec, func() { zombie = s.Open("auto") })
	// After o2 recovers and settles, ReasonFaster moves new traffic to o2 without closing o1's healthy socket.
	s.Run(90 * sec)
	require(t, s, s.M.Selected("auto") == "o2" && zombie.Server == "o1" && !zombie.Closed,
		"setup failed: sel=%s zombie=%s closed=%v", s.M.Selected("auto"), zombie.Server, zombie.Closed)
	// Now o1's lingering connection stalls repeatedly while o2 works cleanly.
	s.At(100*sec, S.ConnStalled{Server: "o1", Since: s.Time(95 * sec)})
	s.At(110*sec, S.ConnStalled{Server: "o1", Since: s.Time(105 * sec)})
	s.Run(111 * sec)
	require(t, s, zombie.Closed, "zombie connection on non-selected stalling server was never closed")
}
