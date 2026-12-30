package crownauto

import (
	"context"
	"errors"
	"net"
	"os"
	"slices"
	"sync"
	"time"

	"ThroneCore/crown/selector"
	"ThroneCore/crown/selector/experience"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/common/interrupt"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing/common"
	E "github.com/sagernet/sing/common/exceptions"
	N "github.com/sagernet/sing/common/network"
	"github.com/sagernet/sing/service"
)

// probeFunc checks a server: the latency of a request through detour to link, or why it failed. It must return by the
// deadline of ctx.
type probeFunc func(ctx context.Context, link string, detour adapter.Outbound) (time.Duration, error)

// hub holds the runners of one box: crown-auto-selectors with the same check settings share one.
type hub struct {
	access  sync.Mutex
	runners map[runnerKey]*runner
	// events go out to the listeners of the box (Listen).
	events events
}

// listen adds the listener f and gives it first the state of every policy of the box now (stateLocked): it may come
// after the runners started, when the events that set that state already went out.
func (h *hub) listen(f func(Event)) (stop func()) {
	id, stop := h.events.listen(f)
	h.access.Lock()
	runners := make([]*runner, 0, len(h.runners))
	for _, r := range h.runners {
		runners = append(runners, r)
	}
	h.access.Unlock()
	for _, r := range runners {
		r.access.Lock()
		h.events.emitTo(id, r.stateLocked())
		r.access.Unlock()
	}
	return stop
}

// runnerKey is what the policies of one machine must share: the check and the numbers of the model.
type runnerKey struct {
	link                    string
	timeout, watch, refresh time.Duration
	tolerance               uint16
}

// hubOf is the hub of the box whose context is ctx; the first crown-auto-selector of the box registers it.
func hubOf(ctx context.Context) *hub {
	if h := service.FromContext[*hub](ctx); h != nil {
		return h
	}
	h := &hub{runners: map[runnerKey]*runner{}}
	service.MustRegister[*hub](ctx, h)
	return h
}

// runner returns the runner for options, a new one on the first call with them.
func (h *hub) runner(ctx context.Context, logger log.ContextLogger, options *Options) *runner {
	key := runnerKey{
		link:      options.URL,
		timeout:   time.Duration(options.Timeout),
		watch:     time.Duration(options.WatchInterval),
		refresh:   time.Duration(options.RefreshInterval),
		tolerance: options.Tolerance,
	}
	h.access.Lock()
	defer h.access.Unlock()
	if r := h.runners[key]; r != nil {
		return r
	}
	params := selector.Params{
		ProbeTimeout:    key.timeout,
		WatchInterval:   key.watch,
		RefreshInterval: key.refresh,
		Tolerance:       time.Duration(key.tolerance) * time.Millisecond,
	}
	r := newRunner(ctx, logger, key.link, params, firstByteURLTest, time.Now)
	r.hub = h
	h.runners[key] = r
	return r
}

// serverStats are the counts of one server the status reports; the model keeps no counts.
type serverStats struct {
	probes, good, failures int
	streak                 int // good results in a row
	dialTotal, dialFail    int
	lastProbe, lastFailure time.Time
	lastError              string
}

type connKey struct{ policy, server string }

// runner drives one selector.Machine: it passes every event to it under one lock and carries out its actions. The
// checks run in goroutines and come back as events; nothing else waits on them.
type runner struct {
	ctx    context.Context
	cancel context.CancelFunc
	logger log.ContextLogger
	link   string
	params selector.Params
	probe  probeFunc
	now    func() time.Time
	// hub hears the events; nil in tests that build a runner alone.
	hub *hub

	access    sync.Mutex
	outbounds []*Outbound
	machine   *selector.Machine
	buildErr  error
	members   map[string]adapter.Outbound
	stats     map[string]*serverStats
	inflight  map[selector.ProbeID]context.CancelFunc
	conns     map[connKey]*interrupt.Group
	// flows are the UDP flows of the plain servers by policy and server: they move instead of closing.
	flows map[connKey]map[*udpFlow]struct{}
	// traffic watches the connections of the plain servers for silence; udpCheck checks a server's UDP.
	traffic  *traffic
	udpCheck udpCheckFunc
	// quicCheck checks whether QUIC passes through a server whose UDP works.
	quicCheck udpCheckFunc
	// download checks a server whose traffic is suspect, site a site that went silent.
	download downloadFunc
	site     siteFunc
	// forUDP is the server for UDP of each policy last logged.
	forUDP map[string]string
	timer  *time.Timer
	nextAt time.Time
	// last is the time of the last event: the clock the machine sees never stands still (clock).
	last time.Time
	// results counts the checks that came back, for the status's rounds.
	results      int
	offlineSince time.Time
	refs         int
	running      bool
	closed       bool
	// sourced: the network comes from a NetworkSource, not from InterfaceUpdated.
	sourced     bool
	unsubscribe func()
	// view is what the selectors remember of their servers (Learn), in place of network, where they are now
	// (PlacedSource); nil without it. source gives them.
	view    *experience.View
	place   string
	network uint64
	source  NetworkSource
	// arrivedAt is when they came to it: its name is looked at again every placeEvery for placeSettles. lookedAt is the
	// last look.
	arrivedAt, lookedAt time.Time
	// ahead is the handle of the network run passed on before the source did: its event may be on the way.
	ahead uint64
	// pending are the events of the event in hand, for the hub once the machine is done with it.
	pending []Event
}

func newRunner(ctx context.Context, logger log.ContextLogger, link string, params selector.Params, probe probeFunc, now func() time.Time) *runner {
	ctx, cancel := context.WithCancel(ctx)
	return &runner{
		ctx:       ctx,
		cancel:    cancel,
		logger:    logger,
		link:      link,
		params:    params,
		probe:     probe,
		now:       now,
		members:   map[string]adapter.Outbound{},
		stats:     map[string]*serverStats{},
		inflight:  map[selector.ProbeID]context.CancelFunc{},
		conns:     map[connKey]*interrupt.Group{},
		flows:     map[connKey]map[*udpFlow]struct{}{},
		traffic:   newTraffic(now),
		udpCheck:  dnsUDPCheck,
		quicCheck: quicCheck,
		download:  downloadCheck,
		site:      handshakeCheck,
		forUDP:    map[string]string{},
	}
}

// add takes the policy of o; every policy is added before the first start.
func (r *runner) add(o *Outbound) {
	r.access.Lock()
	r.outbounds = append(r.outbounds, o)
	r.access.Unlock()
}

// start builds the machine over every policy added, on the first call, and counts o as running. members are o's
// servers.
func (r *runner) start(o *Outbound, members map[string]adapter.Outbound) error {
	r.access.Lock()
	defer r.access.Unlock()
	if r.closed {
		return E.New("crown-auto-selector: started after close")
	}
	for tag, member := range members {
		r.members[tag] = member
	}
	r.refs++
	if r.machine != nil || r.buildErr != nil {
		return r.buildErr
	}
	config := selector.Config{Params: r.params, Latencies: map[string]time.Duration{}}
	for _, policy := range r.outbounds {
		config.Policies = append(config.Policies, policy.policyConfig())
		for _, entry := range policy.options.Warm {
			if entry.RTT > 0 {
				config.Latencies[entry.Tag] = time.Duration(entry.RTT) * time.Millisecond
			} else {
				config.Failed = append(config.Failed, entry.Tag)
			}
		}
	}
	r.learnLocked(&config)
	r.machine, r.buildErr = selector.New(config)
	return r.buildErr
}

// learnLocked gives config what the selectors remember, when they learn (Learn).
func (r *runner) learnLocked(config *selector.Config) {
	var memory *experience.Memory
	names, policies, traits := map[string]string{}, map[string]string{}, map[string][]string{}
	for _, policy := range r.outbounds {
		if policy.options.memory == nil {
			continue
		}
		memory, policies[policy.Tag()] = policy.options.memory, policy.options.name
		for _, tag := range policy.options.Outbounds {
			names[tag], traits[tag] = policy.options.servers[tag].name, policy.options.servers[tag].traits
		}
	}
	if memory == nil {
		return
	}
	r.view = memory.View(names, policies)
	for _, policy := range r.outbounds {
		r.view.Hold(policy.Tag(), policy.pinned != "")
	}
	config.Experience, config.Traits = r.view, traits
}

// The addresses of a new network come up within placeSettles, mostly.
const placeEvery, placeSettles = time.Second, 10 * time.Second

// enterLocked: the device is in place of network now.
func (r *runner) enterLocked(place string, network uint64) {
	if r.view == nil {
		return
	}
	r.lookedAt = r.clock()
	r.place, r.network = place, network
	r.view.Enter(place)
	// The live checks read it. The name itself stays out of the log, which people send to support: it tells the same
	// network again.
	switch o := r.outbounds[0]; {
	case place == "":
		o.logger.Info("crown-auto-selector: this network cannot be told again, nothing is learned here")
	case r.view.Known():
		o.logger.Info("crown-auto-selector: learning in a network it was in before")
	default:
		o.logger.Info("crown-auto-selector: learning in a new network")
	}
}

// networkEvent passes e of source on, after the place it is about.
func (r *runner) networkEvent(source NetworkSource, e NetworkEvent) {
	place, network := placeOf(source)
	r.access.Lock()
	ahead := r.ahead
	r.ahead = 0
	if e == NetworkChanged && ahead != 0 && network == ahead {
		r.access.Unlock()
		return
	}
	after := r.movedLocked(place, network, e)
	r.access.Unlock()
	for _, f := range after {
		f()
	}
}

// movedLocked passes e on, after the network it is about.
func (r *runner) movedLocked(place string, network uint64, e NetworkEvent) []func() {
	ev := e.event()
	if e == NetworkBack && r.view != nil {
		switch {
		case network == r.network && place != r.place:
			// With the address that names it. It is one arrival: a return and then the name would check every server twice.
			ev = selector.Returned{}
		case network != 0 && network != r.network:
			ev = selector.NetworkChanged{} // its loss and the change before it were not heard here
		}
	}
	if e != NetworkLost {
		r.arrivedAt = r.clock()
	}
	switch _, changed := ev.(selector.NetworkChanged); ev.(type) {
	case selector.NetworkChanged, selector.Woke, selector.Returned:
		same := !changed && network == r.network
		r.enterLocked(place, network)
		r.explainLocked(same)
	}
	return r.handleLocked(ev)
}

// explainLocked: the reason of the last switch is told only while it is true of the network the device is in now. same: it
// is the one from before, under this name or another. Then what the servers did stays true, and what the memory said under
// each name of which it says so too (whyLocked): a better name may follow this one.
func (r *runner) explainLocked(same bool) {
	if r.view == nil {
		return
	}
	now := r.clock()
	for _, o := range r.outbounds {
		if !same {
			o.lastSwitchReason = ""
		}
		o.unexplained = o.lastSwitchReason == string(selector.ReasonKnown) &&
			!slices.Contains(r.view.Pick(o.Tag(), now), r.machine.Selected(o.Tag()))
	}
}

// whyLocked is the reason of the last switch of o, where there is one to tell. The machine may act on the records of the
// name before for a moment longer, so whether the server that was left stalled here is asked now.
func (r *runner) whyLocked(o *Outbound) string {
	if o.unexplained || o.lastSwitchReason == string(selector.ReasonSteadier) && !r.view.Stalls(o.left, r.now()) {
		return ""
	}
	return o.lastSwitchReason
}

// placedLocked passes a better name of the network the selectors are in on (PlacedSource). A name of another network
// waits for its event, and one that comes while there is none waits for its return.
func (r *runner) placedLocked() []func() {
	r.lookedAt = r.clock()
	if r.view == nil || r.source == nil || !r.offlineSince.IsZero() {
		return nil
	}
	return r.renamedLocked(placeOf(r.source))
}

// renamedLocked passes place on when it is a better name of the network the selectors are in on.
func (r *runner) renamedLocked(place string, network uint64) []func() {
	if network != r.network || place == r.place {
		return nil
	}
	r.enterLocked(place, network)
	r.arrivedAt = r.lookedAt // a better one may follow
	r.explainLocked(true)
	return r.handleLocked(selector.Placed{})
}

// run starts the events: the first Tick, the network input and the timer. Only the first call does anything.
func (r *runner) run() {
	r.access.Lock()
	if r.running || r.closed || r.machine == nil {
		r.access.Unlock()
		return
	}
	r.running = true
	r.timer = time.AfterFunc(time.Hour, func() { r.handle(selector.Tick{}) })
	r.timer.Stop()
	source := currentNetworkSource()
	r.sourced = source != nil
	if source != nil {
		r.source, r.arrivedAt = source, r.clock()
		r.enterLocked(placeOf(source))
	}
	r.access.Unlock()

	unsubscribe := func() {}
	if source != nil {
		// Events come one at a time from the source; handle is short and never waits on the network.
		unsubscribe = source.Subscribe(func(e NetworkEvent) { r.networkEvent(source, e) })
	}
	r.access.Lock()
	if r.closed {
		r.access.Unlock()
		unsubscribe()
		return
	}
	r.unsubscribe = unsubscribe
	var after []func()
	if source != nil && r.view != nil {
		// The network, or its name, may have changed before Subscribe. The first checks are of the one the device is in,
		// and do not start twice. A loss of it since is told by its own event.
		place, network := placeOf(source)
		if network != 0 && network != r.network {
			r.ahead = network
			after = r.movedLocked(place, network, NetworkChanged)
		} else if r.offlineSince.IsZero() {
			after = r.renamedLocked(place, network)
		}
	}
	after = append(after, r.handleLocked(selector.Tick{})...)
	r.access.Unlock()
	for _, f := range after {
		f()
	}
	r.syncPreferred()
	go r.watchTraffic()
	if source != nil && !source.Available() {
		r.handle(selector.NetworkLost{})
	}
}

// syncPreferred gives the machine the preferences set between its build and its first event.
func (r *runner) syncPreferred() {
	r.access.Lock()
	var after []func()
	for _, o := range r.outbounds {
		if p, ok := r.machine.Snapshot().Policy(o.Tag()); ok && p.Preferred != o.preferred {
			after = append(after, r.handleLocked(selector.PreferTier{Policy: o.Tag(), Tier: o.preferred})...)
		}
	}
	r.access.Unlock()
	for _, f := range after {
		f()
	}
}

// release counts o as stopped; the last one stops the runner: no timer, no check in flight, no subscription.
func (r *runner) release() {
	r.access.Lock()
	r.refs--
	if r.refs > 0 || r.closed {
		r.access.Unlock()
		return
	}
	r.closed = true
	r.cancel()
	if r.timer != nil {
		r.timer.Stop()
	}
	for id, cancel := range r.inflight {
		cancel()
		delete(r.inflight, id)
	}
	unsubscribe := r.unsubscribe
	r.unsubscribe = nil
	r.access.Unlock()
	if unsubscribe != nil {
		unsubscribe()
	}
}

// handle passes ev to the machine and carries out its actions. What may take long (closing connections, the cache
// file) runs after the lock.
func (r *runner) handle(ev selector.Event) {
	r.access.Lock()
	var after []func()
	if _, tick := ev.(selector.Tick); tick {
		after = r.placedLocked()
	}
	after = append(after, r.handleLocked(ev)...)
	r.access.Unlock()
	for _, f := range after {
		f()
	}
}

// recheck checks every server again (selector.Recheck), unless there is no network.
func (r *runner) recheck() {
	r.access.Lock()
	var after []func()
	if r.offlineSince.IsZero() {
		after = r.handleLocked(selector.Recheck{})
	}
	r.access.Unlock()
	for _, f := range after {
		f()
	}
}

// interfaceUpdated passes sing-box's word on the interfaces on as NetworkChanged: only without a NetworkSource, and
// only from the first crown-auto-selector of the runner, so one update is one event.
func (r *runner) interfaceUpdated(o *Outbound) {
	r.access.Lock()
	forward := !r.sourced && len(r.outbounds) > 0 && r.outbounds[0] == o
	r.access.Unlock()
	if forward {
		r.handle(selector.NetworkChanged{})
	}
}

func (r *runner) handleLocked(ev selector.Event) (after []func()) {
	if r.machine == nil || r.closed || !r.running {
		return nil
	}
	now := r.clock()
	switch ev.(type) {
	case selector.NetworkLost, selector.NetworkBack, selector.NetworkChanged, selector.Woke, selector.Returned:
		r.traffic.forgetQUIC(now)
	}
	switch ev.(type) {
	case selector.NetworkLost:
		if r.offlineSince.IsZero() {
			r.offlineSince = now
		}
	case selector.NetworkBack:
		r.offlineSince = time.Time{}
	case selector.Recheck:
		// The machine's own test (Machine.Handle, Recheck): it starts over unless online with every policy silent.
		if snap := r.machine.Snapshot(); snap.Offline || slices.ContainsFunc(snap.Policies, func(p selector.PolicyStatus) bool { return p.State != selector.Silent }) {
			for _, stats := range r.stats {
				stats.streak = 0 // the model starts every server over
			}
		}
	case selector.NetworkChanged, selector.Woke, selector.Returned:
		r.offlineSince = time.Time{}
		for _, stats := range r.stats {
			stats.streak = 0 // the model starts every server over
		}
	}
	// What a UDP check or a stall changed goes to the log: the stand's measurements (#207) read it.
	switch e := ev.(type) {
	case selector.UDPChecked:
		before, _ := r.machine.Snapshot().Server(e.Server)
		defer func() {
			if status, _ := r.machine.Snapshot().Server(e.Server); status.UDP != before.UDP && len(r.outbounds) > 0 {
				o, flag := r.outbounds[0], status.UDP.String()
				after = append(after, func() { o.logger.Info("crown-auto-selector: UDP through ", e.Server, ": ", flag) })
			}
		}()
	}
	actions := r.machine.Handle(now, ev)
	if _, named := ev.(selector.Placed); named { // the model starts every server over when none has answered yet
		for tag, stats := range r.stats {
			if r.machine.State(tag) == selector.Untested {
				stats.streak = 0
			}
		}
	}
	for _, action := range actions {
		switch a := action.(type) {
		case selector.Probe:
			r.startProbe(a, now)
		case selector.Cancel:
			if cancel := r.inflight[a.ID]; cancel != nil {
				cancel()
				delete(r.inflight, a.ID)
			}
		case selector.Select:
			o := r.policy(a.Policy)
			if o == nil {
				continue
			}
			o.switched(now, a, r.view != nil)
			r.pending = append(r.pending, r.selectedEvent(o, a))
			// Plain strings only: sing's format.ToString panics on named types (selector.Reason, NotifyKind).
			// The line of auto-selector («auto-selector: tcp A -> B (why)»), under the policy's own tag: the
			// measurements of the stand (#203) read both types by it.
			o.unproven = r.view != nil && r.machine.State(a.Server) != selector.Working
			store := !o.unproven
			after = append(after, func() {
				o.logger.Info("auto-selector: tcp ", a.From, " -> ", a.Server, " (", string(a.Reason), ")")
				if store {
					o.storeSelected(a.Server)
				}
			})
		case selector.CloseConns:
			conns, o := r.conns[connKey{a.Policy, a.Server}], r.policy(a.Policy)
			// The server the user pinned answers, so the application would only connect through it again.
			if a.TCPOnly && o != nil && o.pinned == a.Server {
				continue
			}
			var flows []*udpFlow
			if !a.TCPOnly {
				flows = r.flowsLocked(a.Policy, a.Server)
			}
			after = append(after, func() {
				if o != nil {
					o.logger.Info("auto-selector: closing the connections of ", a.Server)
				}
				if conns != nil {
					conns.Interrupt(false)
				}
				// UDP flows open again through the server for UDP; each move may wait on its dial.
				for _, f := range flows {
					go f.move(a.Server, true)
				}
			})
		case selector.MoveUDP:
			o := r.policy(a.Policy)
			flows := r.flowsLocked(a.Policy, a.Server)
			// The model asks again after every failed check: nothing to do when nothing is there, or when no other
			// server takes the UDP flows.
			if len(flows) == 0 || r.machine.ForUDP(a.Policy) == a.Server {
				continue
			}
			after = append(after, func() {
				if o != nil {
					o.logger.Info("auto-selector: the UDP of ", a.Server, " is broken: moving its UDP flows")
				}
				for _, f := range flows {
					go f.move(a.Server, false)
				}
			})
		case selector.CheckUDP:
			r.startUDPCheck(a, now)
		case selector.CheckDownload:
			r.startDownload(a, now)
		case selector.CheckSite:
			r.startSiteCheck(a, now)
		case selector.Notify:
			if o := r.policy(a.Policy); o != nil {
				after = append(after, func() { o.logger.Info("auto-selector: ", string(a.Kind), " ", a.Tier) })
				if kind, ok := notifyKinds[a.Kind]; ok {
					r.pending = append(r.pending, Event{Policy: o.Tag(), Kind: kind, Pinned: o.pinned != "", Tier: a.Tier})
				}
			}
		}
	}
	after = append(after, r.provenLocked()...)
	r.flushEventsLocked()
	after = append(after, r.udpChoicesLocked()...)
	r.scheduleLocked(now)
	return after
}

// provenLocked stores the selections the memory gave that have answered since.
func (r *runner) provenLocked() (after []func()) {
	for _, o := range r.outbounds {
		if !o.unproven {
			continue
		}
		if tag := r.machine.Selected(o.Tag()); r.machine.State(tag) == selector.Working {
			o.unproven = false
			after = append(after, func() { o.storeSelected(tag) })
		}
	}
	return after
}

// udpChoicesLocked logs the policies whose server for UDP changed, in the form of auto-selector's line.
func (r *runner) udpChoicesLocked() []func() {
	var after []func()
	for _, o := range r.outbounds {
		tag := r.machine.ForUDP(o.Tag())
		from, known := r.forUDP[o.Tag()]
		r.forUDP[o.Tag()] = tag
		if !known || from == tag {
			continue
		}
		after = append(after, func() { o.logger.Info("auto-selector: udp ", from, " -> ", tag, " (udp)") })
	}
	return after
}

// startUDPCheck runs a UDP check of a server; the result comes back as UDPChecked, started at now. Whether QUIC passes
// too stays here (traffic.noQUIC): the machine moves UDP flows to a server for UDP, and QUIC has TCP to go to.
func (r *runner) startUDPCheck(a selector.CheckUDP, now time.Time) {
	detour := r.members[a.Server]
	ctx, cancel := context.WithTimeout(r.ctx, a.Timeout)
	go func() {
		defer cancel()
		var err error
		quic := make(chan error, 1)
		if detour == nil || !common.Contains(detour.Network(), N.NetworkUDP) {
			err = E.New("no UDP through ", a.Server)
		} else {
			go func() { quic <- r.quicCheck(ctx, detour) }()
			err = r.udpCheck(ctx, detour)
		}
		if err != nil && r.ctx.Err() != nil {
			return // stopped
		}
		r.handle(selector.UDPChecked{Server: a.Server, Works: err == nil, Started: now})
		if err != nil {
			return // the silence of the QUIC check says no more
		}
		passes := <-quic == nil
		if r.ctx.Err() == nil && r.traffic.setQUIC(a.Server, passes, now) {
			if o := r.first(); o != nil {
				o.logger.Info("crown-auto-selector: QUIC through ", a.Server, ": ", map[bool]string{true: "works", false: "does not pass, its flows are refused"}[passes])
			}
		}
	}()
}

// startDownload checks a server with a download; the result comes back as DownloadChecked, started at now.
func (r *runner) startDownload(a selector.CheckDownload, now time.Time) {
	detour := r.members[a.Server]
	r.traffic.startCheck(a.Server)
	ctx, cancel := context.WithTimeout(r.ctx, a.Timeout)
	go func() {
		defer cancel()
		found := selector.DownloadUnknown
		if detour != nil {
			found = r.download(ctx, detour, a)
		}
		if r.ctx.Err() != nil {
			return // stopped
		}
		if o := r.first(); o != nil {
			o.logger.Info("crown-auto-selector: a download through ", a.Server, ": ", found.String())
		}
		r.handle(selector.DownloadChecked{Server: a.Server, Found: found, Started: now})
	}()
}

// startSiteCheck asks a site through a server; the result comes back as SiteChecked, started at now. The log does not name
// the site.
func (r *runner) startSiteCheck(a selector.CheckSite, now time.Time) {
	detour := r.members[a.Server]
	ctx, cancel := context.WithTimeout(r.ctx, a.Timeout)
	go func() {
		defer cancel()
		found := selector.DownloadUnknown
		if detour != nil {
			found = r.site(ctx, detour, a.Host)
		}
		if r.ctx.Err() != nil {
			return // stopped
		}
		silent := found == selector.DownloadFroze
		if o := r.first(); o != nil {
			o.logger.Info("crown-auto-selector: a site that went silent through ", a.Server, ": ", map[bool]string{true: "does not answer", false: "answers a new connection"}[silent])
		}
		r.handle(selector.SiteChecked{Server: a.Server, Policy: a.Policy, Host: a.Host, Silent: silent, Answered: found == selector.DownloadCame, Started: now})
	}()
}

// first is the first crown-auto-selector of the runner, whose log the words on a server go to.
func (r *runner) first() *Outbound {
	r.access.Lock()
	defer r.access.Unlock()
	if len(r.outbounds) == 0 {
		return nil
	}
	return r.outbounds[0]
}

// Keep the regular scan even when a pending request merits one extra look
// between ticks. A write just after that look must not delay the next scan.
func (r *runner) watchTraffic() {
	ticker := time.NewTicker(r.traffic.every)
	defer ticker.Stop()
	var early <-chan time.Time
	for {
		regular := false
		select {
		case <-r.ctx.Done():
			return
		case <-ticker.C:
			regular = true
		case <-early:
		}
		early = nil
		for _, a := range r.traffic.answers() {
			r.handle(a)
		}
		for _, a := range r.traffic.retries() {
			r.handle(a)
		}
		for _, a := range r.traffic.silentSites() {
			r.handle(a)
		}
		stalls, next := r.traffic.scanStalls()
		if regular && next < r.traffic.every {
			// A step of the clock late rather than a hair early: an early look would leave the wait to the next tick.
			early = time.After(next + clockStep)
		}
		for _, st := range stalls {
			if !st.again {
				r.logStall(st.ConnStalled)
			}
			r.handle(st.ConnStalled)
		}
	}
}

// logStall writes a new silence to the log; a flow that still waits is not written again.
func (r *runner) logStall(e selector.ConnStalled) {
	if o := r.first(); o != nil {
		elapsed := r.traffic.now().Sub(e.Since).Truncate(min(time.Second, r.traffic.after))
		o.logger.Info("crown-auto-selector: traffic through ", e.Server, " has had no answer for ", elapsed.String(),
			map[bool]string{true: " (UDP)", false: ""}[e.UDP])
	}
}

// addFlow keeps a UDP flow of policy through server; one that opened on a server that failed or lost its UDP
// meanwhile moves at once.
func (r *runner) addFlow(policy, server string, f *udpFlow) {
	r.access.Lock()
	defer r.access.Unlock()
	r.keepFlowLocked(policy, server, f)
}

func (r *runner) keepFlowLocked(policy, server string, f *udpFlow) {
	key := connKey{policy, server}
	if r.flows[key] == nil {
		r.flows[key] = map[*udpFlow]struct{}{}
	}
	r.flows[key][f] = struct{}{}
	if move, close := r.misplacedLocked(f.group, server); move {
		go f.move(server, close)
	}
}

// dropFlow forgets a closed flow.
func (r *runner) dropFlow(policy, server string, f *udpFlow) {
	r.access.Lock()
	defer r.access.Unlock()
	r.dropFlowLocked(policy, server, f)
}

func (r *runner) dropFlowLocked(policy, server string, f *udpFlow) {
	key := connKey{policy, server}
	delete(r.flows[key], f)
	if len(r.flows[key]) == 0 {
		delete(r.flows, key)
	}
}

// moveFlow keeps a flow that moved under its new server.
func (r *runner) moveFlow(policy, from, to string, f *udpFlow) {
	r.access.Lock()
	defer r.access.Unlock()
	r.dropFlowLocked(policy, from, f)
	r.keepFlowLocked(policy, to, f)
}

func (r *runner) flowsLocked(policy, server string) []*udpFlow {
	var list []*udpFlow
	for f := range r.flows[connKey{policy, server}] {
		list = append(list, f)
	}
	return list
}

// scheduleLocked sets the timer to the machine's next Tick.
func (r *runner) scheduleLocked(now time.Time) {
	at, ok := r.machine.Next()
	// The next look at the name (placedLocked), the last one a little before the selector stops taking it.
	if last := r.arrivedAt.Add(placeSettles - placeEvery/10); r.view != nil && r.lookedAt.Before(last) {
		look := r.lookedAt.Add(placeEvery)
		if look.After(last) {
			look = last
		}
		if !ok || look.Before(at) {
			at, ok = look, true
		}
	}
	if !ok {
		r.nextAt = time.Time{}
		r.timer.Stop()
		return
	}
	r.nextAt = at
	r.timer.Reset(max(at.Sub(now), 0))
}

func (r *runner) startProbe(a selector.Probe, now time.Time) {
	detour := r.members[a.Server]
	ctx, cancel := context.WithTimeout(r.ctx, a.Timeout)
	r.inflight[a.ID] = cancel
	go func() {
		var (
			latency time.Duration
			err     error
		)
		if detour == nil {
			err = E.New("outbound not found: ", a.Server)
		} else {
			latency, err = r.probe(ctx, r.link, detour)
		}
		cancel()
		r.finishProbe(a.ID, a.Server, latency, err)
	}()
}

// finishProbe reports a check that came back; one cancelled meanwhile is dropped.
func (r *runner) finishProbe(id selector.ProbeID, server string, latency time.Duration, err error) {
	r.access.Lock()
	if _, wanted := r.inflight[id]; !wanted {
		r.access.Unlock()
		return
	}
	delete(r.inflight, id)
	r.results++
	// Counted when the result comes back, as auto-selector does: the client's telemetry reads Probes against
	// LastOK and LastFailure.
	stats := r.stat(server)
	stats.probes++
	stats.lastProbe = r.clock()
	if err == nil {
		stats.good++
		stats.streak++
	} else {
		stats.streak = 0
		stats.failures++
		stats.lastFailure = r.clock()
		stats.lastError = err.Error()
	}
	after := r.handleLocked(selector.ProbeDone{ID: id, OK: err == nil, Latency: latency})
	r.checkedLocked(server, latency, err)
	r.access.Unlock()
	for _, f := range after {
		f()
	}
}

// clock is the time of an event, under access: later than the last one by at least a microsecond. The model orders
// events by their times (a result after a failure, a check from before a change), and the clock of Windows can give
// two events in a row the same time.
func (r *runner) clock() time.Time {
	t := r.now()
	if !t.After(r.last) {
		t = r.last.Add(time.Microsecond)
	}
	r.last = t
	return t
}

// stamp is clock for a caller without the lock: when a dial begins.
func (r *runner) stamp() time.Time {
	r.access.Lock()
	defer r.access.Unlock()
	return r.clock()
}

// pick is the server a connection of policy goes through, not one of tried: the first attempt (retry false) takes the
// pinned server while it is not down (for UDP, while its UDP is not broken either), else the selection (for UDP,
// Machine.ForUDP); a retry takes the server for UDP for UDP, else Machine.Fallback. "" when there is none.
func (r *runner) pick(o *Outbound, udp bool, tried []string, retry bool) string {
	r.access.Lock()
	defer r.access.Unlock()
	return r.pickLocked(o, udp, tried, retry)
}

// pickLocked is pick under r.access. For UDP it never gives a server without UDP: the router rejects such a flow.
func (r *runner) pickLocked(o *Outbound, udp bool, tried []string, retry bool) string {
	skip := tried
	if udp {
		skip = slices.Clone(tried)
		for _, tag := range o.options.Outbounds {
			if member := r.members[tag]; member != nil && !common.Contains(member.Network(), N.NetworkUDP) {
				skip = append(skip, tag)
			}
		}
	}
	if r.machine == nil {
		for _, tag := range o.options.Outbounds {
			if !contains(skip, tag) {
				return tag
			}
		}
		return ""
	}
	if retry {
		if forUDP := r.machine.ForUDP(o.Tag()); udp && !contains(skip, forUDP) {
			if status, _ := r.machine.Snapshot().Server(forUDP); status.UDP != selector.UDPBroken {
				return forUDP
			}
		}
		return r.fallbackLocked(o, udp, skip)
	}
	choice := r.machine.Selected(o.Tag())
	if udp {
		choice = r.machine.ForUDP(o.Tag())
	}
	if o.pinned != "" {
		if status, ok := r.machine.Snapshot().Server(o.pinned); ok && status.State != selector.Down &&
			!(udp && status.UDP == selector.UDPBroken) {
			choice = o.pinned
		}
	}
	if contains(skip, choice) {
		return r.fallbackLocked(o, udp, skip)
	}
	return choice
}

// fallbackLocked is Machine.Fallback without skip; for UDP, a server whose UDP is known broken only when no other is
// left.
func (r *runner) fallbackLocked(o *Outbound, udp bool, skip []string) string {
	if udp {
		broken := slices.Clone(skip)
		for _, status := range r.machine.Snapshot().Servers {
			if status.UDP == selector.UDPBroken {
				broken = append(broken, status.Tag)
			}
		}
		if tag := r.machine.Fallback(o.Tag(), broken...); tag != "" {
			return tag
		}
	}
	return r.machine.Fallback(o.Tag(), skip...)
}

// misplaced is misplacedLocked under r.access.
func (r *runner) misplaced(o *Outbound, server string) (move, close bool) {
	r.access.Lock()
	defer r.access.Unlock()
	return r.misplacedLocked(o, server)
}

// udpBroken reports whether the UDP of server is known broken.
func (r *runner) udpBroken(server string) bool {
	r.access.Lock()
	defer r.access.Unlock()
	if r.machine == nil {
		return false
	}
	status, _ := r.machine.Snapshot().Server(server)
	return status.UDP == selector.UDPBroken
}

// misplacedLocked reports whether a UDP flow of o through server is to move now: another server takes the UDP flows,
// and the server failed (close) or its UDP is broken. It covers a flow kept after the MoveUDP or CloseConns of its
// server went out. While no other server is there, the flow stays.
func (r *runner) misplacedLocked(o *Outbound, server string) (move, close bool) {
	if r.machine == nil {
		return false, false
	}
	status, ok := r.machine.Snapshot().Server(server)
	if !ok || r.machine.ForUDP(o.Tag()) == server {
		return false, false
	}
	return status.State == selector.Down || status.UDP == selector.UDPBroken, status.State == selector.Down
}

// dialed counts a dial through server; a failed one is a bad result for it (started: when the dial began).
func (r *runner) dialed(server string, started time.Time, err error) {
	r.access.Lock()
	stats := r.stat(server)
	stats.dialTotal++
	if err == nil {
		r.access.Unlock()
		return
	}
	stats.dialFail++
	stats.streak = 0
	stats.lastError = err.Error()
	stats.lastFailure = r.clock()
	after := r.handleLocked(selector.DialFailed{Server: server, Started: started, TimedOut: dialTimedOut(err)})
	r.access.Unlock()
	for _, f := range after {
		f()
	}
}

// dialTimedOut: the dial ran out of time (the connect timeout of sing-box, a deadline) instead of being refused or
// reset. In a stall of the whole path every dial does: such a failure needs a proof from another server (#219).
func dialTimedOut(err error) bool {
	var netErr net.Error
	return errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) ||
		(errors.As(err, &netErr) && netErr.Timeout())
}

// conns is the set of connections of policy through server.
func (r *runner) connsOf(policy, server string) *interrupt.Group {
	r.access.Lock()
	defer r.access.Unlock()
	key := connKey{policy, server}
	g := r.conns[key]
	if g == nil {
		g = interrupt.NewGroup()
		r.conns[key] = g
	}
	return g
}

func (r *runner) stat(server string) *serverStats {
	s := r.stats[server]
	if s == nil {
		s = &serverStats{}
		r.stats[server] = s
	}
	return s
}

func (r *runner) policy(tag string) *Outbound {
	for _, o := range r.outbounds {
		if o.Tag() == tag {
			return o
		}
	}
	return nil
}

func contains(list []string, tag string) bool {
	for _, item := range list {
		if item == tag {
			return true
		}
	}
	return false
}
