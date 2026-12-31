package selector

import (
	"cmp"
	"slices"
	"time"
)

// State is the state of one auto-selector (ADR 0013, «Автовыбор»).
type State uint8

const (
	// Start: the selection follows the saved order; the selected server and the backups are checked at once. Also
	// after a change of network or a wake, until the selected server has a result.
	Start State = iota
	// Running («Работа»): the selected server works. It is checked every WatchInterval and the best backup of each tier
	// every SpareInterval, unless they just answered; the others are refreshed in the background.
	Running
	// Checking («Проверка»): the selected server is doubtful. It is checked again and the backups at the same time; the
	// selection holds, for one check at most.
	Checking
	// Searching («Поиск»): the selected server failed and no backup answered since. Waves check the best servers of
	// each tier; the first to answer takes the selection.
	Searching
	// Silent («Никто не отвечает»): the search found no server that answers. The selection stays, the rounds of checks
	// grow rarer, nothing is closed.
	Silent
	// Offline («Сеть недоступна»): the Crown core reports no network. No checks, no bad results.
	Offline
)

var stateNames = [...]string{"start", "running", "checking", "searching", "silent", "offline"}

func (s State) String() string {
	if int(s) < len(stateNames) {
		return stateNames[s]
	}
	return "unknown"
}

// policy is one auto-selector: its tiers, its selection, and what it does with the connections.
type policy struct {
	m       *Machine
	tag     string
	latency bool // ByLatency
	tiers   [][]*server
	tierOf  map[*server]int
	members []*server
	// preferred is the tier that goes first; preferredAt is when it was last set: a return to a higher tier takes only
	// a server that answered after it.
	preferred   int
	preferredAt time.Time
	// After a failover, an answer from before the failure cannot win the selection back.
	// A backup whose check is still in flight can otherwise look steady for two watch intervals.
	failoverAt time.Time
	state      State
	selected   *server
	// udpTarget is the choice for new UDP flows, recomputed once after each event settles.
	udpTarget *server
	// pending are the failed servers whose connections wait to be closed, with the start of their failure. They close
	// once the selected server has answered after that: the network works, the server does not.
	pending map[*server]time.Time
	// frozen are the servers whose traffic froze again after the selection left them, with when: flushFrozen.
	frozen map[*server]time.Time
	// udpPending are the servers whose UDP broke: their UDP flows wait to move to another server. udpRetryAt is when the
	// next round of udpRetry checks may start.
	udpPending map[*server]bool
	udpRetryAt time.Time
	// kick: check the selected server and the backups now (Start, the network is back).
	kick bool
	// watchAt is the next watch round in Running.
	watchAt time.Time
	// ep is the wave in progress: the checks of Checking, Searching, a Silent round, or a change of the preferred tier.
	ep *episode
	// held is the search for a server that lets a download through (episode.stalls) while the selected one is doubtful: the
	// doubt has an episode of its own, and the search goes on after it with what it found.
	held *episode
	// silent: NoAnswer was sent and no server answered since. silentAt is the next round, silentPause the pause after it.
	silent      bool
	silentAt    time.Time
	silentPause time.Duration
	// confirmFrom: in Silent another server answered after the selected one failed, first at this time. The selection
	// waits for a check of its own that started since then.
	confirmFrom time.Time
	// answering says, per tier, whether a server of it worked or recovered at the last look (watchTiers); nil before
	// the first one.
	answering []bool
	// formers made way for what the memory gave (ReasonKnown, ReasonSteadier): a guess, against which each may prove itself.
	formers []former
	// named: a late name came, and picks are the servers the policy last worked with in that network (Machine.recall).
	// due is the server it brings, while that is to answer here first (Machine.remind).
	named bool
	picks []string
	due   *server
	// left is when the search began after which the selection last left a server because its traffic froze in this network,
	// zero for never, and leftFor the host it froze for (episode.host). prove is the server that is to let a download
	// through before the selection moves on to it (trustworthy).
	left    time.Time
	leftFor string
	prove   *server
	site    siteQuestion
}

// episode is one run of waves.
type episode struct {
	// at is where it started: the failure of the selected server, or the change of the preferred tier. A server
	// answered in it when its last good result is not before at.
	at time.Time
	// tried: the servers checked in it, each with its check; a later check of a tried server (a retry after its pause)
	// is not the episode's.
	tried map[*server]*probe
	// waves counts the waves started; waveAt is when the last one started.
	waves  int
	waveAt time.Time
	// deep: the waves go on down the ranking until a server answers (Searching).
	deep bool
	// upgrade: a change of the preferred tier; its waves check the tiers above the selection only.
	upgrade bool
	// failover: the selection moved to a server that answered in it. A server of a higher tier that answers in the same
	// episode then takes the selection, without the hold.
	failover bool
	// cause is why it did: ReasonFailover or ReasonStalls.
	cause Reason
	// stalls: waves to find a server that lets a download through instead of the selected one, which passes its checks and
	// lets none (download.go). host is asked with each (CheckDownload.Host) when it is only that one that does not answer.
	// again: a download through the selected server counts only when it started since (downloadChecked).
	stalls bool
	host   string
	again  time.Time
	// round: a round of Silent; its checks skip the pauses of the failed servers.
	round bool
	// extras are the servers unlike the failed ones checked for the next wave so far: a wave that waits for slots, or for
	// its checks from before the episode, asks for them once.
	extras []*server
}

func newEpisode(at time.Time) *episode { return &episode{at: at, tried: map[*server]*probe{}} }

// start puts the policy in Start: the selection is checked again before it counts.
func (p *policy) start() {
	p.state = Start
	p.ep, p.held = nil, nil
	p.kick = true
	p.watchAt = time.Time{}
	p.left, p.leftFor, p.prove, p.site = time.Time{}, "", nil, siteQuestion{}
}

// changed tells the policy that the state of s changed.
func (p *policy) changed(s *server) {
	if s.state == Down {
		if _, waits := p.pending[s]; !waits {
			if p.pending == nil {
				p.pending = map[*server]time.Time{}
			}
			p.pending[s] = s.failedAt
		}
		return
	}
	delete(p.pending, s)
}

// prefer puts tier first. A server of a tier now above the selection takes it once it answers after the change.
func (p *policy) prefer(tier int) {
	if tier < 0 || tier >= len(p.tiers) || tier == p.preferred {
		return
	}
	p.preferred = tier
	p.preferredAt = p.m.now
	if p.latency || p.rank(p.selected) == 0 || p.m.down {
		return
	}
	if p.state == Running || p.state == Start {
		p.interrupted()
		p.ep = newEpisode(p.m.now)
		p.ep.upgrade = true
	}
}

// evaluate moves the policy by the health of its selection and reports whether its state or selection changed.
func (p *policy) evaluate() bool {
	m := p.m
	before, selected := p.state, p.selected
	if m.down {
		p.state = Offline
		p.confirmFrom = time.Time{}
		return p.state != before
	}
	sel := p.selected
	switch sel.state {
	case Untested:
		p.state = Start
	case Working, Recovering:
		p.answers()
		p.state = Running
		if p.held != nil {
			p.ep, p.held = p.held, nil
		} else if p.ep != nil && !p.ep.failover && !p.ep.upgrade && !p.ep.stalls {
			p.ep = nil
		}
		if s, why := p.better(); s != nil {
			p.choose(s, why)
		}
	case Doubtful:
		p.state = Checking
		if p.ep != nil && p.ep.stalls {
			// Without an answer of another server the whole network may be away, which froze the downloads too.
			if m.quickSince(sel, p.ep.at) {
				p.held = p.ep
			} else {
				p.interrupted()
			}
		}
		if p.ep == nil || p.ep.upgrade || p.ep.failover || p.ep.stalls || p.ep.round || p.ep.at.Before(sel.failedAt) {
			p.ep = newEpisode(sel.failedAt)
		}
	case Down:
		p.interrupted()
		// Back from «Никто не отвечает»: the first answer of another server does not move the selection there and back.
		// The selected server is checked again first (plan), and the selection moves only when that check fails too.
		fresh := p.freshBackup()
		if p.state == Silent {
			if fresh == nil {
				p.confirmFrom = time.Time{}
			} else if p.confirmFrom.IsZero() {
				p.confirmFrom = m.now
			}
			if sel.probe != nil || (fresh != nil && sel.lastProbe.Before(p.confirmFrom)) {
				break
			}
		}
		if s := fresh; s != nil {
			p.answers()
			if p.ep != nil {
				p.ep.failover, p.ep.deep = true, false
			}
			p.choose(s, ReasonFailover)
			p.state = Running
			break
		}
		if p.state == Silent {
			break
		}
		// A search of its own: an episode left from a failover or a round would end with its last check.
		if p.ep == nil || p.ep.upgrade || p.ep.failover || p.ep.stalls || p.ep.round || p.ep.at.Before(sel.failedAt) {
			p.ep = newEpisode(sel.failedAt)
		}
		p.ep.deep = true
		if p.outstanding() == 0 && len(p.wave(false)) == 0 {
			p.state = Silent
			p.ep = nil
			p.silentPause = m.p.SilentPause
			p.silentAt = m.now.Add(p.silentPause)
			if !p.silent {
				p.silent = true
				m.emit(Notify{Policy: p.tag, Kind: NoAnswer})
			}
		} else {
			p.state = Searching
		}
	}
	// Done once its checks are in; in Start it waits for the selected server's first result.
	if ep := p.ep; ep != nil && ep.stalls {
		if p.vain() {
			p.giveUp()
		}
	} else if ep != nil && (ep.failover || ep.upgrade) && ep.waves > 0 && p.outstanding() == 0 && p.state != Start {
		p.ep = nil
	}
	if p.state != Silent {
		p.confirmFrom = time.Time{}
	}
	p.flush()
	p.flushFrozen()
	return p.state != before || p.selected != selected
}

// watchTiers sends TierAnswers for each tier before the preferred one that has a working or recovering server again
// after none of it had one.
func (p *policy) watchTiers() {
	if p.latency {
		return
	}
	now := make([]bool, len(p.tiers))
	for i, tier := range p.tiers {
		now[i] = slices.ContainsFunc(tier, func(s *server) bool { return s.state == Working || s.state == Recovering })
	}
	if p.answering != nil {
		for i := range min(p.preferred, len(now)) {
			switch {
			case now[i] && !p.answering[i]:
				p.m.emit(Notify{Policy: p.tag, Kind: TierAnswers, Tier: i})
			case !now[i] && p.answering[i]:
				p.m.emit(Notify{Policy: p.tag, Kind: TierSilent, Tier: i})
			}
		}
	}
	p.answering = now
}

// answeringBefore are the tiers before the preferred one of which a server worked at the last look.
func (p *policy) answeringBefore() []int {
	var tiers []int
	for i := range min(p.preferred, len(p.answering)) {
		if p.answering[i] {
			tiers = append(tiers, i)
		}
	}
	return tiers
}

// answers sends AnswersAgain after NoAnswer.
func (p *policy) answers() {
	if p.silent {
		p.silent = false
		p.m.emit(Notify{Policy: p.tag, Kind: AnswersAgain})
	}
}

// choose moves the selection to s.
func (p *policy) choose(s *server, why Reason) {
	from := p.selected
	if why == ReasonFailover {
		p.failoverAt = from.failedAt
	} else if why == ReasonStalls {
		p.failoverAt = p.ep.at
		p.left, p.leftFor, p.prove = p.ep.at, p.ep.host, nil
		p.site.answered(p.ep.host)
		p.m.evicted(p, from)
		from.evict(p.m.now)
		if !slices.ContainsFunc(p.m.policies, func(x *policy) bool { return x != p && x.selected == from }) {
			from.suspicion.at = time.Time{} // asked while the search ran, which has the answer
		}
		for x := range p.ep.tried {
			if found, ok := p.verdict(x); ok && found == DownloadFroze {
				x.evict(p.m.now)
			}
		}
		p.ep.stalls, p.ep.failover, p.ep.deep = false, true, false
	}
	var cause Reason
	if ep := p.ep; ep != nil {
		switch why {
		case ReasonFailover, ReasonStalls:
			ep.cause = why
		case ReasonKnown, ReasonSteadier:
			// The memory has its own reasons. It may speak before the episode is over, and what follows is no search either.
			ep.cause = ""
		default:
			cause = ep.cause
		}
	}
	// The one that takes the selection has had its turn: two servers whose latency varies do not take it from each other
	// in turn. Another former one may need longer to prove that it is the best.
	returned := why == ReasonFaster && slices.Contains(p.rivals(), s)
	p.formers = slices.DeleteFunc(p.formers, func(f former) bool { return f.server == s })
	if why == ReasonKnown || why == ReasonSteadier {
		p.formers = append(p.formers, former{from, p.m.now})
	} else if !returned {
		p.formers = nil
	}
	p.selected, p.site.host = s, ""
	if p.m.experience != nil && s.state == Working { // it answered here, and not only the last time
		p.m.experience.Picked(p.tag, s.tag, p.m.now)
	}
	p.m.emit(Select{Policy: p.tag, Server: s.tag, From: from.tag, Reason: why, Cause: cause})
	if why == ReasonStalls {
		// Persistent HTTP/2 and app sockets (e.g. YouTube) stay pinned to the
		// stalling server for minutes unless closed when traffic is evicted.
		p.m.emit(CloseConns{Policy: p.tag, Server: from.tag, TCPOnly: true})
	}
	if p.tierOf[s] != p.tierOf[from] {
		p.m.emit(Notify{Policy: p.tag, Kind: TierChanged, Tier: p.tierOf[s]})
	}
}

// flush closes the connections of the failed servers once the selected server answered after their failure, and the
// failure is sure (server.sureAt): a healthy server on a lossy path that missed two short deadlines keeps its
// connections, and answers its next check with the whole ProbeTimeout.
func (p *policy) flush() {
	sel := p.selected
	if len(p.pending) == 0 || (sel.state != Working && sel.state != Recovering) {
		return
	}
	var closing []*server
	for s, failedAt := range p.pending {
		if s != sel && sel.lastGood.After(failedAt) && !s.sureAt.Before(failedAt) {
			closing = append(closing, s)
		}
	}
	slices.SortFunc(closing, func(a, b *server) int { return a.index - b.index })
	for _, s := range closing {
		delete(p.pending, s)
		p.m.emit(CloseConns{Policy: p.tag, Server: s.tag})
	}
}

// forUDP is the server for the new UDP flows (Machine.ForUDP).
func (p *policy) forUDP() *server {
	sel := p.selected
	if sel.udp != UDPBroken {
		return sel
	}
	if s := p.best(p.members, func(s *server) bool {
		return s.udp != UDPBroken && (s.state == Working || s.state == Recovering)
	}, func(a, b *server) int {
		return cmp.Or(
			cmp.Compare(p.avoidRank(a), p.avoidRank(b)),
			cmp.Compare(a.tcpStalls.evictions, b.tcpStalls.evictions),
			cmp.Compare(udpRank[a.udp], udpRank[b.udp]),
			p.choiceOrder(a, b),
		)
	}); s != nil {
		return s
	}
	return sel
}

var udpRank = [...]int{UDPWorks: 0, UDPUnknown: 1, UDPBroken: 2}

// udpRetry are the servers whose broken UDP is checked again sooner (Params.UDPRecheck): while UDP flows wait to move
// (a UDP flow of a member went silent within UDPInterval, and a server's UDP broke) and every working server's UDP is
// known broken, the WaveSize of them checked longest ago. Without silent UDP flows nothing is checked sooner: a
// subscription without UDP costs one UDP check a minute.
func (p *policy) udpRetry() []*server {
	if len(p.udpPending) == 0 || p.udpTarget.udp != UDPBroken {
		return nil
	}
	now := p.m.now
	if !slices.ContainsFunc(p.members, func(s *server) bool {
		return !s.udpStallAt.IsZero() && now.Sub(s.udpStallAt) < p.m.p.UDPInterval
	}) {
		return nil
	}
	var list []*server
	for _, s := range p.members {
		if s.udp == UDPBroken && (s.state == Working || s.state == Recovering) && s != p.selected {
			list = append(list, s)
		}
	}
	slices.SortFunc(list, func(a, b *server) int { return cmp.Or(a.udpAt.Compare(b.udpAt), p.choiceOrder(a, b)) })
	return list[:min(len(list), p.m.p.WaveSize)]
}

// witness is the server to check together with s, a failed one that may still hold connections of p: its answer proves a
// miss of s (server.missedAt). It is the selected server, or the best working one while a check of that is in flight
// already. nil for the selected server itself: the waves of the search bring the proof.
func (p *policy) witness(s *server) *server {
	if _, member := p.tierOf[s]; !member || s == p.selected {
		return nil
	}
	free := func(x *server) bool { return x != s && x.state == Working && x.probe == nil }
	if free(p.selected) {
		return p.selected
	}
	return p.best(p.members, free, p.choiceOrder)
}

// udpBroke: the UDP of s was found broken. Its UDP flows wait to move to another server (flushUDP).
func (p *policy) udpBroke(s *server) {
	if p.udpPending == nil {
		p.udpPending = map[*server]bool{}
	}
	p.udpPending[s] = true
}

// flushUDP moves the UDP flows of the servers whose UDP is broken, once another server takes the new UDP flows. A server
// whose UDP works again, or was forgotten, keeps its flows.
func (p *policy) flushUDP() {
	if len(p.udpPending) == 0 {
		return
	}
	target := p.udpTarget
	var moving []*server
	for s := range p.udpPending {
		switch {
		case s.udp != UDPBroken:
			delete(p.udpPending, s)
		case target != s && target.udp != UDPBroken:
			moving = append(moving, s)
		}
	}
	slices.SortFunc(moving, func(a, b *server) int { return a.index - b.index })
	for _, s := range moving {
		delete(p.udpPending, s)
		p.m.emit(MoveUDP{Policy: p.tag, Server: s.tag})
	}
}

// freshBackup is the best server that answered after the selected one began to fail: the proof that the network works
// and the selected server does not.
func (p *policy) freshBackup() *server {
	sel := p.selected
	return p.best(p.members, func(s *server) bool {
		return s != sel && (s.state == Working || s.state == Recovering) && s.lastGood.After(sel.failedAt)
	}, p.choiceOrder)
}

// better is a server to move the selection to while the selected one works or recovers.
func (p *policy) better() (*server, Reason) {
	sel := p.selected
	if ep := p.ep; ep != nil && ep.stalls {
		if s := p.relief(); s != nil {
			return s, ReasonStalls
		}
		return nil, ""
	}
	if sel.state == Recovering {
		// To a server that did not fail since the selected one did, and not to a lower tier: when every server comes back
		// at once, the one that finishes recovering first would take the selection for a moment.
		rank := p.rank(sel)
		if s := p.best(p.members, func(s *server) bool {
			return s.state == Working && !p.avoiding(s) && p.rank(s) <= rank && s.lastBad.Before(sel.failedAt) && s.lastGood.After(p.failoverAt)
		}, p.choiceOrder); s != nil {
			return s, ReasonBetter
		}
		return nil, ""
	}
	if sel.state != Working {
		return nil, ""
	}
	return p.trustworthy(p.wish)
}

// wish is a server to move the selection to from a selected one that works, of those that may take it.
func (p *policy) wish(may func(*server) bool) (*server, Reason) {
	m, sel := p.m, p.selected
	rank := p.rank(sel)
	if ep := p.ep; ep != nil && (ep.failover || ep.upgrade) {
		if s := p.best(p.members, func(s *server) bool {
			return may(s) && ep.tried[s] != nil && s.state == Working && !p.avoiding(s) && p.rank(s) < rank &&
				s.lastGood.After(p.failoverAt) && !s.lastGood.Before(ep.at) && s.lastBad.Before(ep.at)
		}, p.order); s != nil {
			return s, ReasonUp
		}
	}
	if s := p.best(p.members, func(s *server) bool { return may(s) && p.rank(s) < rank && p.steady(s) }, p.order); s != nil {
		return s, ReasonFailback
	}
	// Only latencies measured in this network count: the ones from before only order the servers.
	// Never voluntarily switch for probe latency back onto a server that already stalled real traffic in this network.
	if sel.measured {
		if s := p.best(p.members, func(s *server) bool {
			return may(s) && s != sel && p.rank(s) == rank && p.steady(s) && s.measured &&
				s.tcpStalls.evictions == 0 && score(s)+m.p.Tolerance < score(sel) &&
				(p.trusted(s) || s.latency+m.p.Tolerance < sel.latency)
		}, p.order); s != nil {
			if s.latency+m.p.Tolerance < sel.latency {
				return s, ReasonFaster
			}
			return s, ReasonSteadier
		}
		if s := p.best(p.rivals(), func(s *server) bool {
			return may(s) && p.trusted(s) && p.rank(s) <= rank && p.steady(s) && s.measured && s.tcpStalls.evictions == 0 &&
				s.latency+min(guessTolerance, m.p.Tolerance) <= sel.latency && score(s) < score(sel)
		}, p.order); s != nil {
			return s, ReasonFaster
		}
	}
	return nil, ""
}

// rivals are the servers the memory took the selection from, while they may take it back (guessFor), in whatever network
// the device is by then: what they prove, they prove there. Not one that a stall may be why it was left, nor one whose
// traffic froze here since.
func (p *policy) rivals() (rivals []*server) {
	for _, f := range p.formers {
		if s := f.server; f.age(p.m.now) <= guessFor && !s.frozeHere && !s.stallsHere {
			rivals = append(rivals, s)
		}
	}
	return rivals
}

// trusted: s may take the selection for what the memory says, and not for its latency alone: it neither froze nor failed
// here, and has answered since the network came or came back.
func (p *policy) trusted(s *server) bool {
	return !s.frozeHere && !s.failedHere && s.lastGood.After(p.m.upAt)
}

// steady: s works without a bad result for Settle, answered within two watch intervals, and after the last change of
// the preferred tier and the failure that triggered the last failover.
func (p *policy) steady(s *server) bool {
	m := p.m
	return !p.avoiding(s) && s.steady(&m.p, m.now) && s.lastGood.After(p.failoverAt) && !s.lastGood.Before(p.preferredAt) &&
		!m.now.After(s.lastGood.Add(2*m.p.WatchInterval))
}

// outstanding counts the checks of the episode in flight.
func (p *policy) outstanding() int {
	if p.ep == nil {
		return 0
	}
	n := 0
	for s, pr := range p.ep.tried {
		// A doubtful server is checked again at once (its check from before the doubt is cancelled): that check is the
		// episode's too.
		if s.probe != nil && (s.probe == pr || s.state == Doubtful) {
			n++
		}
	}
	return n
}

// waiting counts the checks of the episode in flight that the next wave waits for: not the extra ones (unlike).
func (p *policy) waiting() int {
	n := p.outstanding()
	for s, pr := range p.ep.tried {
		if pr.extra && s.probe != nil && (s.probe == pr || s.state == Doubtful) { // the check again too (outstanding)
			n--
		}
	}
	return n
}

// wave is the next wave of the episode: the best WaveSize servers of each tier not tried yet, the selection and failed
// ones within their pause aside (the pause too, in a Silent round). An upgrade wave takes the tiers
// above the selection only.
func (p *policy) wave(anyPause bool) []*server {
	ep, sel := p.ep, p.selected
	var list []*server
	for i, tier := range p.ordered() {
		if ep != nil && ep.upgrade && i >= p.rank(sel) {
			break
		}
		if ep != nil && ep.stalls {
			// The ones whose last download did not come through go last, the longest ago first: a search has a few waves, and
			// the next one is to get further down.
			slices.SortStableFunc(tier, func(a, b *server) int { return a.suspicion.missed(ep.host).Compare(b.suspicion.missed(ep.host)) })
		}
		taken := 0
		for _, s := range tier {
			if taken == p.m.p.WaveSize {
				break
			}
			if ep != nil && ep.stalls && (p.avoiding(s) || s.state == Doubtful || s.state == Down) {
				continue
			}
			if s == sel || (ep != nil && ep.tried[s] != nil) || (!anyPause && !s.retryDue(p.m.now)) {
				continue
			}
			list = append(list, s)
			taken++
		}
	}
	return list
}

// plan adds the checks the policy wants now and moves its timers.
func (p *policy) plan(wants []want) []want {
	m := p.m
	now := m.now
	add := func(s *server, c class, ep *episode) { wants = append(wants, want{server: s, class: c, episode: ep}) }
	if p.kick {
		p.kick = false
		add(p.selected, urgent, nil)
		for _, s := range p.backups(m.p.WaveSize) {
			add(s, urgent, nil)
		}
		// The servers the memory has just moved the selection from may still hold connections: they do not wait for their
		// turn. There are several when the network got its names one after another.
		for _, f := range p.formers {
			if f.age(now) <= placedWithin {
				add(f.server, urgent, nil)
			}
		}
		p.watchAt = now.Add(m.p.WatchInterval)
	}
	if s := p.due; s != nil && s.probe == nil {
		add(s, urgent, nil)
	}
	switch p.state {
	case Running:
		if !now.Before(p.watchAt) {
			p.watchAt = now.Add(m.p.WatchInterval)
			// The best backup of each tier is watched only every SpareInterval: the first wave of «Проверка» checks it
			// again anyway when the selected server is doubtful.
			watched := append([]*server{p.selected}, p.backups(1)...)
			// Only checks can prove the rivals, and the background ones are too rare for it.
			for _, s := range p.rivals() {
				if s.state != Doubtful && s.retryDue(now) && !slices.Contains(watched, s) {
					watched = append(watched, s)
				}
			}
			for i, s := range watched {
				interval := m.p.WatchInterval
				if i > 0 {
					interval = m.p.SpareInterval
				}
				// Not again when traffic just confirmed it, or a check of it started within the interval (another
				// policy's, or a wave's). The selected server is then due an interval after that, not a round later.
				last := s.lastProbe
				if s.lastTraffic.After(last) {
					last = s.lastTraffic
				}
				if last.IsZero() || now.Sub(last) >= interval {
					add(s, watch, nil)
				} else if i == 0 {
					p.watchAt = last.Add(interval)
				}
			}
		}
	case Silent:
		// The check the selection waits for in evaluate.
		if !p.confirmFrom.IsZero() && p.selected.probe == nil && p.selected.lastProbe.Before(p.confirmFrom) {
			wants = append(wants, want{server: p.selected, class: urgent})
		}
		if !now.Before(p.silentAt) {
			p.ep = newEpisode(p.selected.failedAt)
			p.ep.round = true
			add(p.selected, urgent, p.ep)
			for _, s := range p.wave(true) {
				add(s, urgent, p.ep)
			}
			p.silentPause = min(2*p.silentPause, m.p.SilentPauseMax)
			p.silentAt = now.Add(p.silentPause)
		}
	}
	if ep := p.ep; ep != nil && !ep.round {
		due := ep.waves == 0 || (ep.deep && (p.waiting() == 0 || !now.Before(ep.waveAt.Add(m.p.WaveGap))))
		if ep.stalls && ep.waves > 0 {
			due = due && ep.waves < stallWaves && !p.comparing() && !p.relieved()
		}
		if due {
			if wave := p.wave(false); len(wave) > 0 {
				for _, s := range wave {
					add(s, urgent, ep)
				}
				for _, s := range p.unlike(wave) {
					wants = append(wants, want{server: s, class: urgent, episode: ep, extra: true})
				}
			} else if ep.upgrade && p.outstanding() == 0 {
				p.ep = nil // nothing to check
			}
		}
	}
	return wants
}

// timers reports the times the policy wants a Tick at.
func (p *policy) timers(consider func(time.Time)) {
	switch p.state {
	case Running:
		consider(p.watchAt)
	case Silent:
		consider(p.silentAt)
	}
	if ep := p.ep; ep != nil && ep.deep && ep.waves > 0 {
		consider(ep.waveAt.Add(p.m.p.WaveGap))
	}
}

// backups are the best n servers of each tier besides the selection, failed ones within their pause aside.
func (p *policy) backups(n int) []*server {
	var list []*server
	for _, tier := range p.ordered() {
		taken := 0
		for _, s := range tier {
			if taken == n {
				break
			}
			if s == p.selected || s.state == Doubtful || !s.retryDue(p.m.now) {
				continue
			}
			list = append(list, s)
			taken++
		}
	}
	return list
}

// rank is the place of the tier of s in the order of the policy: 0 is first. ByLatency has one tier.
func (p *policy) rank(s *server) int { return p.tierRank(p.tierOf[s]) }

// tierRank is the place of tier in the order of the policy.
func (p *policy) tierRank(tier int) int {
	if p.latency {
		return 0
	}
	switch {
	case tier == p.preferred:
		return 0
	case tier < p.preferred:
		return tier + 1
	default:
		return tier
	}
}

// ordered are the tiers in the order of the policy, each with its servers best first.
func (p *policy) ordered() [][]*server {
	if p.latency {
		all := slices.Clone(p.members)
		slices.SortStableFunc(all, health)
		return [][]*server{all}
	}
	tiers := make([][]*server, len(p.tiers))
	for i, tier := range p.tiers {
		sorted := slices.Clone(tier)
		slices.SortStableFunc(sorted, health)
		tiers[p.tierRank(i)] = sorted
	}
	return tiers
}

// health orders servers within a tier: working, recovering, untested, doubtful, failed; then fewer real-traffic stall
// evictions in this network; then the lower score, the latency with what the record is worth (an unknown latency last);
// then the order of the config.
func health(a, b *server) int {
	return cmp.Or(
		cmp.Compare(stateRank[a.state], stateRank[b.state]),
		cmp.Compare(a.tcpStalls.evictions, b.tcpStalls.evictions),
		cmp.Compare(score(a), score(b)),
		cmp.Compare(a.index, b.index),
	)
}

var stateRank = [...]int{Working: 0, Recovering: 1, Untested: 2, Doubtful: 3, Down: 4}

// score is what servers of one tier are compared by: the latency and what the record is worth (Experience). An unknown
// latency is last.
func score(s *server) time.Duration {
	if s.latency <= 0 {
		return 1<<63 - 1
	}
	return s.latency + s.penalty
}

// order is the order of the policy: the tier first, then the health within it.
func (p *policy) order(a, b *server) int {
	return cmp.Or(cmp.Compare(p.rank(a), p.rank(b)), health(a, b))
}

// choiceOrder is the order to take a server in when the selection must move: a working server before a recovering one
// whatever their tiers, clean servers before ones currently avoided for stalls, then the order of the policy.
func (p *policy) choiceOrder(a, b *server) int {
	return cmp.Or(
		cmp.Compare(stateRank[a.state], stateRank[b.state]),
		cmp.Compare(p.avoidRank(a), p.avoidRank(b)),
		p.order(a, b),
	)
}

// best is the first server of list by less that passes ok; nil when none does.
func (p *policy) best(list []*server, ok func(*server) bool, less func(a, b *server) int) *server {
	var found *server
	for _, s := range list {
		if ok(s) && (found == nil || less(s, found) < 0) {
			found = s
		}
	}
	return found
}
