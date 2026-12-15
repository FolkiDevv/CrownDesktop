package auto

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"ThroneCore/crown/checkconfig"
	"ThroneCore/crown/netwatch"
	"ThroneCore/crown/overlay"
	"ThroneCore/crown/prober"
	"ThroneCore/crown/regime"
	"ThroneCore/crown/selector/crownauto"
)

// The tests run in a synctest bubble: time is fake and moves only when every goroutine of the bubble waits, so a
// time.Sleep in a test is a step of the fake clock, never a real wait.

const (
	netA netwatch.Handle = 1
	netB netwatch.Handle = 2
	netC netwatch.Handle = 3
)

var (
	auto      = regime.ModeAuto
	smart     = regime.ModeSmart
	whitelist = regime.ModeWhitelist
)

// fakeNetwork is netwatch with networks the test switches.
type fakeNetwork struct {
	mu          sync.Mutex
	current     netwatch.Network
	subscribers map[int]func(netwatch.Event)
	last        int
}

func (n *fakeNetwork) Current() netwatch.Network {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.current
}

func (n *fakeNetwork) Subscribe(f func(netwatch.Event)) func() {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.subscribers == nil {
		n.subscribers = map[int]func(netwatch.Event){}
	}
	n.last++
	id := n.last
	n.subscribers[id] = f
	return func() {
		n.mu.Lock()
		defer n.mu.Unlock()
		delete(n.subscribers, id)
	}
}

func (n *fakeNetwork) Cellular(h netwatch.Handle) bool { return h == netC }

func (n *fakeNetwork) subscribed() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return len(n.subscribers)
}

// set makes h the default network (0: none) and tells the subscribers, as netwatch does from its goroutine.
func (n *fakeNetwork) set(h netwatch.Handle) {
	n.mu.Lock()
	previous := n.current
	n.current = netwatch.Network{}
	if h != 0 {
		n.current = netwatch.Network{Handle: h, Name: fmt.Sprintf("eth%d", h), Index: int(h)}
	}
	event := netwatch.Event{Previous: previous, Network: n.current}
	var subscribers []func(netwatch.Event)
	for _, f := range n.subscribers {
		subscribers = append(subscribers, f)
	}
	n.mu.Unlock()
	for _, f := range subscribers {
		f(event)
	}
}

// answer is how a network answers a check: after delay, or once release is closed, with result.
type answer struct {
	result  prober.Result
	delay   time.Duration
	release chan struct{}
}

type probeCall struct {
	network netwatch.Handle
	mark    uint32
	// at is the fake time since the start of the test.
	at        time.Duration
	cancelled bool
}

// fakeProber answers checks as the test set the networks up.
type fakeProber struct {
	mu      sync.Mutex
	start   time.Time
	answers map[netwatch.Handle]answer
	calls   []probeCall
}

func (p *fakeProber) set(h netwatch.Handle, a answer) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.answers[h] = a
}

func (p *fakeProber) probe(ctx context.Context, h netwatch.Handle, mark uint32, cfg checkconfig.Config) prober.Result {
	if len(cfg.ProbesAllowed) == 0 {
		panic("no configuration of the checks")
	}
	p.mu.Lock()
	a, ok := p.answers[h]
	index := len(p.calls)
	p.calls = append(p.calls, probeCall{network: h, mark: mark, at: time.Since(p.start)})
	p.mu.Unlock()
	if !ok {
		a = answer{result: noInternet}
	}
	cancelled := func() prober.Result {
		p.mu.Lock()
		p.calls[index].cancelled = true
		p.mu.Unlock()
		return prober.Result{Allowed: []regime.ProbeOutcome{regime.Skipped}, Blocked: []regime.ProbeOutcome{regime.Skipped}}
	}
	if a.delay > 0 {
		timer := time.NewTimer(a.delay)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
			return cancelled()
		}
	}
	if a.release != nil {
		select {
		case <-a.release:
		case <-ctx.Done():
			return cancelled()
		}
	}
	return a.result
}

func (p *fakeProber) all() []probeCall {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.calls)
}

func (p *fakeProber) count(h netwatch.Handle) int {
	n := 0
	for _, call := range p.all() {
		if call.network == h {
			n++
		}
	}
	return n
}

var (
	r            = regime.Reachable
	timeout      = regime.Timeout
	whitelistNet = prober.Result{Allowed: []regime.ProbeOutcome{r, r}, Blocked: []regime.ProbeOutcome{timeout, timeout}, Elapsed: time.Second}
	normalNet    = prober.Result{Allowed: []regime.ProbeOutcome{r, r}, Blocked: []regime.ProbeOutcome{r, regime.Skipped}, Elapsed: time.Second}
	noInternet   = prober.Result{Allowed: []regime.ProbeOutcome{timeout, timeout}, Blocked: []regime.ProbeOutcome{timeout, timeout}}
	goneNet      = prober.Result{Allowed: []regime.ProbeOutcome{r, regime.NetworkGone}, Blocked: []regime.ProbeOutcome{timeout, timeout}, LinkLost: true}
)

// fakeCore is a running core with the overlay: its clash modes, the switches it made, the listeners of its
// auto-selectors' events and which of them put the servers for whitelists first.
type fakeCore struct {
	mu        sync.Mutex
	modes     []string
	mode      string
	switches  []string
	listeners map[int]func(crownauto.Event)
	last      int
	preferred map[string]bool
}

func newCore(mode string) *fakeCore {
	return &fakeCore{modes: []string{overlay.ModeDefault, overlay.ModeWhitelist}, mode: mode}
}

func (c *fakeCore) Modes() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.modes)
}

func (c *fakeCore) Mode() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.mode
}

// SetMode switches and "resets the connections": every switch is one reset, as overlay.SetMode does.
func (c *fakeCore) SetMode(mode string) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !slices.Contains(c.modes, mode) {
		return false, fmt.Errorf("no mode %q", mode)
	}
	if strings.EqualFold(c.mode, mode) {
		return false, nil
	}
	c.mode = mode
	c.switches = append(c.switches, mode)
	return true, nil
}

func (c *fakeCore) Listen(f func(crownauto.Event)) (stop func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.listeners == nil {
		c.listeners = map[int]func(crownauto.Event){}
	}
	c.last++
	id := c.last
	c.listeners[id] = f
	return func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		delete(c.listeners, id)
	}
}

func (c *fakeCore) PreferWhitelists(tag string, on bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.preferred == nil {
		c.preferred = map[string]bool{}
	}
	c.preferred[tag] = on
}

// prefers says whether the selector tag puts the servers for whitelists first.
func (c *fakeCore) prefers(tag string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.preferred[tag]
}

func (c *fakeCore) listening() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.listeners)
}

// emit tells the listeners the events, in order, as crownauto does from its own goroutine.
func (c *fakeCore) emit(events ...crownauto.Event) {
	c.mu.Lock()
	var listeners []func(crownauto.Event)
	for _, f := range c.listeners {
		listeners = append(listeners, f)
	}
	c.mu.Unlock()
	for _, ev := range events {
		for _, f := range listeners {
			f(ev)
		}
	}
}

// onTier is the event of «Авто» that selected a server of tier.
func onTier(tier int) crownauto.Event {
	return crownauto.Event{Policy: "auto", Kind: crownauto.EventSelected, Server: "member", Tier: tier}
}

func (c *fakeCore) switched() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.switches)
}

// journal keeps the watcher's log lines.
type journal struct {
	t     *testing.T
	start time.Time
	mu    sync.Mutex
	lines []string
}

func (j *journal) logf(format string, args ...any) {
	line := fmt.Sprintf(format, args...)
	j.mu.Lock()
	j.lines = append(j.lines, line)
	j.mu.Unlock()
	j.t.Logf("+%v %s", time.Since(j.start), line)
}

func (j *journal) count(substring string) int {
	j.mu.Lock()
	defer j.mu.Unlock()
	n := 0
	for _, line := range j.lines {
		if strings.Contains(line, substring) {
			n++
		}
	}
	return n
}

type harness struct {
	t       *testing.T
	w       *Watcher
	net     *fakeNetwork
	prober  *fakeProber
	journal *journal
}

// newHarness makes a watcher in «Авто» on network A; it must run inside synctest.Test.
func newHarness(t *testing.T) *harness {
	start := time.Now()
	h := &harness{
		t:       t,
		net:     &fakeNetwork{},
		prober:  &fakeProber{start: start, answers: map[netwatch.Handle]answer{}},
		journal: &journal{t: t, start: start},
	}
	h.net.set(netA)
	h.w = New(Options{Network: h.net, Probe: h.prober.probe, Config: checkconfig.Bundled, Logf: h.journal.logf})
	h.w.SetTrafficMode(&auto, 1, false)
	t.Cleanup(func() {
		h.w.StopSession()
		h.w.Detach()
	})
	return h
}

// step moves the fake clock by d and lets every goroutine of the watcher get as far as it can.
func (h *harness) step(d time.Duration) {
	time.Sleep(d)
	synctest.Wait()
}

// attach starts a core in the mode the watcher wants, as Start does with overlay.Params.InitialMode.
func (h *harness) attach() *fakeCore {
	core := newCore(h.w.WantedMode())
	h.w.Attach(Running{Core: core, AutoTag: "auto", AutoWhitelistTag: "auto-wl"})
	synctest.Wait()
	return core
}

func (h *harness) expectSwitches(core *fakeCore, want ...string) {
	h.t.Helper()
	if got := core.switched(); !slices.Equal(got, want) {
		h.t.Fatalf("clash mode switches %q, want %q", got, want)
	}
}

func (h *harness) expectWanted(want string) {
	h.t.Helper()
	if got := h.w.WantedMode(); got != want {
		h.t.Fatalf("wanted mode %q, want %q", got, want)
	}
}

func (h *harness) expectLogged(substring string) {
	h.t.Helper()
	if h.journal.count(substring) == 0 {
		h.t.Fatalf("no line with %q in the journal", substring)
	}
}

func (h *harness) expectVerdict(want *regime.Regime) {
	h.t.Helper()
	got := h.w.State().Verdict
	if (got == nil) != (want == nil) || got != nil && *got != *want {
		h.t.Fatalf("verdict %s, want %s", regimeKey(got), regimeKey(want))
	}
}

func ptr[T any](v T) *T { return &v }
