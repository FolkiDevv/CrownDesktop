package selector

import "time"

// Keep separate histories for TCP and UDP. The driver reports at most once
// per five seconds per protocol. Count two full waits or three reports
// (including early ones under load) in a rolling 60-second window.
type stallHistory struct {
	previous, last, full time.Time
	lastSince            time.Time
	lastFull             bool
	avoidAt              time.Time
	evictions            int
}

func (h *stallHistory) repeated(now, since time.Time) bool {
	const window = 60 * time.Second
	const fullWait = 5 * time.Second
	// The driver keeps its reports five seconds apart by its own clock, read a moment before this one. A report dropped
	// for a millisecond may have been the last: a connection is reported once, and an application may open no other.
	const slack = 100 * time.Millisecond
	if !now.After(since) || since.Before(h.avoidAt) {
		return false // zero-length wait, or stale wait from before the last eviction
	}
	full := now.Sub(since) >= fullWait
	if !h.lastSince.IsZero() {
		if since.Equal(h.lastSince) {
			// An early active-stall report (<5s) can upgrade once to a full wait
			// without double-counting the same silence.
			if h.lastFull || !full {
				return false
			}
			h.last, h.lastFull = now, true
			repeated := !h.full.IsZero() && now.Sub(h.full) <= window
			h.full = now
			if repeated {
				h.evict(now)
			}
			return repeated
		}
		if since.Before(h.last) && now.Sub(h.last) < fullWait-slack {
			return false // out-of-order or overlapping requests within one stall interval
		}
	}
	repeated := !h.previous.IsZero() && now.Sub(h.previous) <= window
	h.previous, h.last, h.lastSince, h.lastFull = h.last, now, since, full
	if full {
		repeated = repeated || (!h.full.IsZero() && now.Sub(h.full) <= window)
		h.full = now
	}
	if repeated {
		h.evict(now)
	}
	return repeated
}

func (h *stallHistory) evict(now time.Time) {
	*h = stallHistory{
		avoidAt:   now,
		evictions: h.evictions + 1,
	}
}

// avoidFor backs off repeated evictions on the same server within one network:
// base, 2*base, 4*base, 8*base, capped at 15*base.
func (h *stallHistory) avoidFor(base time.Duration) time.Duration {
	if h.evictions <= 0 {
		return 0
	}
	shift := min(h.evictions-1, 4)
	return min(base<<shift, 15*base)
}

func (m *Machine) trafficStalled(s *server, since time.Time, udp bool) {
	if udp {
		if s.udp != UDPBroken && s.udpStalls.repeated(m.now, since) {
			// Give the moved flows a chance. A DNS reply already in flight
			// cannot undo this decision. The periodic UDP check can.
			s.udpAt, s.udpWanted = m.now, false
			m.udpBroken(s)
		}
		return
	}
	m.stallsToo(s)
	if s.tcpStalls.repeated(m.now, since) {
		s.frozeHere = true
		freshWindow := max(2*m.p.WatchInterval, m.p.WatchInterval+m.p.ProbeTimeout)
		for _, p := range m.policies {
			if _, member := p.tierOf[s]; !member {
				continue
			}
			if p.selected == s {
				// A search already in progress owns its wave and its replies.
				if p.ep == nil {
					p.ep = newEpisode(m.now)
					p.ep.stalls = true
					p.ep.deep = true
				}
				continue
			}
			// Connections left on an abandoned server that stalls repeatedly while
			// the selected server is healthy must close so apps reconnect on the
			// working server instead of hanging for minutes.
			switch sel := p.selected; {
			case sel.state != Working:
			case !sel.lastGood.Before(since) || !m.now.After(sel.lastGood.Add(freshWindow)):
				m.emit(CloseConns{Policy: p.tag, Server: s.tag, TCPOnly: true})
			default:
				// It took the selection a moment ago and is checked soon: they wait for its answer (flushFrozen).
				if p.frozen == nil {
					p.frozen = map[*server]time.Time{}
				}
				p.frozen[s] = m.now
			}
		}
	}
}

// flushFrozen closes the TCP connections left on the servers whose traffic froze (trafficStalled) once the selected
// server has answered since: until then the network may be at fault. A server selected again keeps them.
func (p *policy) flushFrozen() {
	if len(p.frozen) == 0 {
		return
	}
	delete(p.frozen, p.selected)
	for _, s := range p.members {
		if at, waits := p.frozen[s]; waits && p.selected.lastGood.After(at) {
			delete(p.frozen, s)
			p.m.emit(CloseConns{Policy: p.tag, Server: s.tag, TCPOnly: true})
		}
	}
}

func (p *policy) avoiding(s *server) bool {
	at := s.tcpStalls.avoidAt
	return !at.IsZero() && p.m.now.Sub(at) < s.tcpStalls.avoidFor(p.m.p.Settle)
}

func (p *policy) avoidRank(s *server) int {
	if p.avoiding(s) {
		return 1
	}
	return 0
}
