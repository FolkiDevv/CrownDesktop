package selector_test

import (
	"testing"
	"time"

	S "ThroneCore/crown/selector"
	"ThroneCore/crown/selector/sim"
)

// Two five-second silences ten seconds apart, as on Android. The HTTP checks
// and even a request in between answer. The faster server would normally win.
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
	s.Run(70 * sec)
	require(t, s, len(s.Selections("auto")) == 1 && !existing.Closed, "switched back or closed an unrelated connection")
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
		s.At(55*sec, S.ConnStalled{Server: "o1", Since: s.Time(50 * sec)})
		s.Run(time.Minute)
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
