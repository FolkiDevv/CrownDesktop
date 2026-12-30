package selector

import "time"

const fullWait = 5 * time.Second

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
	return repeated
}

// suspicious reports whether a silence of TCP connections is worth a download check (Machine.suspect): one full wait, or
// three reports of a server that lets requests wait under load.
func (h *stallHistory) suspicious(now, since time.Time) bool {
	if now.Sub(since) >= fullWait {
		return !since.Before(h.avoidAt)
	}
	return h.repeated(now, since)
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

func (m *Machine) trafficStalled(s *server, since time.Time, e ConnStalled) {
	if e.UDP {
		if s.udp != UDPBroken && s.udpStalls.repeated(m.now, since) {
			// Give the moved flows a chance. A DNS reply already in flight
			// cannot undo this decision. The periodic UDP check can.
			s.udpStalls.evict(m.now)
			s.udpAt, s.udpWanted = m.now, false
			m.udpBroken(s)
		}
		return
	}
	s.suspicion.silence(m.now, e.Brought)
	if s.tcpStalls.suspicious(m.now, since) {
		m.suspect(s, e.Host, e.Policy, false)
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
