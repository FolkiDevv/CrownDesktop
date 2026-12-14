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
	// failedAt is the first bad result of the failure in progress (Doubtful, Down, Recovering); zero while it works.
	// sureAt is the last bad result that no lost packet explains (result.sure).
	failedAt, sureAt time.Time
	// streak is the good results in a row.
	streak int
	// pause is the pause before the next check of a failed server; retryAt is when it is due.
	pause   time.Duration
	retryAt time.Time
	// probe is the check in flight; lastProbe is when the last check started.
	probe     *probe
	lastProbe time.Time
	// stalled: a connection went silent, so the server is to be checked now.
	stalled bool
	// The UDP check: udpCheck is when the one in flight started (zero for none), udpAt when the last one started,
	// udpGood when the last one that found the UDP working started. udpWanted: a UDP flow went silent, so the UDP is to
	// be checked now.
	udpCheck, udpAt, udpGood time.Time
	udpWanted                bool
	// udpStallAt is when a UDP flow through it last went silent: the proof that UDP flows are in use.
	udpStallAt time.Time
	// before is the health before the first bad result since beforeAt: what NetworkLost restores when that result came
	// within Params.LossWindow of it.
	before   *failure
	beforeAt time.Time
}

// failure is the part of the health a bad result changes.
type failure struct {
	state             ServerState
	changedAt         time.Time
	lastBad, failedAt time.Time
	sureAt            time.Time
	streak            int
	pause             time.Duration
	retryAt           time.Time
}

// remember keeps the health before a bad result at now, unless it keeps one from within window already.
func (s *server) remember(now time.Time, window time.Duration) {
	if s.before != nil && now.Sub(s.beforeAt) <= window {
		return
	}
	s.before = &failure{s.state, s.changedAt, s.lastBad, s.failedAt, s.sureAt, s.streak, s.pause, s.retryAt}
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
	s.streak, s.pause, s.retryAt = f.streak, f.pause, f.retryAt
	return true
}

// result is one outcome for a server: a check, a dial, or a connection.
type result struct {
	good    bool
	latency time.Duration // of a good check; zero for traffic
	took    time.Duration // how long a good check took, from its start to its result; zero for traffic
	started time.Time
	// sure: a failure no lost packet explains: a refusal, a check that missed the whole ProbeTimeout, a failed dial. A
	// missed short deadline may be a lost SYN on a healthy server.
	sure bool
}

// record applies r at now and returns the state before. It is the transition table of «Сервер» in ADR 0013.
func (s *server) record(p *Params, now time.Time, r result) (from ServerState) {
	from = s.state
	s.slow = false
	if r.good {
		s.lastGood = now
		s.streak++
		s.stalled = false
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
	if r.sure {
		s.sureAt = now
	}
	s.streak = 0
	switch s.state {
	case Untested:
		s.failedAt = now
		s.fail(p, now, p.RetryPause)
	case Working:
		s.failedAt = now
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
	s.failedAt = time.Time{}
	s.pause = 0
	s.retryAt = time.Time{}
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
	latency, tag, index := s.latency, s.tag, s.index
	*s = server{tag: tag, index: index, latency: latency, changedAt: now}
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
