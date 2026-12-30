package selector

import (
	"slices"
	"time"
)

// Traffic that goes silent is only a reason to suspect its server: a video that has loaded its next minutes, a long
// poll and an upload are as silent as a frozen server, and the small checks of a server pass while it freezes every
// connection after its first kilobytes. A download tells them apart (CheckDownload). The selection leaves a suspected
// server only when a download through it froze twice and one through another server came through meanwhile: a network
// that freezes everywhere, or a moment without it, moves nothing.

// Download is what a download check found.
type Download uint8

const (
	// DownloadUnknown: no verdict: the source refused, or the check broke off.
	DownloadUnknown Download = iota
	// DownloadCame: the data came through.
	DownloadCame
	// DownloadFroze: the data stopped on the way.
	DownloadFroze
	// DownloadMute: the data came through, but the host asked with it did not answer (CheckDownload.Host).
	DownloadMute
)

func (d Download) String() string {
	switch d {
	case DownloadCame:
		return "came through"
	case DownloadFroze:
		return "froze"
	case DownloadMute:
		return "came through, but the site did not answer"
	default:
		return "unknown"
	}
}

const (
	// downloadPause is the pause before the traffic of a server may ask for another check of it; each check doubles it, up
	// to downloadPauseMax: an application in the background that sends now and then what gets no answer, by design, must
	// not cost a download every time. When the server gave no reason for a check for downloadForget after the pause, it
	// starts over.
	downloadPause, downloadPauseMax = 15 * time.Second, 10 * time.Minute
	downloadForget                  = 5 * time.Minute
	// Someone waits for a server silent downloadBusy times within downloadBusyWithin: the pause is so many times shorter.
	downloadBusy, downloadBusyWithin, downloadBusyFaster = 3, 30 * time.Second, 8
	// Traffic pays for checks: when it brought downloadWorth since the last one, the next may come after downloadPause,
	// after twice that when it brought half as much, and so on down to downloadWorthLeast.
	downloadWorth, downloadWorthLeast = 2 << 20, 512 << 10
	// deadFor is how long a host that no server got an answer from is not asked again in the same network.
	deadFor = time.Hour
	// stallWaves is how many waves look for another server when the traffic of the selected one froze: when none of their
	// servers lets a download through, it is not the server.
	stallWaves = 3
)

// suspicion is what the traffic of a server and its download checks say.
type suspicion struct {
	// at is when its traffic last gave a reason for a check; zero when a check has answered it.
	at time.Time
	// check is the start of the check in flight, zero for none, and asks the host asked with it.
	check time.Time
	asks  string
	// found is the verdict of the last check that ended, foundAt its start, asked the host asked with it.
	found   Download
	foundAt time.Time
	asked   string
	// checked is when the last check ended, pause the longest pause after it (due). silences are the last reports of
	// silence since a download came through, the latest first. busy and brought, the bytes that came since the last check,
	// shorten the pause.
	checked  time.Time
	pause    time.Duration
	silences [downloadBusy]time.Time
	busy     bool
	brought  int64
	// left: an application gave up on a connection that went silent. That says more than a silence, which healthy traffic
	// is full of, so it has a pause of its own: leftPause after leftAt, when the last check for it started. waited: a
	// silence asked too. Both since the last check started.
	left, waited bool
	leftAt       time.Time
	leftPause    time.Duration
}

// silence: the traffic of the server was silent again; it brought so many bytes since the last check.
func (c *suspicion) silence(now time.Time, brought int64) {
	copy(c.silences[1:], c.silences[:])
	c.silences[0] = now
	first := c.silences[downloadBusy-1]
	c.busy = c.busy || (!first.IsZero() && now.Sub(first) <= downloadBusyWithin)
	c.brought = max(c.brought, brought)
}

// paid is the pause the traffic since the last check pays for; ok is false when it brought too little for that.
func (c *suspicion) paid() (pause time.Duration, ok bool) {
	if c.brought < downloadWorthLeast {
		return 0, false
	}
	return max(time.Duration(int64(downloadPause)*downloadWorth/c.brought), downloadPause), true
}

// due is when the traffic may ask for the next check.
func (c *suspicion) due() time.Time {
	if c.checked.IsZero() {
		return time.Time{}
	}
	soonest := c.checked.Add(downloadPause)
	left := later(c.leftAt.Add(c.leftPause), soonest)
	if c.left && !c.waited {
		return left
	}
	pause := c.pause
	if c.busy {
		pause /= downloadBusyFaster
	}
	if paid, ok := c.paid(); ok {
		pause = min(pause, paid)
	}
	due := later(c.checked.Add(pause), soonest)
	if c.left && left.Before(due) {
		return left
	}
	return due
}

// verdict is what a download that started since found, for who waits for host ("": for whatever comes); ok is false
// when none has ended, or none that asked host.
func (c *suspicion) verdict(since time.Time, host string) (found Download, ok bool) {
	switch {
	case c.foundAt.IsZero() || c.foundAt.Before(since):
		return DownloadUnknown, false
	case c.found == DownloadFroze:
		return DownloadFroze, true
	case host != "" && c.asked != host:
		return DownloadUnknown, false
	case c.found == DownloadMute && host != "":
		return DownloadFroze, true
	case c.found == DownloadMute:
		return DownloadCame, true
	}
	return c.found, true
}

// suspect: the traffic of s gives a reason to check s with a download. left: the application gave up on a connection
// (suspicion.left).
func (m *Machine) suspect(s *server, left bool) {
	if m.down || (s.state != Working && s.state != Recovering) {
		return
	}
	c := &s.suspicion
	c.at = m.now
	if left {
		c.left = true
	} else {
		c.waited = true
	}
}

// search is the one for a server instead of a selected one whose traffic froze, also while it is held; nil for none.
func (p *policy) search() *episode {
	if p.ep != nil && p.ep.stalls {
		return p.ep
	}
	return p.held
}

// missed is when the last download through s started that did not bring what a search for host ("": whatever comes) needs;
// zero when it did, or there was none.
func (c *suspicion) missed(host string) time.Time {
	if c.found == DownloadCame || (c.found == DownloadMute && c.asked != host) {
		return time.Time{}
	}
	return c.foundAt
}

// verdict is what a download through s found in the search of p.
func (p *policy) verdict(s *server) (found Download, ok bool) {
	ep := p.search()
	since := ep.at
	if s == p.selected {
		since = later(since, ep.again)
	}
	return s.suspicion.verdict(since, ep.host)
}

// candidate: s answered in the search for a server instead of a selected one whose traffic froze.
func (p *policy) candidate(s *server) bool {
	ep := p.search()
	return ep.tried[s] != nil && s != p.selected && !p.avoiding(s) && s.state == Working && s.lastGood.After(ep.at)
}

// evict: the traffic leaves s because it froze here.
func (s *server) evict(now time.Time) {
	s.tcpStalls.evict(now)
	s.frozeHere = true
}

// relieved: a download through a server that answered in the search came through.
func (p *policy) relieved() bool {
	for s := range p.ep.tried {
		if found, ok := p.verdict(s); ok && found == DownloadCame && p.candidate(s) {
			return true
		}
	}
	return false
}

// comparing: a download through a server that answered in the search has not ended.
func (p *policy) comparing() bool {
	for s := range p.ep.tried {
		if _, ok := p.verdict(s); !ok && p.candidate(s) {
			return true
		}
	}
	return false
}

// relief is the server to move to from a selected one whose traffic froze: a download through that one froze again in
// this search, and one through the new server came through. The selected server still answers, so it does not take a
// server of a lower tier while one of a higher tier may still prove itself.
func (p *policy) relief() *server {
	ep := p.ep
	if found, ok := p.verdict(p.selected); !ok || found != DownloadFroze {
		return nil
	}
	s := p.best(p.members, func(s *server) bool {
		found, ok := p.verdict(s)
		return p.candidate(s) && ok && found == DownloadCame
	}, p.choiceOrder)
	if s == nil {
		return nil
	}
	for x, pr := range ep.tried {
		if p.rank(x) >= p.rank(s) {
			continue
		}
		if _, ok := p.verdict(x); (x.probe != nil && x.probe == pr) || (!ok && p.candidate(x)) {
			return nil
		}
	}
	return s
}

// vain: the search for a server instead of a selected one whose traffic froze is over without one: a download through
// the selected one came through after all, or no other server is left to try.
func (p *policy) vain() bool {
	ep := p.ep
	found, ok := p.verdict(p.selected)
	if ok && found != DownloadFroze {
		return true
	}
	return ok && p.outstanding() == 0 && !p.comparing() && (ep.waves >= stallWaves || len(p.wave(false)) == 0)
}

// giveUp ends a vain search. The traffic of a selected server that froze again may still hang, so it is asked again after
// the pause, as long as something of it waited lately; a host that answers through no server is let be. When no other
// server was silent for the host, because the download froze there or the host refused, it is asked about again after its
// pause (siteQuestion.rests), which grows with every such search.
func (p *policy) giveUp() {
	c := &p.selected.suspicion
	found, _ := p.verdict(p.selected)
	if found == DownloadCame && p.ep.host != "" {
		p.site.answered(p.ep.host)
	}
	if found == DownloadFroze {
		if p.ep.host != "" {
			if p.muteElsewhere() {
				p.site.dead(p.ep.host)
				if p.leftFor == p.ep.host {
					p.leftFor = ""
				}
			} else {
				p.site.rest(p.ep.host, min(2*p.site.rests[p.ep.host].pause, deadFor))
			}
		} else if p.m.now.Sub(c.silences[0]) <= downloadForget {
			c.at = p.m.now
		}
	}
	p.ep = nil
}

// muteElsewhere: the host of the search was silent through another server too, one that lets data through.
func (p *policy) muteElsewhere() bool {
	for s := range p.ep.tried {
		if _, ok := p.verdict(s); s != p.selected && ok && s.suspicion.found == DownloadMute {
			return true
		}
	}
	return false
}

// interrupted drops a search cut short before its end. It found nothing out, so what the check that began it added to the
// pauses is taken back, and the site or the traffic that waits is asked about again: a connection is reported only once.
func (p *policy) interrupted() {
	ep := p.search()
	if ep == nil {
		return
	}
	if ep.host != "" {
		p.site.rest(ep.host, p.site.rests[ep.host].pause/2)
		p.site.host = ep.host
	} else {
		c := &p.selected.suspicion
		c.pause, c.leftPause = c.pause/2, c.leftPause/2
		if p.selected.state != Down && p.m.now.Sub(later(c.silences[0], c.leftAt)) <= downloadForget {
			c.at = p.m.now
		}
	}
	if p.ep == ep { // else it is held, and the doubt has an episode of its own, which goes on
		p.ep = nil
	}
	p.held = nil
}

// trustworthy is what wish gives of the servers that may take the selection. Once the traffic froze in this network, that is
// those a download came through since: the small checks, which made the others look good, passed at the frozen one too.
// The best of the others is to prove itself (prove).
func (p *policy) trustworthy(wish func(may func(*server) bool) (*server, Reason)) (*server, Reason) {
	p.prove = nil
	if p.left.IsZero() {
		return wish(func(*server) bool { return true })
	}
	passed := func(s *server) bool {
		found, ok := s.suspicion.verdict(p.left, p.leftFor)
		return ok && found == DownloadCame
	}
	if s, why := wish(passed); s != nil {
		return s, why
	}
	if p.used() {
		p.prove, _ = wish(func(s *server) bool { return !passed(s) && p.mayProve(s) })
	}
	return nil, ""
}

// used: something went through the selected server lately. While nothing does, no other server has to prove itself.
func (p *policy) used() bool {
	s := p.selected
	return p.m.now.Sub(later(s.lastTraffic, s.suspicion.silences[0])) <= downloadForget
}

// mayProve: a download through s is on its way, or may start now.
func (p *policy) mayProve(s *server) bool {
	c := &s.suspicion
	pause := c.pause
	if p.leftFor != "" && c.asked != p.leftFor {
		pause = downloadPause // the last check was of another policy, which did not ask for the site
	}
	return !c.check.IsZero() || c.foundAt.Before(p.left) || !p.m.now.Before(c.checked.Add(pause))
}

// compare starts the search for a server instead of the selected one, through which the traffic froze, or host alone does
// not answer.
func (p *policy) compare(host string) {
	p.ep = newEpisode(p.m.now)
	p.ep.stalls, p.ep.deep, p.ep.host = true, true, host
}

// froze: a download through s froze; asked: the traffic of s was the reason for it.
func (m *Machine) froze(s *server, asked bool) {
	c := &s.suspicion
	m.stallsToo(s)
	if m.selectedByAny(s) {
		for _, p := range m.policies {
			switch {
			case p.selected != s:
			case p.ep != nil: // that search owns its wave and its replies: the question stands until it is over
				c.at = m.now
			default:
				p.compare("")
			}
		}
		return // the search decides whether s froze
	}
	freshWindow := max(2*m.p.WatchInterval, m.p.WatchInterval+m.p.ProbeTimeout)
	left := false
	for _, p := range m.policies {
		if _, member := p.tierOf[s]; !member || (!asked && (p.left.IsZero() || c.foundAt.Before(p.left))) {
			continue
		}
		// Connections left on an abandoned server that froze while the selected server is healthy must close so apps
		// reconnect on the working server instead of hanging for minutes.
		left = true
		switch sel := p.selected; {
		case sel.state != Working:
		case !m.now.After(sel.lastGood.Add(freshWindow)):
			m.emit(CloseConns{Policy: p.tag, Server: s.tag, TCPOnly: true})
		default:
			// It took the selection a moment ago and is checked soon: they wait for its answer (flushFrozen).
			if p.frozen == nil {
				p.frozen = map[*server]time.Time{}
			}
			p.frozen[s] = m.now
		}
	}
	if left {
		s.evict(m.now)
	}
}

// searchesOther: a search asks for another host than host. One at a time: a server keeps one verdict.
func (m *Machine) searchesOther(host string) bool {
	return slices.ContainsFunc(m.policies, func(p *policy) bool {
		ep := p.search()
		return ep != nil && ep.host != "" && ep.host != host
	})
}

// compared: a search for a server instead of one whose traffic froze looks at s.
func (m *Machine) compared(s *server) bool {
	return slices.ContainsFunc(m.policies, func(p *policy) bool {
		ep := p.search()
		return ep != nil && (p.selected == s || ep.tried[s] != nil)
	})
}

// downloadChecked applies the result of the download check of s that started at started. One from before the network
// came back or changed says nothing.
func (m *Machine) downloadChecked(s *server, found Download, started time.Time) {
	c := &s.suspicion
	if c.check.IsZero() || started.Before(c.check) {
		return
	}
	c.check = time.Time{}
	if m.down || started.Before(m.upAt) {
		return
	}
	c.found, c.foundAt, c.asked = found, started, c.asks
	ofSite := false // by a search for a site, which does not put off what the other traffic of s asks
	for _, p := range m.policies {
		if ep := p.search(); ep != nil && ep.host != "" && p.selected == s {
			ofSite = ofSite || c.asked == ep.host
			if found == DownloadFroze {
				ep.host, ep.again = "", m.now // it is not the site alone, and this is the first download that froze
			}
		}
	}
	if !ofSite {
		c.checked, c.busy, c.brought = m.now, false, 0
	}
	asked := !c.at.IsZero()
	switch found {
	case DownloadFroze:
		if m.compared(s) {
			return // the search decides; what the traffic asked meanwhile stands
		}
		c.at = time.Time{}
		m.froze(s, asked)
	case DownloadCame:
		c.silences = [downloadBusy]time.Time{}
		if !asked {
			c.pause = downloadPause // it was not its traffic that asked in vain
		}
		fallthrough
	default:
		if !c.at.After(started) { // else a later question still stands
			c.at = time.Time{}
		}
	}
}

// downloadDue reports whether s is to be checked with a download now, and the host to ask with it: for a search that
// compares it, before the selection moves to it, or because its traffic is suspect. own: not for a search, which has its
// own end.
func (m *Machine) downloadDue(s *server) (host string, own, due bool) {
	c := &s.suspicion
	if !c.check.IsZero() || (s.state != Working && s.state != Recovering) {
		return "", false, false
	}
	searched := false
	for _, p := range m.policies {
		if p.prove == s && p.mayProve(s) {
			return p.leftFor, true, true
		}
		ep := p.search()
		if ep == nil {
			continue
		}
		if s == p.selected {
			searched = true
		} else if !p.candidate(s) {
			continue
		}
		if _, ok := p.verdict(s); !ok {
			return ep.host, false, true
		}
	}
	if searched || c.at.IsZero() || m.now.Before(c.due()) {
		return "", false, false
	}
	if !slices.ContainsFunc(m.policies, func(p *policy) bool { return p.replaceable(s) }) {
		c.at = time.Time{}
		return "", false, false
	}
	return "", true, true
}

// replaceable: p has another server to send the traffic of s to.
func (p *policy) replaceable(s *server) bool {
	_, member := p.tierOf[s]
	return member && slices.ContainsFunc(p.members, func(x *server) bool { return x != s && x.state != Down && !p.avoiding(x) })
}

// lengthen lengthens the pause of what asked for the check that starts now.
func (c *suspicion) lengthen(now time.Time) {
	if c.left {
		if c.leftPause == 0 || now.Sub(c.leftAt) > c.leftPause+downloadForget {
			c.leftPause = downloadPause
		} else {
			c.leftPause = min(2*c.leftPause, downloadPauseMax)
		}
		c.leftAt = now
		if !c.waited {
			return
		}
	}
	_, paid := c.paid()
	switch {
	case c.pause == 0 || now.Sub(c.checked) > c.pause+downloadForget:
		c.pause = downloadPause
	case c.brought >= downloadWorth:
		c.pause = 2 * downloadPause // as after the first check: only what pays again comes sooner
	case paid: // in part: the pause stays
	default:
		c.pause = min(2*c.pause, downloadPauseMax)
	}
}

// planDownloads starts the download checks that are due.
func (m *Machine) planDownloads() {
	for _, s := range m.servers {
		host, own, due := m.downloadDue(s)
		if !due {
			continue
		}
		c := &s.suspicion
		if own {
			c.lengthen(m.now)
		}
		c.left, c.waited = false, false
		c.check, c.asks = m.now, host
		again := c.found == DownloadFroze && m.now.Sub(c.foundAt) <= downloadForget
		m.emit(CheckDownload{Server: s.tag, Host: host, Timeout: m.p.DownloadTimeout, Again: again})
	}
}
