package selector

import (
	"maps"
	"time"
)

// One site may be silent through a server that carries everything else: a filter blocks it by its name. The answers of the
// others say nothing of it, nor does its silence say anything of them, so it is a question apart from the silence of the
// server (suspicion): with a check of its own, which asks the site alone and costs no download, and its own pauses. Only a
// site that does not answer that check either starts the search the freezes have (episode.host), which decides.

// sitePauseMax is how long the pauses between the checks of sites grow. They start with downloadPause.
const sitePauseMax = 2 * time.Minute

// siteQuestion is about the sites that did not answer a policy through its selected server.
type siteQuestion struct {
	// host is the one to ask next, "" for none.
	host string
	// asked is the one asked last, at askedAt. The next one waits for pause after that, which grows with every search that
	// found no server for its site.
	asked   string
	askedAt time.Time
	pause   time.Duration
	// rests are the sites asked lately: each has a pause of its own, so one that goes silent again and again, though it
	// answers when it is asked, does not put off the others.
	rests map[string]rest
}

// rest: a site asked at at is not asked again for pause.
type rest struct {
	at    time.Time
	pause time.Duration
}

func (q *siteQuestion) due() time.Time { return q.askedAt.Add(q.pause) }

// siteSilent: a connection of a policy got nothing from a site.
func (m *Machine) siteSilent(e SiteSilent) {
	p := m.byPolicy[e.Policy]
	if p == nil || !m.countsBad(e.Since) || p.selected.tag != e.Server || p.site.host != "" {
		return
	}
	if r, asked := p.site.rests[e.Host]; !asked || !m.now.Before(r.at.Add(r.pause)) {
		p.site.host = e.Host
	}
}

// planSites asks the sites that are due. One that waits for a search is asked when it is over.
func (m *Machine) planSites() {
	for _, p := range m.policies {
		q, s := &p.site, p.selected
		if q.host == "" || m.now.Before(q.due()) || p.ep != nil || m.searchesOther(q.host) || (s.state != Working && s.state != Recovering) {
			continue
		}
		host := q.host
		q.host = ""
		if !p.replaceable(s) {
			continue
		}
		if q.pause == 0 || m.now.Sub(q.askedAt) > q.pause+downloadForget {
			q.pause = downloadPause
		}
		q.asked, q.askedAt = host, m.now
		maps.DeleteFunc(q.rests, func(_ string, r rest) bool { return m.now.Sub(r.at) > r.pause+deadFor })
		pause := q.rests[host].pause
		q.rest(host, max(pause, min(max(2*pause, downloadPause), sitePauseMax))) // a longer one is of searches (giveUp)
		m.emit(CheckSite{Server: s.tag, Policy: p.tag, Host: host, Timeout: m.p.DownloadTimeout})
	}
}

func (q *siteQuestion) rest(host string, pause time.Duration) {
	if q.rests == nil {
		q.rests = map[string]rest{}
	}
	q.rests[host] = rest{q.askedAt, pause}
}

// siteChecked applies the result of a CheckSite. One through another server, or from before the network changed, says
// nothing.
func (m *Machine) siteChecked(e SiteChecked) {
	p := m.byPolicy[e.Policy]
	if p == nil || m.down || p.selected.tag != e.Server || p.site.asked != e.Host || e.Started.Before(p.site.askedAt) {
		return
	}
	if e.Answered {
		p.site.answered(e.Host)
	}
	if !e.Silent {
		return
	}
	if p.ep != nil || m.searchesOther(e.Host) {
		p.site.host, p.site.pause = e.Host, 0 // it waits for the end of that search, and for nothing else
		return
	}
	p.compare(e.Host)
}

// answered: host answers, so the long rest that searches in vain gave it (giveUp) is over. What the checks alone made of
// its pause stays: a site that answers them may still be silent for its connections.
func (q *siteQuestion) answered(host string) {
	if r, asked := q.rests[host]; asked && r.pause > sitePauseMax {
		q.rests[host] = rest{r.at, sitePauseMax}
	}
}

// vain: a search found no server for host, nor that it is dead. Its next check waits twice as long, and so do the ones of
// other sites.
func (q *siteQuestion) vain(host string) {
	q.rest(host, min(2*q.rests[host].pause, deadFor))
	q.pause = min(2*q.pause, sitePauseMax)
}

// dead: no server gets an answer from host, so it is let be.
func (q *siteQuestion) dead(host string) {
	q.rest(host, deadFor)
	q.pause = min(2*q.pause, sitePauseMax)
	if q.host == host {
		q.host = ""
	}
}
