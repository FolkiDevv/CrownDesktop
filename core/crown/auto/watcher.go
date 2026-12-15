package auto

import (
	"context"
	"log"
	"sync"
	"time"

	"ThroneCore/crown/checkconfig"
	"ThroneCore/crown/netwatch"
	"ThroneCore/crown/prober"
	"ThroneCore/crown/regime"
)

const (
	// TimerInterval is how often the network is checked anyway; on the desktop in every network (see the package doc).
	TimerInterval = 15 * time.Minute
	// RecheckDelay is the wait before the second look at an inconclusive or partial result.
	RecheckDelay = 3 * time.Second
)

// Network is the physical network as netwatch tells it.
type Network interface {
	Current() netwatch.Network
	// Subscribe calls f on every change of the default network until unsubscribe is called; f must not block.
	Subscribe(f func(netwatch.Event)) (unsubscribe func())
	Cellular(h netwatch.Handle) bool
}

// ProbeFunc runs one check of network h with the addresses of cfg and gives up when ctx is done. mark is the TUN's
// output mark under auto_redirect on Linux, 0 for none.
type ProbeFunc func(ctx context.Context, h netwatch.Handle, mark uint32, cfg checkconfig.Config) prober.Result

// Options are what a Watcher is built from; a zero field takes the real one.
type Options struct {
	// Network defaults to the process's netwatch.
	Network Network
	// Probe defaults to prober.Probe through a new prober.Physical for every check, stopping at the first blocked
	// address that answers.
	Probe ProbeFunc
	// Config is the configuration of the checks in effect, checkconfig.Store.Current; defaults to checkconfig.Bundled.
	Config func() checkconfig.Config
	// Logf defaults to log.Printf.
	Logf func(format string, args ...any)
	// OnRegimeChange, when set, hears every check whose verdict changed the one followed so far (from "none" before
	// any), outside the watcher's lock: telemetry's regime_change (core/crown/telemetry/connection).
	OnRegimeChange func(from, to string)
}

// Watcher is the «Авто» watcher of one core process; see the package doc. Its methods are safe for concurrent use.
type Watcher struct {
	network Network
	probe   ProbeFunc
	config  func() checkconfig.Config
	logf    func(format string, args ...any)
	// onRegime is Options.OnRegimeChange.
	onRegime func(from, to string)
	// epoch is the zero of the monotonic ms the regime package counts in.
	epoch time.Time

	// syncAccess orders the switches of the core's clash mode; it is taken before access, never under it.
	syncAccess sync.Mutex

	access sync.Mutex
	gate   regime.Gate[netwatch.Handle]
	recent regime.Recent[netwatch.Handle]
	// record is the result in force: the verdict found in its network, or a network not checked yet; nil before any.
	record          *regime.Record[netwatch.Handle]
	mode            *regime.Mode
	modeRevision    int64
	whitelistServer bool
	// core is the running core, nil while none runs; whitelistRules says whether it routes by the whitelist rules.
	core           *Running
	whitelistRules bool
	session        *session
	// selectors are the managed auto-selectors of core as their events told it, by tag; stopSelectors stops hearing
	// them.
	selectors     map[string]*selectorState
	stopSelectors func()
}

// session is one run from «Подключение» to the disconnect; every field is guarded by Watcher.access.
type session struct {
	ctx         context.Context
	cancel      context.CancelFunc
	unsubscribe func()

	// network is the physical network as last reported, 0 while there is none.
	network netwatch.Handle
	// sawNetwork: a physical network was reported in this session; the first one holds without the settle time.
	sawNetwork bool
	// since is when the session saw network arrive.
	since time.Time

	check        *checkRun
	checkNetwork netwatch.Handle
	// lastCheckMs is the start of the last check that was not a retry, nil before one: retries must not hold back a
	// hint.
	lastCheckMs     *int64
	lastCheckAt     time.Time
	lastCheckReason string

	// retry waits to check again after a check without a verdict; retries counts them in a row in this network.
	retry    *time.Timer
	retryGen int
	retries  int

	// hintsInRow counts the hint checks in this network since the result changed or «Авто» moved to the other tier.
	hintsInRow int
	lastTier   *regime.TierSeen[netwatch.Handle]
	// returned is when «Авто» last came back to an ordinary server in returnedNetwork.
	returned        *int64
	returnedNetwork netwatch.Handle
	// hintTimer decides the hints again when time may have changed the answer (hintLaterLocked).
	hintTimer *time.Timer

	// applied is the verdict last applied in this session, for the journal and the hint count.
	applied string
	// lastResult is the last finding of this session's checks with its network: a verdict taken, or NoInternet.
	lastResult     *regime.Record[netwatch.Handle]
	lastResultMs   int64
	lastResultTime time.Time

	// held is the network whose result stays in force during a hold, nil while none runs.
	held *netwatch.Handle
	// heldArrivedMs is when the current network arrived during the hold; a verdict waits HoldSettleMs from it.
	heldArrivedMs int64
	settle        *time.Timer
	settleGen     int
	holdOver      *time.Timer
	holdGen       int
}

// checkRun is one check in flight.
type checkRun struct {
	cancel  context.CancelFunc
	running bool
}

// New makes a Watcher; it watches nothing until StartSession.
func New(o Options) *Watcher {
	w := &Watcher{
		network: o.Network, probe: o.Probe, config: o.Config, logf: o.Logf, epoch: time.Now(), onRegime: o.OnRegimeChange,
	}
	if w.network == nil {
		w.network = systemNetwork{}
	}
	if w.probe == nil {
		w.probe = physicalProbe
	}
	if w.config == nil {
		w.config = checkconfig.Bundled
	}
	if w.logf == nil {
		w.logf = log.Printf
	}
	return w
}

func physicalProbe(ctx context.Context, h netwatch.Handle, mark uint32, cfg checkconfig.Config) prober.Result {
	// A new Physical for every check: it binds to the network's interface as it is now.
	return prober.Probe(ctx, prober.Physical(h, mark), cfg, true)
}

type systemNetwork struct{}

func (systemNetwork) Current() netwatch.Network { return netwatch.Current() }
func (systemNetwork) Subscribe(f func(netwatch.Event)) (unsubscribe func()) {
	return netwatch.Subscribe(f)
}
func (systemNetwork) Cellular(h netwatch.Handle) bool { return netwatch.Cellular(h) }

func (w *Watcher) log(format string, args ...any) { w.logf("crown auto: "+format, args...) }

// monoMs is the monotonic ms the regime package counts in.
func (w *Watcher) monoMs() int64 { return time.Since(w.epoch).Milliseconds() }

func ms(v int64) time.Duration { return time.Duration(v) * time.Millisecond }

// StartSession starts the session: the client goes to «Подключение», before it builds the config. The current
// network is checked at once, so a verdict found before the core starts is the mode it starts in (WantedMode). A
// session already running stays.
func (w *Watcher) StartSession() {
	w.access.Lock()
	defer w.access.Unlock()
	if w.session != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &session{ctx: ctx, cancel: cancel}
	w.session = s
	w.log("watcher started with the session (connecting)")
	// Under access: a change reported meanwhile waits for the first network to be taken.
	s.unsubscribe = w.network.Subscribe(func(e netwatch.Event) { w.onNetwork(s, e.Network) })
	if current := w.network.Current(); current.Handle != 0 {
		w.onNetworkLocked(s, current)
	} else {
		w.log("no physical network, checks wait for one")
	}
	go w.every(s, TimerInterval, w.onTimer)
}

// StopSession ends the session (the disconnect, or a start that failed): the check in flight is cancelled and nothing
// is checked until the next session. The result in force and the recent verdicts stay; the hold ends with the session.
func (w *Watcher) StopSession() {
	w.access.Lock()
	s := w.session
	if s == nil {
		w.access.Unlock()
		return
	}
	w.session = nil
	w.gate.Invalidate()
	if s.check != nil && s.check.running {
		w.log("the session ended, the check in flight is cancelled")
	}
	s.cancel()
	w.cancelRetryLocked(s)
	w.endHoldLocked(s)
	if s.hintTimer != nil {
		s.hintTimer.Stop()
		s.hintTimer = nil
	}
	unsubscribe := s.unsubscribe
	w.access.Unlock()
	unsubscribe()
	w.log("watcher stopped with the session, no checks until the next one")
}

// SetTrafficMode tells the traffic mode (nil: never chosen), its revision, which grows with every choice of the user,
// and whether a server for whitelists is selected by hand. A running core takes the clash mode it asks for now; a
// check in flight that started in another mode or revision is discarded.
func (w *Watcher) SetTrafficMode(mode *regime.Mode, revision int64, whitelistServerSelected bool) {
	w.access.Lock()
	if mode != nil {
		chosen := *mode
		mode = &chosen
	}
	w.mode, w.modeRevision, w.whitelistServer = mode, revision, whitelistServerSelected
	w.access.Unlock()
	w.sync("mode applied")
}

// RequestCheck checks the current network now (the user chose «Авто», or a configuration for whitelists); reason goes
// to the journal. Without a session nothing is checked: the next session checks at its start.
func (w *Watcher) RequestCheck(reason string) {
	w.access.Lock()
	defer w.access.Unlock()
	s := w.session
	if s == nil {
		w.log("check asked for (%s) without a session, the next session checks at its start", reason)
		return
	}
	if s.network == 0 {
		w.log("check asked for (%s), no physical network to check", reason)
		return
	}
	w.startLocked(s, s.network, reason, false)
}

// every calls f every interval until the session ends.
func (w *Watcher) every(s *session, interval time.Duration, f func(*session)) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
			f(s)
		}
	}
}

func (w *Watcher) onTimer(s *session) {
	w.access.Lock()
	defer w.access.Unlock()
	if w.session != s || s.network == 0 {
		return
	}
	w.startLocked(s, s.network, "15-minute timer, every network may be mobile on the desktop", false)
}

func (w *Watcher) onNetwork(s *session, n netwatch.Network) {
	w.access.Lock()
	defer w.access.Unlock()
	w.onNetworkLocked(s, n)
}

// onNetworkLocked takes a new physical network, the same one again, or none.
func (w *Watcher) onNetworkLocked(s *session, n netwatch.Network) {
	if w.session != s || n.Handle == s.network {
		return
	}
	h := n.Handle
	s.network = h
	s.hintsInRow = 0
	s.retries = 0
	w.cancelRetryLocked(s)
	if h == 0 {
		w.gate.Invalidate()
		if s.check != nil {
			s.check.cancel()
			s.check = nil
		}
		// A hold runs on: the result in force stays until a network has held long enough or the hold runs out.
		w.log("no physical network, checks wait for one")
		return
	}
	first := !s.sawNetwork
	reason := "network changed"
	if first {
		reason = "session started"
	}
	s.sawNetwork = true
	s.since = time.Now()
	w.log("physical network %d (%s), cellular %v", h, n.Name, w.network.Cellular(h))
	settle := regime.HoldSettleMs
	if first {
		// The first network of a session holds too, but its verdict, checked or remembered, applies at once.
		settle = 0
	}
	switch w.holdLocked(s, h, settle) {
	case holdNone:
		// A network that comes back keeps its handle, but its check starts over.
		s.lastResult = nil
	case holdBack:
		return
	}
	w.startLocked(s, h, reason, false)
}
