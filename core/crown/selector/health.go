package selector

import "time"

// ServerState is the health of one server (ADR 0013, «Сервер»). One record per server is shared by every policy over
// that server.
type ServerState uint8

const (
	// Untested: no result in this network yet. The latency from before only orders the servers.
	Untested ServerState = iota
	// Working: the last result was good.
	Working
	// Doubtful: one bad result after a good one; a check again runs. The selection never moves to such a server, and
	// its connections are left alone.
	Doubtful
	// Down: the failure is confirmed. It is checked again after a pause that grows with every bad result.
	Down
	// Recovering: it answers again. It carries traffic when nothing better works, but wins neither the return to a
	// higher tier nor the move to a faster server.
	Recovering
)

var serverStateNames = [...]string{"untested", "working", "doubtful", "down", "recovering"}

func (s ServerState) String() string {
	if int(s) < len(serverStateNames) {
		return serverStateNames[s]
	}
	return "unknown"
}

// UDP is what the UDP check of a server found («UDP работает»). It is forgotten when the network changes and when a
// failed server answers again.
type UDP uint8

const (
	UDPUnknown UDP = iota
	UDPWorks
	UDPBroken
)

func (u UDP) String() string {
	switch u {
	case UDPWorks:
		return "works"
	case UDPBroken:
		return "broken"
	default:
		return "unknown"
	}
}

// server is the health of one server.
type server struct {
	tag   string
	index int // the order of the config, the last tie-break
	state ServerState
	// latency is the smoothed latency of the good checks; zero when unknown. Until the first check of this network
	// (measured) it is the one from before, which only orders the servers.
	latency  time.Duration
	measured bool
	// given: Config.Latencies has it, so it was measured just before the start.
	given bool
	// took is how long its good checks take in this network, smoothed; zero before the first one. It sets the
	// deadline of its checks (Machine.deadline).
	took time.Duration
	// pace is its usual pace: took, except that one answer slower than ProbeTimeoutFactor times it does not move it,
	// two in a row do (lagging: the last one did not). So when the whole network grows slower, its next answer at the
	// new pace is not quick either. slowedAt is when two slow answers in a row moved it: the network grew slower.
	pace     time.Duration
	lagging  bool
	slowedAt time.Time
	// lastQuick is when a check of it last answered within ProbeTimeoutFactor times its pace: the proof that the
	// network answers as usual. slow: its short check timed out with no such proof from another server, so its next
	// check gets the whole ProbeTimeout.
	lastQuick time.Time
	slow      bool
	udp       UDP
	// changedAt is when the state last changed, or a failed server last counted a bad result: a bad result that started
	// before it says nothing new (a burst of failed dials from one moment is one result).
	changedAt time.Time
	// lastGood and lastBad are the times of the last good and bad results in this network; lastTraffic of the last
	// answer of a connection.
	lastGood, lastBad, lastTraffic time.Time
	// failedAt is the first bad result of the failure in progress (Doubtful, Down, Recovering); zero while it works. A
	// bad result of a recovering server starts a new failure.
	// sureAt is the last bad result that neither a lost packet nor a stall of the whole path explains: a refusal
	// (result.sure), or a miss another server proved.
	failedAt, sureAt time.Time
	// missedAt is the start of the last attempt of the failure in progress that ran out of its whole time (result.missed);
	// proofAt is the start of the first check of another server that answered and started in this failure. The miss is
	// sure once proofAt is not after it: another server answered a check sent no later, in the same state of the path.
	// Without that the whole path may have stalled, and what was sent into the stall is resent too late, while what is
	// sent after it answers (#219).
	missedAt, proofAt time.Time
	// streak is the good results in a row.
	streak int
	// failedHere: it failed since the device came to this network and has not recovered. A Recheck keeps it
	// (Machine.recall), and frozeHere: its traffic stalled again and again since then.
	failedHere, frozeHere bool
	// pause is the pause before the next check of a failed server; retryAt is when it is due.
	pause   time.Duration
	retryAt time.Time
	// probe is the check in flight; lastProbe is when the last check started.
	probe     *probe
	lastProbe time.Time
	// stalled: a connection went silent, so the server is to be checked now.
	stalled bool
	// silentSince is when its traffic went silent (ConnStalled), with no good result since: a server whose traffic put
	// off its watch fails only after the silence was reported, and the silence still counts then (Machine.record).
	silentSince time.Time
	// A small check can keep succeeding while real requests repeatedly time out.
	tcpStalls, udpStalls stallHistory
	suspicion            suspicion
	// The UDP check: udpCheck is when the one in flight started (zero for none), udpAt when the last one started,
	// udpGood when the last one that found the UDP working started. udpWanted: a UDP flow went silent, so the UDP is to
	// be checked now.
	udpCheck, udpAt, udpGood time.Time
	udpWanted                bool
	// watchUDP: at least one policy uses this server for UDP or is waiting for its selected server's UDP to recover.
	watchUDP bool
	// udpStallAt is when a UDP flow through it last went silent: the proof that UDP flows are in use.
	udpStallAt time.Time
	// before is the health before the first bad result since beforeAt: what NetworkLost restores when that result came
	// within Params.LossWindow of it.
	before   *failure
	beforeAt time.Time
	// penalty is what its stalls in this network are worth, and stallsHere: it stalled here lately (Machine.weigh).
	// traits are numbers for Config.Traits.
	penalty    time.Duration
	stallsHere bool
	traits     []int
}

// failure is the part of the health a bad result changes.
type failure struct {
	state             ServerState
	changedAt         time.Time
	lastBad, failedAt time.Time
	sureAt            time.Time
	missedAt, proofAt time.Time
	streak            int
	pause             time.Duration
	retryAt           time.Time
}

// remember keeps the health before a bad result at now, unless it keeps one from within window already.
func (s *server) remember(now time.Time, window time.Duration) {
	if s.before != nil && now.Sub(s.beforeAt) <= window {
		return
	}
	s.before = &failure{s.state, s.changedAt, s.lastBad, s.failedAt, s.sureAt, s.missedAt, s.proofAt, s.streak, s.pause,
		s.retryAt}
	s.beforeAt = now
}

// takeBack restores the health from before the bad results of the last window and reports whether it did.
func (s *server) takeBack(now time.Time, window time.Duration) bool {
	f := s.before
	s.before = nil
	if f == nil || now.Sub(s.beforeAt) > window {
		return false
	}
	s.state, s.changedAt, s.lastBad, s.failedAt, s.sureAt = f.state, f.changedAt, f.lastBad, f.failedAt, f.sureAt
	s.missedAt, s.proofAt = f.missedAt, f.proofAt
	s.streak, s.pause, s.retryAt = f.streak, f.pause, f.retryAt
	return true
}

// result is one outcome for a server: a check, a dial, or a connection.
type result struct {
	good    bool
	latency time.Duration // of a good check; zero for traffic
	took    time.Duration // how long a good check took, from its start to its result; zero for traffic
	started time.Time
	// sure: a failure no lost packet explains: a refusal (a check that failed before its deadline, a refused dial). A
	// missed short deadline may be a lost SYN on a healthy server.
	sure bool
	// missed: the attempt ran out of its whole time (a check that missed the whole ProbeTimeout, a dial that timed out).
	// It is sure only with a proof from another server (server.missedAt): the whole path may have stalled.
	missed bool
}

// record applies r at now and returns the state before. It is the transition table of «Сервер» in ADR 0013.
func (s *server) record(p *Params, now time.Time, r result) (from ServerState) {
	from = s.state
	s.slow = false
	if r.good {
		s.lastGood = now
		s.streak++
		s.stalled = false
		s.silentSince = time.Time{}
		s.before = nil
		if r.took > 0 {
			s.took = smooth(s.took, r.took)
			quick := s.pace > 0 && r.took <= time.Duration(p.ProbeTimeoutFactor)*s.pace
			if quick {
				s.lastQuick = now
			}
			if quick || s.pace == 0 || s.lagging {
				if !quick && s.lagging {
					s.slowedAt = now
				}
				s.pace, s.lagging = smooth(s.pace, r.took), false
			} else {
				s.lagging = true
			}
		}
		if r.latency > 0 {
			if !s.measured {
				s.latency, s.measured = r.latency, true
			} else {
				s.latency = (3*s.latency + r.latency) / 4
			}
		}
		switch s.state {
		case Untested, Doubtful:
			s.works(now)
		case Down:
			s.to(Recovering, now)
			// What the UDP check found before the failure is stale: the server is checked again as the server for UDP.
			s.udp = UDPUnknown
		case Recovering:
			if s.streak >= p.RecoverChecks && !now.Before(s.lastBad.Add(p.Settle)) {
				s.works(now)
			}
		}
		return from
	}
	if r.started.Before(s.changedAt) {
		return from
	}
	s.lastBad = now
	s.streak = 0
	if s.state == Untested || s.state == Working || s.state == Recovering {
		// A new failure (a recovering server answered again, so it is one too): what proved the last one says nothing
		// about it.
		s.failedAt = now
		s.missedAt, s.proofAt = time.Time{}, time.Time{}
	}
	switch {
	case r.sure:
		s.sureAt = now
	case r.missed && !r.started.Before(s.failedAt):
		s.missedAt = later(s.missedAt, r.started)
		s.prove(now)
	}
	switch s.state {
	case Untested:
		s.fail(p, now, p.RetryPause)
	case Working:
		s.to(Doubtful, now)
	case Doubtful:
		s.fail(p, now, p.RetryPause)
	case Down, Recovering:
		s.fail(p, now, min(2*s.pause, p.RetryPauseMax))
	}
	return from
}

func (s *server) to(state ServerState, now time.Time) {
	s.state = state
	s.changedAt = now
}

func (s *server) works(now time.Time) {
	s.to(Working, now)
	s.failedAt, s.missedAt, s.proofAt = time.Time{}, time.Time{}, time.Time{}
	s.pause = 0
	s.retryAt = time.Time{}
}

// answered: another server answered a check that started at started. Within a failure of s, the first such check is
// its proof (proofAt).
func (s *server) answered(started, now time.Time) {
	if s.failedAt.IsZero() || started.Before(s.failedAt) || (!s.proofAt.IsZero() && !started.Before(s.proofAt)) {
		return
	}
	s.proofAt = started
	s.prove(now)
}

// prove makes the last miss of the failure sure when another server answered a check that started in the failure and
// no later than that miss.
func (s *server) prove(now time.Time) {
	if !s.missedAt.IsZero() && !s.proofAt.IsZero() && !s.proofAt.After(s.missedAt) {
		s.sureAt = now
	}
}

func (s *server) fail(p *Params, now time.Time, pause time.Duration) {
	s.to(Down, now)
	s.stalled = false // a failed server waits for its pause
	s.pause = max(pause, p.RetryPause)
	s.retryAt = now.Add(s.pause)
}

// smooth adds d to the smoothed duration avg; the first one sets it.
func smooth(avg, d time.Duration) time.Duration {
	if avg == 0 {
		return d
	}
	return (3*avg + d) / 4
}

// reset forgets this network: a change of the physical network, or a wake from sleep.
func (s *server) reset(now time.Time) {
	*s = server{tag: s.tag, index: s.index, failedHere: s.failedHere, frozeHere: s.frozeHere, latency: s.latency, given: s.given, penalty: s.penalty, stallsHere: s.stallsHere, traits: s.traits, changedAt: now}
}

// steady reports whether s works, with p.RecoverChecks good results in a row and no bad one for p.Settle.
func (s *server) steady(p *Params, now time.Time) bool {
	return s.state == Working && s.streak >= p.RecoverChecks &&
		(s.lastBad.IsZero() || !now.Before(s.lastBad.Add(p.Settle)))
}

// retryDue reports whether a failed server may be checked again.
func (s *server) retryDue(now time.Time) bool {
	return s.state != Down || !now.Before(s.retryAt)
}
