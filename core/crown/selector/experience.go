package selector

import (
	"cmp"
	"slices"
	"time"
)

// Experience is what is remembered of this network from other times in it (package experience, ADR 0014): what a check
// cannot tell. What it knows never replaces a check: a server is still Untested in a network it is known in, and only
// its results move its state. The driver says which network it is in before it passes NetworkChanged, Woke, Placed or Returned.
type Experience interface {
	// Pick are the servers policy last worked with here, one server under all its tags; none when that is not known.
	Pick(policy string, now time.Time) []string
	// Picked: policy works with server now.
	Picked(policy, server string, now time.Time)
	// Penalty is the latency the stalls of server here are worth, added to its own where servers are compared.
	Penalty(server string, now time.Time) time.Duration
	// Stalls reports whether server let the traffic stall here lately, even the once that Penalty forgives.
	Stalls(server string, now time.Time) bool
	// Carried: server carried the traffic for d without a stall, until now.
	Carried(server string, now time.Time, d time.Duration)
	// Stalled: server let the traffic stall while it answered its checks, and leaving it helped (Machine.evicted).
	Stalled(server string, now time.Time)
}

const (
	// learnEvery is how often the experience hears of the selected servers; learnStep is the most one step counts: the
	// machine wants a Tick every WatchInterval while a server works, so a longer one is a sleep.
	learnEvery = 10 * time.Second
	learnStep  = 15 * time.Second
	// inUse: a server whose traffic was answered within it carries the traffic.
	inUse = time.Minute
	// weighEvery is how often the penalties are taken again: the records fade.
	weighEvery = time.Minute
	// blameAfter is how long another server has to carry the traffic that left a server for its stalls, before the stalls
	// are the server's: the network itself may freeze whatever server is in use.
	blameAfter = time.Minute
	// helpWithin is how soon after the traffic left a server another one has to answer it: the applications open their
	// connections again at once.
	helpWithin = 3 * time.Second
	// unlikeSize is how many servers unlike the failed ones a wave checks besides its own (policy.unlike).
	unlikeSize = 2
	// placedWithin is how soon after an arrival a better name of the network still changes the start.
	placedWithin = 10 * time.Second
	// guessFor is how long the server the memory gave has to prove itself against the one it was taken instead of, and
	// guessTolerance how much faster that one must be: Params.Tolerance protects a choice made here, and this one was made
	// at another time, perhaps because nothing else worked then.
	guessFor, guessTolerance = 10 * time.Minute, 50 * time.Millisecond
)

// learn tells the experience of the selected servers.
func (m *Machine) learn() {
	d := m.now.Sub(m.learnedAt)
	if m.experience == nil || d < learnEvery {
		return
	}
	m.learnedAt = m.now
	if m.down {
		return
	}
	var carried []*server
	for _, p := range m.policies {
		s := p.selected
		if s.state != Working {
			continue
		}
		m.experience.Picked(p.tag, s.tag, m.now)
		if !s.lastTraffic.IsZero() && m.now.Sub(s.lastTraffic) <= inUse && !slices.Contains(carried, s) {
			carried = append(carried, s)
			m.experience.Carried(s.tag, m.now, min(d, learnStep))
		}
	}
}

// departure: the traffic of policy left server for its stalls at at. helper is the server that answered it after that; one
// that took it only until a better one of the same search answered, as a server for whitelists often does, gives way to
// that one.
type departure struct {
	policy *policy
	server *server
	at     time.Time
	helper *server
}

// evicted: the traffic of p leaves s for its stalls now. Whether they were its own shows on the server that takes it: it
// answers at once (helps), and the same one still does blameAfter later (blame). When the traffic stalls there too
// (stallsToo), or moves on, or the network is lost or left first, it was not the server, or nobody can tell.
func (m *Machine) evicted(p *policy, s *server) {
	m.departures = slices.DeleteFunc(m.departures, func(d departure) bool { return d.policy == p })
	if m.experience != nil && !m.freezing() && s.state != Doubtful && s.state != Down {
		m.departures = append(m.departures, departure{policy: p, server: s, at: m.now})
	}
}

// acquit: s is not blamed for the stalls it was left for. A server whose checks fail too is not one that only the
// traffic can tell: the checks see it the next time as well.
func (m *Machine) acquit(s *server) {
	m.departures = slices.DeleteFunc(m.departures, func(d departure) bool { return d.server == s })
}

// former: server made way for the one the memory gave at at. Several follow each other when one network gets several
// names, or the device is in one network after another.
type former struct {
	server *server
	at     time.Time
}

// age is how long ago that was by the clock that went further: the monotonic one of some systems stands still in sleep,
// and the other may be set back.
func (f former) age(now time.Time) time.Duration {
	return max(now.Sub(f.at), now.Round(0).Sub(f.at.Round(0)))
}

// freezing: the network itself froze the traffic within blameAfter.
func (m *Machine) freezing() bool {
	return !m.frozeAt.IsZero() && m.now.Sub(m.frozeAt) <= blameAfter
}

// helps: s answered at at what was sent to it at sent. A first answer long after a departure says nothing: the network
// may have frozen and come back.
func (m *Machine) helps(s *server, sent, at time.Time) {
	first := func(d departure) bool { return d.helper != s && d.policy.selected == s && !sent.Before(d.at) }
	m.departures = slices.DeleteFunc(m.departures, func(d departure) bool { return first(d) && at.Sub(d.at) > helpWithin })
	for i, d := range m.departures {
		if first(d) {
			m.departures[i].helper = s
		}
	}
}

// stallsToo: the traffic of s stalls. Soon after it left another server for the same, it is the network that freezes:
// neither that server is blamed, nor those the traffic leaves until blameAfter passes without a stall.
func (m *Machine) stallsToo(s *server) {
	if !m.selectedByAny(s) {
		return
	}
	before := len(m.departures)
	m.departures = slices.DeleteFunc(m.departures, func(d departure) bool { return d.server != s && m.now.Sub(d.at) <= blameAfter })
	if len(m.departures) < before || m.freezing() {
		m.frozeAt = m.now
	}
}

// blame tells the experience of the servers whose stalls were their own (evicted).
func (m *Machine) blame() {
	if m.down {
		return
	}
	m.departures = slices.DeleteFunc(m.departures, func(d departure) bool {
		switch {
		case d.helper == nil:
			return false
		case d.policy.selected != d.helper:
			return m.now.Sub(d.at) > helpWithin // it proved nothing
		case d.helper.lastTraffic.Before(d.at.Add(blameAfter)):
			return false
		}
		m.experience.Stalled(d.server.tag, m.now)
		m.weighedAt = time.Time{}
		return true
	})
}

// forgive forgets the departures: the network explains them.
func (m *Machine) forgive() { m.departures, m.frozeAt = nil, time.Time{} }

// weigh reads the records of the servers again when it is time. They order the waves, so not during a search.
func (m *Machine) weigh() {
	if m.experience == nil || (!m.weighedAt.IsZero() && m.now.Sub(m.weighedAt) < weighEvery) || m.searching() {
		return
	}
	m.weighedAt = m.now
	for _, s := range m.servers {
		s.penalty, s.stallsHere = m.experience.Penalty(s.tag, m.now), m.experience.Stalls(s.tag, m.now)
	}
}

// arrive starts in the network the device is in now with what is known of it. started: the machine starts, so the
// latencies it was given are of this network; after a change they are of the one before.
func (m *Machine) arrive(started bool) {
	if m.experience == nil {
		return
	}
	m.first, m.learnedAt, m.weighedAt, m.arrivedAt = started, m.now, time.Time{}, m.now
	m.weigh()
	for _, p := range m.policies {
		p.forget()
		if s, why := p.known(started, m.experience.Pick(p.tag, m.now)); s != nil {
			p.choose(s, why)
		}
	}
}

// recall: the name of this network came after some servers answered in it already. What is remembered of it waits for
// its time (remind).
func (m *Machine) recall() {
	if m.experience == nil {
		return
	}
	for _, p := range m.policies {
		p.named, p.picks = true, m.experience.Pick(p.tag, m.now)
	}
}

// remind lets the memory that a late name brought speak, once the policies have settled, and reports whether a selection
// moved. While any of them seeks a server, it goes on as if there were no name: neither what is known here, nor the checks
// of it, nor the records of the servers (weigh) change its waves, its winner or the closing of the connections. The memory
// is asked again until its server has answered here: by then the selection, and what is known of both, may be others.
func (m *Machine) remind() (moved bool) {
	for _, p := range m.policies {
		p.due = nil
	}
	if m.experience == nil || m.down || m.searching() {
		return false
	}
	for _, p := range m.policies {
		if !p.named || p.searching() { // the search of a Silent one
			continue
		}
		m.weigh()
		switch s, why := p.known(m.first, p.picks); {
		case s == nil || !p.claims(s):
			p.forget()
		case !p.proven(s):
			p.due = s // plan checks it
		default:
			p.forget()
			moved = p.take(s, why) || moved
		}
	}
	return moved
}

// forget drops the name that waits.
func (p *policy) forget() { p.named, p.picks, p.due = false, nil, nil }

// claims: s is still a guess. One that has failed here meanwhile is none, not even when it has just answered again: it has
// to recover first. Nor is one the traffic has left for its stalls.
func (p *policy) claims(s *server) bool {
	return !s.failedHere && !s.frozeHere && !p.avoiding(s) && (s.state == Untested || s.state == Working)
}

// take gives the selection to s, unless s would lose it at once, to the one that has it or to one faster by the whole
// tolerance, and reports whether it did.
func (p *policy) take(s *server, why Reason) bool {
	sel, formers := p.selected, p.formers
	p.selected, p.formers = s, []former{{sel, p.m.now}}
	next, _ := p.better()
	p.selected, p.formers = sel, formers
	if next == nil {
		p.choose(s, why)
	}
	return next == nil
}

// searching: a server is sought instead of the selection, which fails its checks or lets the traffic stall, or in the
// tier that goes first now; or checks of that search are still in flight, and may bring a better one.
func (p *policy) searching() bool {
	if p.selected.state == Doubtful || p.selected.state == Down {
		return true
	}
	return p.ep != nil && (!p.ep.failover || p.outstanding() > 0)
}

// searching: a policy seeks a server. One that is Silent may stay so for hours, and the others do not wait for it.
func (m *Machine) searching() bool {
	return slices.ContainsFunc(m.policies, func(p *policy) bool { return p.state != Silent && p.searching() })
}

// proven: s works, and has answered since the last failover, since the network came back, and since another tier goes
// first.
func (p *policy) proven(s *server) bool {
	return s.state == Working && s.lastGood.After(p.failoverAt) && s.lastGood.After(p.m.upAt) && !s.lastGood.Before(p.preferredAt)
}

// known is the server to start with instead of the selection, and why: the one of picks, which the policy last worked with
// here (ReasonKnown), or, when the selection was measured just before the start, a better one only if the selection has a record
// of stalls (ReasonSteadier). A selection that failed just before the start gives way to the best one measured (ReasonBetter).
// nil keeps the selection. A pick of a tier behind the one of the selection waits for the
// checks: the tiers are the owner's word. Of two servers with one name it is not known which one it was: the selection
// stays when it may be it, and otherwise none is taken. Nor is one that did not answer just before the start.
func (p *policy) known(started bool, picks []string) (*server, Reason) {
	m, sel := p.m, p.selected
	if started && sel.given {
		if sel.penalty == 0 {
			return nil, ""
		}
		// The best by the score, whether it has answered here already or not.
		return p.best(p.members, func(s *server) bool {
			return p.rank(s) == p.rank(sel) && s.latency > 0 && score(s) < score(sel) && p.claims(s) && !slices.Contains(m.failedLast, s)
		}, func(a, b *server) int { return cmp.Compare(score(a), score(b)) }), ReasonSteadier
	}
	if started && sel.latency == 0 && slices.Contains(m.failedLast, sel) {
		if s := p.best(p.members, func(s *server) bool { return p.rank(s) == p.rank(sel) && s.latency > 0 && p.claims(s) }, p.order); s != nil {
			return s, ReasonBetter
		}
	}
	var found *server
	for _, tag := range picks {
		s := m.byTag[tag]
		if _, member := p.tierOf[s]; !member {
			continue
		}
		if s == sel || found != nil {
			return nil, ""
		}
		found = s
	}
	if found == nil || p.rank(found) > p.rank(sel) || (started && slices.Contains(m.failedLast, found)) {
		return nil, ""
	}
	return found, ReasonKnown
}

// unlike are the servers a wave of the search checks besides its own: up to unlikeSize of each tier, not tried yet, that
// have the least in common (Config.Traits) with those that did not answer, with wave, and with each other. What fails
// together is alike: when a provider blocks a protocol or an address block, the best servers by latency are often all of
// that kind, and the search down the ranking tries it to the end. They only add to the search: the wave stays what it
// is without them, does not wait for them, and takes their slots when it needs them. So while the slots are enough for
// the waves, every server is checked in the wave it would be without them, or in an earlier one (search_never_behind,
// Estimate.lean).
func (p *policy) unlike(wave []*server) []*server {
	m, ep := p.m, p.ep
	if m.traits == 0 || ep.upgrade || ep.stalls {
		return nil // nothing failed
	}
	seen := make([]int, m.traits)
	add := func(s *server) {
		for _, t := range s.traits {
			seen[t]++
		}
	}
	add(p.selected)
	for s := range ep.tried {
		add(s)
	}
	for _, s := range wave {
		add(s)
	}
	var list []*server
	for _, tier := range p.ordered() {
		left := unlikeSize
		for _, s := range ep.extras {
			if slices.Contains(tier, s) {
				left--
			}
		}
		for range left {
			var found *server
			least := 0
			for _, s := range tier {
				if s == p.selected || ep.tried[s] != nil || s.probe != nil || s.state == Doubtful || s.state == Down ||
					slices.Contains(wave, s) || slices.Contains(list, s) {
					continue
				}
				alike := 0
				for _, t := range s.traits {
					alike += seen[t]
				}
				if found == nil || alike < least {
					found, least = s, alike
				}
			}
			if found == nil {
				break
			}
			add(found)
			list = append(list, found)
		}
	}
	return list
}
