package selector

import "time"

// Keep separate histories for TCP and UDP. The driver reports at most once
// per five seconds per protocol. Count two full waits or three reports
// (including early ones under load) in a rolling 30-second window.
type stallHistory struct {
	previous, last, full time.Time
	avoidAt              time.Time
}

func (h *stallHistory) repeated(now, since time.Time) bool {
	const window = 30 * time.Second
	if since.Before(h.last) || !now.After(since) {
		return false // the same wait again, or overlapping requests
	}
	repeated := !h.previous.IsZero() && now.Sub(h.previous) <= window
	h.previous, h.last = h.last, now
	if now.Sub(since) >= 5*time.Second {
		repeated = repeated || (!h.full.IsZero() && now.Sub(h.full) <= window)
		h.full = now
	}
	if repeated {
		*h = stallHistory{last: now, avoidAt: now}
	}
	return repeated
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
	if s.tcpStalls.repeated(m.now, since) {
		for _, p := range m.policies {
			// A search already in progress owns its wave and its replies.
			if p.selected == s && p.ep == nil {
				p.ep = newEpisode(m.now)
				p.ep.stalls = true
			}
		}
	}
}

func (p *policy) avoiding(s *server) bool {
	at := s.tcpStalls.avoidAt
	return !at.IsZero() && p.m.now.Sub(at) < p.m.p.Settle
}
