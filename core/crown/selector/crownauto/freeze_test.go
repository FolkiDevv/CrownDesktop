package crownauto

import (
	"testing"
	"time"

	"ThroneCore/crown/selector"
)

// freezeRig drives the real watcher of the traffic and the real machine on a clock of its own. Every small check of every
// server passes; a download through the servers of freezes stops on the way.
type freezeRig struct {
	base, now time.Time
	traffic   *traffic
	machine   *selector.Machine
	freezes   map[string]bool
	mute      map[string]bool          // "server host": the host does not answer through the server
	refuses   map[string]bool          // the same: it refuses the connection
	asked     map[string]int           // the same, how often it was asked
	latency   map[string]time.Duration // of a small check, 100 ms by default
	loses     int                      // every so-many-th small check of s1 gets no answer, 0 for none
	probed    int                      // the small checks of s1 since loses was set
	slow      map[string]time.Duration // how long a download check takes, by default as long as downloadCheck does
	pending   []selector.Event
	pendingAt []time.Time
	downloads int
	sites     map[string]int // "server host": how often a CheckSite asked it
	moves     []selector.Select
	movedAt   []time.Duration
}

func newFreezeRig(t *testing.T, freezes ...string) *freezeRig {
	r := &freezeRig{base: time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC), freezes: map[string]bool{},
		latency: map[string]time.Duration{}, slow: map[string]time.Duration{}, mute: map[string]bool{}, refuses: map[string]bool{}, asked: map[string]int{}, sites: map[string]int{}}
	r.now = r.base
	for _, tag := range freezes {
		r.freezes[tag] = true
	}
	r.traffic = newTraffic(func() time.Time { return r.now })
	r.policies(t, selector.PolicyConfig{Tag: "auto", Tiers: [][]string{{"s1", "s2", "s3", "s4"}, {"w1"}}})
	return r
}

func (r *freezeRig) policies(t *testing.T, policies ...selector.PolicyConfig) {
	var err error
	if r.machine, err = selector.New(selector.Config{Policies: policies}); err != nil {
		t.Fatal(err)
	}
	r.handle(selector.Tick{})
}

func (r *freezeRig) at() time.Duration { return r.now.Sub(r.base) }

func (r *freezeRig) selected() string { return r.machine.Selected("auto") }

func (r *freezeRig) handle(ev selector.Event) {
	for queue := []selector.Event{ev}; len(queue) > 0; {
		ev, queue = queue[0], queue[1:]
		r.now = r.now.Add(time.Microsecond)
		for _, a := range r.machine.Handle(r.now, ev) {
			switch a := a.(type) {
			case selector.Probe:
				latency := 100 * time.Millisecond
				if l, ok := r.latency[a.Server]; ok {
					latency = l
				}
				if r.loses > 0 && a.Server == "s1" {
					if r.probed++; r.probed%r.loses == 0 {
						r.pending = append(r.pending, selector.ProbeDone{ID: a.ID})
						r.pendingAt = append(r.pendingAt, r.now.Add(a.Timeout))
						continue
					}
				}
				queue = append(queue, selector.ProbeDone{ID: a.ID, OK: true, Latency: latency})
			case selector.CheckUDP:
				queue = append(queue, selector.UDPChecked{Server: a.Server, Works: true, Started: r.now})
			case selector.CheckDownload:
				r.downloads++
				r.traffic.startCheck(a.Server)
				found, takes := selector.DownloadCame, 500*time.Millisecond
				if r.freezes[a.Server] {
					found, takes = selector.DownloadFroze, downloadIdle
				} else if r.mute[a.Server+" "+a.Host] {
					found, takes = selector.DownloadMute, downloadIdle
				} else if r.refuses[a.Server+" "+a.Host] {
					found = selector.DownloadUnknown
				}
				if a.Host != "" {
					r.asked[a.Server+" "+a.Host]++
				}
				if t, ok := r.slow[a.Server]; ok {
					takes = t
				}
				r.pending = append(r.pending, selector.DownloadChecked{Server: a.Server, Found: found, Started: r.now})
				r.pendingAt = append(r.pendingAt, r.now.Add(takes))
			case selector.CheckSite:
				silent, takes := r.mute[a.Server+" "+a.Host], 100*time.Millisecond
				if silent {
					takes = downloadIdle
				}
				r.sites[a.Server+" "+a.Host]++
				r.pending = append(r.pending, selector.SiteChecked{Server: a.Server, Policy: a.Policy, Host: a.Host, Silent: silent, Answered: !silent, Started: r.now})
				r.pendingAt = append(r.pendingAt, r.now.Add(takes))
			case selector.Select:
				r.moves, r.movedAt = append(r.moves, a), append(r.movedAt, r.at())
			}
		}
	}
}

// run moves the clock to at in steps of 100 ms and looks over the traffic every second, as watchTraffic does.
func (r *freezeRig) run(at time.Duration) {
	for r.at() < at {
		r.now = r.now.Truncate(100 * time.Millisecond).Add(100 * time.Millisecond)
		for i := 0; i < len(r.pending); i++ {
			if done := r.pending[i]; !r.pendingAt[i].After(r.now) {
				r.pending, r.pendingAt = append(r.pending[:i:i], r.pending[i+1:]...), append(r.pendingAt[:i:i], r.pendingAt[i+1:]...)
				i--
				r.handle(done)
			}
		}
		if r.at()%time.Second == 0 {
			for _, a := range r.traffic.answers() {
				r.handle(a)
			}
			for _, a := range r.traffic.retries() {
				r.handle(a)
			}
			for _, a := range r.traffic.silentSites() {
				r.handle(a)
			}
			stalls, _ := r.traffic.scanStalls()
			for _, st := range stalls {
				r.handle(st.ConnStalled)
			}
		}
		if next, ok := r.machine.Next(); ok && !next.After(r.now) {
			r.handle(selector.Tick{})
		}
	}
}

// A video over HTTP/2: a segment every 12 s comes at once, and then the player sends a frame that gets no answer (a
// SETTINGS ACK, a WINDOW_UPDATE). The server is healthy, so nothing moves, for all the silence between the segments.
func TestHealthyVideoKeepsItsServer(t *testing.T) {
	r := newFreezeRig(t)
	c := r.traffic.open("auto", "s1", "video:443", "video")
	for at := time.Second; at < 30*time.Minute; at += 12 * time.Second {
		r.run(at)
		c.wrote()
		r.run(at + 200*time.Millisecond)
		c.got(1 << 20)
		r.run(at + 300*time.Millisecond)
		c.wrote()
	}
	if len(r.moves) > 0 {
		t.Fatalf("moved at %v: %v", r.movedAt, r.moves)
	}
	if r.downloads == 0 || r.downloads > 80 { // 150 MB of video, 64 KB a check: 3% or so
		t.Errorf("%d downloads in 30 minutes", r.downloads)
	}
	// The checks that passed all that time do not put off the one that matters.
	froze := r.at()
	r.freezes["s1"] = true
	for i := range 8 {
		r.run(froze + time.Duration(i)*5*time.Second)
		if r.selected() != "s1" {
			break
		}
		r.traffic.open("auto", "s1", "video:443", "video").wrote()
	}
	r.run(froze + 40*time.Second)
	if len(r.moves) != 1 || r.movedAt[0]-froze > 30*time.Second {
		t.Errorf("froze at %v, moved at %v: %v", froze, r.movedAt, r.moves)
	}
}

// An application in the background keeps a connection by frames that get no answer. A day of it costs a few megabytes.
func TestQuietConnectionCostsLittle(t *testing.T) {
	r := newFreezeRig(t)
	c := r.traffic.open("auto", "s1", "push:443", "push")
	for at := time.Second; at < 24*time.Hour; at += time.Minute {
		r.run(at)
		c.got(50)
		c.wrote()
	}
	if len(r.moves) > 0 {
		t.Fatalf("moved at %v: %v", r.movedAt, r.moves)
	}
	if r.downloads > 150 {
		t.Errorf("%d downloads in a day", r.downloads)
	}
	// And it does not hide a freeze from who uses the phone then.
	froze := r.at()
	r.freezes["s1"] = true
	for i := range 20 {
		r.run(froze + time.Duration(i)*5*time.Second)
		if r.selected() != "s1" {
			break
		}
		r.traffic.open("auto", "s1", "site:443", "site").wrote()
	}
	r.run(froze + 100*time.Second)
	if len(r.moves) != 1 || r.movedAt[0]-froze > 90*time.Second {
		t.Errorf("froze at %v, moved at %v: %v", froze, r.movedAt, r.moves)
	}
}

// The same silences on servers that freeze every connection after its first bytes: the selection leaves at once for the
// server that does not, past those that freeze too, and stays there.
func TestFrozenServerIsLeft(t *testing.T) {
	r := newFreezeRig(t, "s1", "s2", "s3")
	r.run(2 * time.Second)
	for range 3 {
		r.traffic.open("auto", "s1", "video:443", "video").wrote()
	}
	r.run(3 * time.Minute)
	if len(r.moves) != 1 || r.moves[0].Server != "s4" || r.moves[0].Reason != selector.ReasonStalls || r.movedAt[0] > 25*time.Second {
		t.Fatalf("moved at %v: %v", r.movedAt, r.moves)
	}
}

// The first server that proves itself is slower than one whose download has not ended yet, and which freezes too: the
// selection does not go on to that one for its latency, now or later.
func TestFasterServerMustProveItself(t *testing.T) {
	r := newFreezeRig(t, "s1", "s2", "s4")
	r.latency["s3"], r.slow["s2"] = 600*time.Millisecond, 9*time.Second
	r.run(2 * time.Second)
	for at := 2 * time.Second; at < 3*time.Minute; at += 5 * time.Second {
		r.run(at)
		if r.selected() == "s1" {
			r.traffic.open("auto", "s1", "video:443", "video").wrote()
		}
	}
	if len(r.moves) != 1 || r.moves[0].Server != "s3" {
		t.Fatalf("moved at %v: %v", r.movedAt, r.moves)
	}
}

// Data comes through s1, but one site never answers there: the selection leaves for a server it answers through, and only
// the servers of that connection's policy hear its name.
func TestSiteThatDoesNotAnswer(t *testing.T) {
	r := newFreezeRig(t)
	r.policies(t, selector.PolicyConfig{Tag: "auto", Tiers: [][]string{{"s1", "s2"}, {"w1"}}},
		selector.PolicyConfig{Tag: "all", Tiers: [][]string{{"s1", "s3", "s4"}, {"w1"}}})
	r.mute["s1 site"] = true
	r.run(2 * time.Second)
	r.traffic.open("auto", "s1", "site:443", "site").wrote()
	r.run(time.Minute)
	if len(r.moves) != 1 || r.moves[0].Policy != "auto" || r.moves[0].Server != "s2" {
		t.Errorf("moved at %v: %v", r.movedAt, r.moves)
	}
	if r.asked["s3 site"]+r.asked["s4 site"] > 0 {
		t.Errorf("the name went to servers of another policy: %v", r.asked)
	}
}

// traffic beside a site: a video in parts and an API, answered at once. chatty: each ends with a frame that gets no answer.
type others struct {
	r         *freezeRig
	chatty    bool
	feed, api *track
}

func (r *freezeRig) others(chatty bool) *others {
	return &others{r, chatty, r.traffic.open("auto", "s1", "feed:443", "feed"), r.traffic.open("auto", "s1", "api:443", "api")}
}

// run moves the clock to at, a whole second, and lets them talk on the way: nothing answers through a server that freezes.
func (o *others) run(at time.Duration) {
	for o.r.at().Truncate(time.Second) < at {
		now := o.r.at().Truncate(time.Second) + time.Second
		o.r.run(now)
		for _, c := range []struct {
			track *track
			every time.Duration
			bytes int
		}{{o.feed, 11 * time.Second, 300 << 10}, {o.api, 2 * time.Second, 2000}} {
			if now%c.every != 0 {
				continue
			}
			c.track.wrote()
			if !o.r.freezes[o.r.selected()] {
				c.track.got(c.bytes)
				if o.chatty {
					c.track.wrote()
				}
			}
		}
	}
}

// retried opens site through s1 again every 10 s from start to end, as a player does, until the selection leaves.
func (o *others) retried(site string, start, end time.Duration) {
	var c *track
	for at := start; at < end && o.r.selected() == "s1"; at += 10 * time.Second {
		o.run(at)
		if c != nil {
			o.r.traffic.remove(c)
		}
		c = o.r.traffic.open("auto", "s1", site+":443", site)
		c.wrote()
	}
	o.run(end)
}

// One site does not answer through the selected server while everything else does: neither the answers nor the silences of
// the others hide it.
func TestSilentSiteNextToTraffic(t *testing.T) {
	for _, chatty := range []bool{false, true} {
		for shift := range 10 {
			r := newFreezeRig(t)
			r.mute["s1 site"] = true
			start := time.Minute + time.Duration(shift)*time.Second
			r.others(chatty).retried("site", start, start+time.Minute)
			if len(r.moves) != 1 || r.moves[0].Reason != selector.ReasonStalls || r.movedAt[0] < start || r.movedAt[0]-start > 20*time.Second {
				t.Errorf("silent since %v, moved at %v: %v", start, r.movedAt, r.moves)
			}
		}
	}
}

// A small check of the selected server gets lost now and then while a server is sought instead of it: what the search has
// found already stands, so the selection leaves as soon as without the loss. When every check fails, it does not wait for
// the search.
func TestLostSmallCheckDoesNotEndTheSearch(t *testing.T) {
	for _, site := range []bool{false, true} {
		for loses := range 4 {
			why, within := selector.ReasonStalls, 15*time.Second
			if loses == 1 {
				why, within = selector.ReasonFailover, 8*time.Second
			}
			for shift := range 50 {
				r := newFreezeRig(t)
				start := 20*time.Second + time.Duration(shift)*100*time.Millisecond
				r.run(start)
				r.freezes["s1"], r.mute["s1 video"], r.loses = !site, site, loses
				for at := start; at < start+time.Minute && r.selected() == "s1"; at += 5 * time.Second {
					r.run(at)
					r.traffic.open("auto", "s1", "video:443", "video").wrote()
					r.run(at + 5*time.Second)
				}
				if len(r.moves) != 1 || r.moves[0].Reason != why || r.movedAt[0]-start > within {
					t.Errorf("site %v, 1 of %d checks lost, silent since %v: moved at %v: %v", site, loses, start, r.movedAt, r.moves)
				}
			}
		}
	}
}

// A site that takes a while to answer is not silent, however busy the server is.
func TestSlowSiteNextToTraffic(t *testing.T) {
	r := newFreezeRig(t)
	o := r.others(false)
	for at := 10 * time.Second; at < 10*time.Minute; at += 10 * time.Second {
		o.run(at)
		c := r.traffic.open("auto", "s1", "slow:443", "slow")
		c.wrote()
		o.run(at + 4*time.Second)
		c.got(3000)
		r.traffic.remove(c)
	}
	if r.downloads > 0 || len(r.sites) > 0 || len(r.moves) > 0 {
		t.Errorf("%d downloads, asked %v, moved at %v: %v", r.downloads, r.sites, r.movedAt, r.moves)
	}
}

// The whole server freezes while a site that answers nowhere is asked about, or shortly after: the freeze is found as soon
// as without that site.
func TestSilentSiteDoesNotHideFreeze(t *testing.T) {
	for after := time.Duration(0); after < 40*time.Second; after += time.Second {
		var left [2]time.Duration
		for i, site := range []bool{false, true} {
			r := newFreezeRig(t)
			for _, s := range []string{"s1", "s2", "s3", "s4", "w1"} {
				r.mute[s+" dead"] = true
			}
			o := r.others(false)
			o.run(time.Minute)
			if site {
				r.traffic.open("auto", "s1", "dead:443", "dead").wrote()
			}
			froze := time.Minute + after
			o.run(froze)
			r.freezes["s1"] = true
			o.run(froze + time.Minute)
			if len(r.moves) != 1 {
				t.Fatalf("site %v, froze after %v: moved at %v: %v", site, after, r.movedAt, r.moves)
			}
			left[i] = r.movedAt[0] - froze
		}
		if left[1] > left[0]+4*time.Second {
			t.Errorf("froze %v after the site: left in %v, and in %v without it", after, left[1], left[0])
		}
	}
}

// A site that answers through no server costs one search, beside healthy traffic too.
func TestDeadSiteNextToTraffic(t *testing.T) {
	r := newFreezeRig(t)
	for _, s := range []string{"s1", "s2", "s3", "s4", "w1"} {
		r.mute[s+" dead"] = true
	}
	r.others(false).retried("dead", time.Minute, 31*time.Minute)
	if len(r.moves) > 0 || r.downloads > 5 || r.sites["s1 dead"] != 1 {
		t.Errorf("%d downloads, asked %v, moved at %v: %v", r.downloads, r.sites, r.movedAt, r.moves)
	}
}

// One download freezes while a site that answers nowhere is looked for: once is not enough to leave a server.
func TestOneFrozenDownloadForASite(t *testing.T) {
	r := newFreezeRig(t)
	for _, s := range []string{"s1", "s2", "s3", "s4", "w1"} {
		r.mute[s+" dead"] = true
	}
	r.run(10 * time.Second)
	r.handle(selector.SiteSilent{Server: "s1", Policy: "auto", Host: "dead", Since: r.now.Add(-5 * time.Second)})
	r.freezes["s1"] = true
	r.run(15 * time.Second)
	r.freezes["s1"] = false
	r.run(5 * time.Minute)
	if r.asked["s1 dead"] == 0 || len(r.moves) > 0 {
		t.Errorf("asked %v, moved at %v: %v", r.asked, r.movedAt, r.moves)
	}
}

// A download through the only other server freezes in the search for a site: that says nothing of the site, and the next
// search soon finds that it answers there.
func TestFrozenBackupIsNotASilentSite(t *testing.T) {
	r := newFreezeRig(t, "s2")
	r.policies(t, selector.PolicyConfig{Tag: "auto", Tiers: [][]string{{"s1", "s2"}}})
	r.mute["s1 site"] = true
	o := r.others(false)
	o.retried("site", 10*time.Second, 40*time.Second)
	r.freezes["s2"] = false
	o.retried("site", 40*time.Second, 5*time.Minute)
	if len(r.moves) != 1 || r.selected() != "s2" || r.movedAt[0] > 2*time.Minute {
		t.Errorf("asked %v, moved at %v: %v", r.asked, r.movedAt, r.moves)
	}
}

// A site is silent through the selected server and refused through the others, and an application asks for it all day: the
// searches grow rare.
func TestRefusedSiteCostsLittle(t *testing.T) {
	for _, every := range []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute} {
		r := newFreezeRig(t)
		r.mute["s1 site"] = true
		for _, s := range []string{"s2", "s3", "s4", "w1"} {
			r.refuses[s+" site"] = true
		}
		for at := time.Minute; at < 24*time.Hour; at += every {
			r.run(at)
			c := r.traffic.open("auto", "s1", "site:443", "site")
			c.wrote()
			r.run(at + 8*time.Second)
			r.traffic.remove(c)
		}
		if len(r.moves) > 0 || r.downloads > 400 {
			t.Errorf("every %v: %d downloads, moved at %v: %v", every, r.downloads, r.movedAt, r.moves)
		}
		t.Logf("every %v: %d downloads, %d MB", every, r.downloads, r.downloads*64/1024)
	}
}

// A second connection to a site goes silent while a long search for it is on, which finds nothing: that is no reason to ask
// about it again before its pause is over.
func TestSearchInVainIsNotRepeatedAtOnce(t *testing.T) {
	backups := []string{"s2", "s3", "s4", "s5", "s6", "s7", "s8", "s9", "s10"}
	r := newFreezeRig(t, backups...)
	r.policies(t, selector.PolicyConfig{Tag: "auto", Tiers: [][]string{append([]string{"s1"}, backups...)}})
	r.mute["s1 site"] = true
	o := r.others(false)
	o.run(10 * time.Second)
	r.traffic.open("auto", "s1", "site:443", "site").wrote()
	o.run(26 * time.Second)
	r.traffic.open("auto", "s1", "site:443", "site").wrote()
	o.run(42 * time.Second)
	if r.sites["s1 site"] != 1 {
		t.Errorf("asked %v", r.sites)
	}
	o.run(time.Minute)
	if r.sites["s1 site"] != 2 {
		t.Errorf("the second connection was forgotten: %v", r.sites)
	}
}

// A site that no server got an answer from comes back: once it answered a check it is an ordinary one again, and when it
// goes silent through the selected server alone, the selection soon leaves that server.
func TestDeadSiteThatCameBack(t *testing.T) {
	r := newFreezeRig(t)
	o := r.others(false)
	for _, s := range []string{"s1", "s2", "s3", "s4", "w1"} {
		r.mute[s+" site"] = true
	}
	o.retried("site", time.Minute, 2*time.Minute)
	clear(r.mute)
	o.retried("site", 62*time.Minute, 62*time.Minute+20*time.Second)
	if len(r.moves) > 0 || r.sites["s1 site"] != 2 {
		t.Fatalf("asked %v, moved at %v: %v", r.sites, r.movedAt, r.moves)
	}
	r.mute["s1 site"] = true
	o.retried("site", 65*time.Minute, 125*time.Minute)
	if len(r.moves) != 1 || r.movedAt[0] > 67*time.Minute {
		t.Errorf("asked %v, moved at %v: %v", r.sites, r.movedAt, r.moves)
	}
}

// The same when a search after many vain ones finds a server: the next silence, through that one, is asked about soon.
func TestSiteFoundAfterVainSearches(t *testing.T) {
	r := newFreezeRig(t)
	o := r.others(false)
	r.mute["s1 site"] = true
	for _, s := range []string{"s2", "s3", "s4", "w1"} {
		r.refuses[s+" site"] = true
	}
	o.retried("site", time.Minute, 22*time.Minute)
	clear(r.refuses)
	for at := 22 * time.Minute; at < 90*time.Minute && len(r.moves) == 0; at += 10 * time.Second {
		o.run(at)
		if len(r.moves) == 0 {
			r.traffic.open("auto", "s1", "site:443", "site").wrote()
		}
	}
	if len(r.moves) != 1 {
		t.Fatalf("asked %v, moved at %v", r.sites, r.movedAt)
	}
	first, second := r.movedAt[0], r.selected()
	delete(r.mute, "s1 site")
	r.mute[second+" site"] = true
	feed := r.traffic.open("auto", second, "feed:443", "feed")
	for at := r.at().Truncate(time.Second) + time.Second; at < first+time.Hour && len(r.moves) < 2; at += time.Second {
		r.run(at)
		feed.wrote()
		feed.got(1000)
		if at > first+3*time.Minute && at%(10*time.Second) == 0 {
			r.traffic.open("auto", second, "site:443", "site").wrote()
		}
	}
	if len(r.moves) != 2 || r.movedAt[1] > first+5*time.Minute {
		t.Errorf("asked %v, moved at %v: %v", r.sites, r.movedAt, r.moves)
	}
}

// The connections that waited when a site answered a check are answered by it: only one that asked later is a reason to ask
// again. Nor is a site asked again that was found dead meanwhile.
func TestSiteIsAskedOnce(t *testing.T) {
	for _, dead := range []bool{false, true} {
		r := newFreezeRig(t)
		for _, s := range []string{"s1", "s2", "s3", "s4", "w1"} {
			r.mute[s+" site"] = dead
		}
		o := r.others(false)
		o.run(time.Minute)
		for at := time.Minute; at < time.Minute+5*time.Second; at += time.Second {
			o.run(at)
			r.traffic.open("auto", "s1", "site:443", "site").wrote()
		}
		o.run(3 * time.Minute)
		if n := r.sites["s1 site"]; n != 1 || len(r.moves) > 0 {
			t.Errorf("dead %v: asked %d times, moved at %v: %v", dead, n, r.movedAt, r.moves)
		}
		r.traffic.open("auto", "s1", "site:443", "site").wrote()
		o.run(4 * time.Minute)
		if n, want := r.sites["s1 site"], map[bool]int{false: 2, true: 1}[dead]; n != want {
			t.Errorf("dead %v: asked %d times after another connection", dead, n)
		}
	}
}

// A site that answers every check, though its connections hang, does not keep another one from its turn.
func TestSitesTakeTurns(t *testing.T) {
	r := newFreezeRig(t)
	r.mute["s1 site"] = true
	o := r.others(false)
	for at := 10 * time.Second; at < 2*time.Minute && r.selected() == "s1"; at += 5 * time.Second {
		o.run(at)
		if at >= time.Minute {
			r.traffic.open("auto", "s1", "site:443", "site").wrote()
		}
		o.run(at + time.Second)
		r.traffic.open("auto", "s1", "odd:443", "odd").wrote()
	}
	if len(r.moves) != 1 || r.movedAt[0] > 2*time.Minute {
		t.Errorf("moved at %v: %v, asked %v", r.movedAt, r.moves, r.sites)
	}
}

// A site that answers through no server is not looked for again, however long an application goes on trying.
func TestDeadSiteIsLetBe(t *testing.T) {
	r := newFreezeRig(t)
	for _, s := range []string{"s1", "s2", "s3", "s4", "w1"} {
		r.mute[s+" dead"] = true
	}
	for at := 2 * time.Second; at < 50*time.Minute; at += 20 * time.Second {
		r.run(at)
		c := r.traffic.open("auto", "s1", "dead:443", "dead")
		c.wrote()
		r.run(at + 15*time.Second)
		r.traffic.remove(c)
	}
	if len(r.moves) > 0 {
		t.Fatalf("moved at %v: %v", r.movedAt, r.moves)
	}
	if n := r.asked["s1 dead"]; n > 2 || r.asked["w1 dead"] > 1 || r.downloads > 40 {
		t.Errorf("asked %v, %d downloads", r.asked, r.downloads)
	}
}

// An hour of light traffic, whose pauses asked for checks in vain, does not hide a freeze from who waits: an application
// that gives up on a connection says more than a silence.
func TestLightTrafficDoesNotHideFreeze(t *testing.T) {
	r := newFreezeRig(t)
	c := r.traffic.open("auto", "s1", "music:443", "music")
	for at := 12 * time.Second; at < time.Hour; at += 12 * time.Second {
		r.run(at)
		c.wrote()
		r.run(at + 200*time.Millisecond)
		c.got(128 << 10)
		r.run(at + 300*time.Millisecond)
		c.wrote() // the last frame, which no answer follows
	}
	checks := r.downloads
	froze := r.at()
	r.freezes["s1"] = true
	c = r.traffic.open("auto", "s1", "music:443", "music")
	c.wrote()
	c.got(18 << 10)
	r.run(froze + 6*time.Second)
	r.traffic.remove(c)
	c = r.traffic.open("auto", "s1", "music:443", "music")
	c.wrote()
	c.got(18 << 10)
	r.run(froze + time.Minute)
	if len(r.moves) != 1 || r.movedAt[0]-froze > 30*time.Second {
		t.Errorf("froze at %v, moved at %v: %v", froze, r.movedAt, r.moves)
	}
	if checks > 75 { // 38 MB of music, 64 KB a check: a tenth
		t.Errorf("%d checks in the hour", checks)
	}
}

// A video of low quality freezes on its one connection, and the application does not try again: the silence alone finds it,
// and the checks that passed before put it off for less than a minute.
func TestLightVideoFreezesWithoutRetry(t *testing.T) {
	for _, minutes := range []time.Duration{3, 10, 37} {
		r := newFreezeRig(t)
		c := r.traffic.open("auto", "s1", "video:443", "video")
		at := time.Second
		for ; at < minutes*time.Minute; at += 10 * time.Second {
			r.run(at)
			c.wrote()
			r.run(at + 200*time.Millisecond)
			c.got(200 << 10)
			r.run(at + 300*time.Millisecond)
			c.wrote()
		}
		r.freezes["s1"] = true
		r.run(at)
		c.wrote()
		r.run(at + 2*time.Minute)
		if len(r.moves) != 1 || r.movedAt[0]-at > time.Minute {
			t.Errorf("froze at %v, moved at %v: %v", at, r.movedAt, r.moves)
		}
	}
}

// An application may connect again before it closes the frozen connection.
func TestRetryBeforeClose(t *testing.T) {
	r := newFreezeRig(t, "s1")
	r.run(2 * time.Second)
	c := r.traffic.open("auto", "s1", "file:443", "file")
	c.wrote()
	c.got(18 << 10)
	r.run(14 * time.Second)
	next := r.traffic.open("auto", "s1", "file:443", "file")
	next.wrote()
	r.run(14*time.Second + 100*time.Millisecond)
	next.got(18 << 10)
	r.traffic.remove(c)
	r.run(40 * time.Second)
	if len(r.moves) != 1 {
		t.Errorf("moved at %v: %v", r.movedAt, r.moves)
	}
}

// The selection left a server a site does not answer through. A download without that site, for another policy, does not
// bring it back, not even while the check with the site runs.
func TestReturnNeedsTheSite(t *testing.T) {
	r := newFreezeRig(t)
	r.policies(t, selector.PolicyConfig{Tag: "auto", Tiers: [][]string{{"s1"}, {"w1"}}},
		selector.PolicyConfig{Tag: "all", Tiers: [][]string{{"s1", "s4"}}, Selected: "s1"})
	r.mute["s1 site"] = true
	r.run(2 * time.Second)
	r.traffic.open("auto", "s1", "site:443", "site").wrote()
	r.run(22 * time.Second)
	c := r.traffic.open("all", "s1", "good:443", "good")
	c.wrote()
	c.got(10000)
	r.run(32 * time.Second)
	r.traffic.remove(c)
	r.traffic.open("all", "s1", "good:443", "good").wrote()
	for at := 33 * time.Second; at < 10*time.Minute; at += 7 * time.Second {
		r.run(at)
		w := r.traffic.open("auto", "w1", "site:443", "site") // it is used all the while
		w.wrote()
		r.run(at + 100*time.Millisecond)
		w.got(1000)
		r.traffic.remove(w)
	}
	if len(r.moves) != 1 || r.moves[0].Server != "w1" {
		t.Errorf("moved at %v: %v", r.movedAt, r.moves)
	}
	if r.asked["s1 site"] < 3 {
		t.Errorf("asked %v", r.asked)
	}
}

// Then the site answers through no server: it is let be, and holds the selection on the lower tier no longer.
func TestDeadSiteDoesNotHoldTheSelection(t *testing.T) {
	r := newFreezeRig(t)
	r.policies(t, selector.PolicyConfig{Tag: "auto", Tiers: [][]string{{"s1", "s2"}, {"w1"}}})
	r.mute["s1 site"], r.mute["s2 site"] = true, true
	r.run(2 * time.Second)
	r.traffic.open("auto", "s1", "site:443", "site").wrote()
	r.run(100 * time.Second)
	if r.selected() != "w1" {
		t.Fatalf("moved at %v: %v", r.movedAt, r.moves)
	}
	r.mute["w1 site"] = true
	r.traffic.open("auto", "w1", "site:443", "site").wrote()
	r.run(4 * time.Minute)
	if len(r.moves) != 2 || r.selected() == "w1" {
		t.Errorf("moved at %v: %v", r.movedAt, r.moves)
	}
}

// Two policies meet a site that does not answer at the same time: one search after the other.
func TestTwoSilentSites(t *testing.T) {
	r := newFreezeRig(t)
	r.policies(t, selector.PolicyConfig{Tag: "auto", Tiers: [][]string{{"s1", "s2"}}},
		selector.PolicyConfig{Tag: "other", Tiers: [][]string{{"s3", "s4"}}})
	r.mute["s1 x"], r.mute["s3 y"] = true, true
	r.run(2 * time.Second)
	r.traffic.open("auto", "s1", "x:443", "x").wrote()
	r.run(3 * time.Second)
	r.traffic.open("other", "s3", "y:443", "y").wrote()
	r.run(time.Minute)
	if len(r.moves) != 2 {
		t.Errorf("moved at %v: %v", r.movedAt, r.moves)
	}
}

// The second of them waits for the search for the first, and not for the pause that an hour of silences made long.
func TestSecondSilentSiteDoesNotWaitLong(t *testing.T) {
	r := newFreezeRig(t)
	r.policies(t, selector.PolicyConfig{Tag: "auto", Tiers: [][]string{{"s1", "s2"}}},
		selector.PolicyConfig{Tag: "other", Tiers: [][]string{{"s3", "s4"}}})
	r.mute["s1 x"], r.mute["s3 y"] = true, true
	push := r.traffic.open("other", "s3", "push:443", "push")
	for at := time.Second; at < time.Hour; at += 20 * time.Second {
		r.run(at)
		push.got(50)
		push.wrote()
	}
	start := r.at()
	r.traffic.open("auto", "s1", "x:443", "x").wrote()
	r.traffic.open("other", "s3", "y:443", "y").wrote()
	r.run(start + 40*time.Second)
	if len(r.moves) != 2 {
		t.Errorf("silent since %v, moved at %v: %v", start, r.movedAt, r.moves)
	}
}

// Connections that end in order, one after another to the same address, are no freeze.
func TestShortConnectionsAreNotSuspect(t *testing.T) {
	r := newFreezeRig(t)
	idle := r.traffic.open("auto", "s1", "api:443", "api")
	idle.wrote()
	idle.got(5000)
	for at := 2 * time.Second; at < time.Hour; at += 8 * time.Second {
		r.run(at)
		c := r.traffic.open("auto", "s1", "api:443", "api")
		c.wrote()
		c.got(3000)
		r.run(at + 5*time.Second)
		c.ended.Store(true) // the server closed it
		r.traffic.remove(c)
	}
	if r.downloads > 0 || len(r.moves) > 0 {
		t.Errorf("%d downloads, moved at %v: %v", r.downloads, r.movedAt, r.moves)
	}
}

// An ordinary download: the first bytes come and then nothing, so the application has nothing to send and no connection
// waits for an answer. What tells is that it gives up after a while and connects to the same address again.
func TestFreezeInTheMiddleOfAnAnswer(t *testing.T) {
	for name, closes := range map[string]bool{"closes the old one": true, "asks whether it is alive": false} {
		r := newFreezeRig(t, "s1")
		for at := 2 * time.Second; at < 40*time.Second && r.selected() == "s1"; at += 10 * time.Second {
			c := r.traffic.open("auto", "s1", "site:443", "site")
			c.wrote()
			r.run(at + 200*time.Millisecond)
			c.got(16 << 10)
			if !closes {
				r.run(at + time.Second)
				c.wrote() // a PING, a WINDOW_UPDATE
			}
			r.run(at + 9900*time.Millisecond)
			if closes {
				r.traffic.remove(c)
			}
			r.run(at + 10*time.Second)
		}
		r.run(time.Minute)
		if len(r.moves) != 1 || r.moves[0].Server != "s2" || r.movedAt[0] > 25*time.Second {
			t.Errorf("%s: moved at %v: %v", name, r.movedAt, r.moves)
		}
	}
}

// The whole network freezes: no server lets a download through, so there is nothing better to move to.
func TestFrozenNetworkMovesNothing(t *testing.T) {
	r := newFreezeRig(t, "s1", "s2", "s3", "s4", "w1")
	r.run(2 * time.Second)
	r.traffic.open("auto", "s1", "video:443", "video").wrote()
	r.run(10 * time.Minute)
	if len(r.moves) > 0 {
		t.Fatalf("moved at %v: %v", r.movedAt, r.moves)
	}
	if r.downloads > 80 {
		t.Errorf("%d downloads in 10 minutes", r.downloads)
	}
}

// A moment without the network: the first download through a healthy server freezes, the second one comes through.
func TestOneFrozenDownloadMovesNothing(t *testing.T) {
	r := newFreezeRig(t, "s1")
	r.run(2 * time.Second)
	r.traffic.open("auto", "s1", "video:443", "video").wrote()
	for r.downloads == 0 {
		r.run(r.at() + 100*time.Millisecond)
	}
	r.freezes["s1"] = false
	r.run(3 * time.Minute)
	if len(r.moves) > 0 {
		t.Fatalf("moved at %v: %v", r.movedAt, r.moves)
	}
}

// Only a connection that went silent within its first bytes, to the same address, not long ago, makes a new one suspect.
func TestRetries(t *testing.T) {
	for name, c := range map[string]struct {
		bytes         int
		silent, after time.Duration // the silence before it closed, and the time until the new one
		to            string
		want          bool
	}{
		"frozen":            {16 << 10, 5 * time.Second, time.Second, "a:443", true},
		"another address":   {16 << 10, 5 * time.Second, time.Second, "b:443", false},
		"a whole download":  {1 << 20, 5 * time.Second, time.Second, "a:443", false},
		"closed at once":    {16 << 10, time.Second, time.Second, "a:443", false},
		"never answered":    {0, 5 * time.Second, time.Second, "a:443", false},
		"a long time after": {16 << 10, 5 * time.Second, 11 * time.Second, "a:443", false},
	} {
		now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
		tr := newTraffic(func() time.Time { return now })
		first := tr.open("auto", "s", "a:443", "a")
		first.wrote()
		if c.bytes > 0 {
			first.got(c.bytes)
		}
		now = now.Add(c.silent)
		tr.remove(first)
		now = now.Add(c.after)
		tr.open("auto", "s", c.to, "")
		if got := tr.retries(); (len(got) == 1) != c.want {
			t.Errorf("%s: %v", name, got)
		}
		if again := tr.retries(); len(again) > 0 {
			t.Errorf("%s: told twice", name)
		}
	}
}

// The checks another policy needs of a server do not ask for the site, and do not put off the check that does.
func TestOtherChecksDoNotPutOffTheProof(t *testing.T) {
	r := newFreezeRig(t)
	r.policies(t, selector.PolicyConfig{Tag: "auto", Tiers: [][]string{{"s1", "s2"}, {"w1"}}},
		selector.PolicyConfig{Tag: "all", Tiers: [][]string{{"s2", "s1"}}, Selected: "s2"})
	r.mute["s1 site"], r.mute["s2 site"] = true, true
	r.run(2 * time.Second)
	r.traffic.open("auto", "s1", "site:443", "site").wrote()
	r.run(20 * time.Second)
	if r.selected() != "w1" {
		t.Fatalf("moved at %v: %v", r.movedAt, r.moves)
	}
	for at := 25 * time.Second; at < 6*time.Minute; at += 15 * time.Second {
		r.run(at)
		r.mute["s2 site"] = at < 3*time.Minute
		w := r.traffic.open("auto", "w1", "site:443", "site")
		w.wrote()
		r.run(at + 100*time.Millisecond)
		w.got(1000)
		r.traffic.remove(w)
		r.handle(selector.ConnStalled{Server: "s2", Since: r.now.Add(-5 * time.Second), Brought: 3 << 20})
	}
	if r.selected() != "s2" {
		t.Errorf("moved at %v: %v, asked %v", r.movedAt, r.moves, r.asked)
	}
}

// An application that polls, and closes its connection itself after a while, costs a check now and then.
func TestPollingCostsLittle(t *testing.T) {
	r := newFreezeRig(t)
	for at := 5 * time.Second; at < 24*time.Hour; at += 10 * time.Second {
		r.run(at)
		c := r.traffic.open("auto", "s1", "api:443", "api")
		c.wrote()
		c.got(2000)
		r.run(at + 4*time.Second)
		r.traffic.remove(c)
	}
	if r.downloads > 155 || len(r.moves) > 0 {
		t.Errorf("%d downloads in a day, moved at %v: %v", r.downloads, r.movedAt, r.moves)
	}
}
