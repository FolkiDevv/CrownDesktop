package prober

import (
	"net"
	"net/http"
	"slices"
	"strconv"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"ThroneCore/crown/checkconfig"
	"ThroneCore/crown/regime"
)

func outcomes(n int, outcome regime.ProbeOutcome) []regime.ProbeOutcome {
	out := make([]regime.ProbeOutcome, n)
	for i := range out {
		out[i] = outcome
	}
	return out
}

func TestOnlyAllowedAddressesAnswerIsWhitelist(t *testing.T) {
	e := newEnv(t)
	e.cfg.ProbesAllowed = []string{e.answering("allowed0.test"), e.answering("allowed1.test")}
	e.cfg.ProbesBlocked = []string{e.dead("blocked0.test"), e.dead("blocked1.test")}

	result := e.probe(false)

	if !slices.Equal(result.Allowed, outcomes(2, regime.Reachable)) ||
		!slices.Equal(result.Blocked, outcomes(2, regime.Unreachable)) {
		t.Fatalf("outcomes %v %v", result.Allowed, result.Blocked)
	}
	if result.Regime() != regime.Whitelist || result.Inconclusive() || result.Partial() {
		t.Fatalf("regime %s, inconclusive %v, partial %v", result.Regime(), result.Inconclusive(), result.Partial())
	}
}

func TestAnsweringBlockedAddressIsNormalAndEndsTheCheck(t *testing.T) {
	e := newEnv(t)
	// Long times: the check must end on the answer, not on a timeout.
	e.s.readTimeout, e.s.deadline = time.Minute, time.Minute
	hang := func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}
	e.cfg.ProbesAllowed = []string{e.server("allowed0.test", hang), e.server("allowed1.test", hang)}
	e.cfg.ProbesBlocked = []string{e.answering("blocked0.test")}

	start := time.Now()
	result := e.probe(true)

	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Fatalf("the check took %v", elapsed)
	}
	if result.Regime() != regime.Normal || !slices.Equal(result.Blocked, []regime.ProbeOutcome{regime.Reachable}) {
		t.Fatalf("regime %s, blocked %v", result.Regime(), result.Blocked)
	}
	if !slices.Equal(result.Allowed, outcomes(2, regime.Skipped)) {
		t.Fatalf("allowed %v", result.Allowed)
	}
	if result.Summary() != "allowed 0/2, blocked 1/1 reachable, 2 not awaited" {
		t.Fatalf("summary %q", result.Summary())
	}
}

func TestNothingAnswersIsNoInternet(t *testing.T) {
	e := newEnv(t)
	e.cfg.ProbesAllowed = []string{e.dead("allowed0.test")}
	// A name no DNS server knows fails too.
	e.cfg.ProbesBlocked = []string{e.dead("blocked0.test"), "https://unknown.test/"}

	result := e.probe(true)

	if result.Regime() != regime.NoInternet || result.Inconclusive() {
		t.Fatalf("regime %s, inconclusive %v", result.Regime(), result.Inconclusive())
	}
	if !slices.Equal(result.Blocked, outcomes(2, regime.Unreachable)) {
		t.Fatalf("blocked %v", result.Blocked)
	}
}

func TestRedirectIsAnAnswerAndIsNotFollowed(t *testing.T) {
	e := newEnv(t)
	var followed atomic.Int32
	target := e.server("elsewhere.test", func(w http.ResponseWriter, _ *http.Request) { followed.Add(1) })
	e.cfg.ProbesAllowed = []string{e.server("allowed0.test", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target, http.StatusFound)
	})}

	result := e.probe(false)

	if !slices.Equal(result.Allowed, []regime.ProbeOutcome{regime.Reachable}) {
		t.Fatalf("allowed %v", result.Allowed)
	}
	if followed.Load() != 0 {
		t.Fatal("the redirect was followed")
	}
}

func TestRequestCarriesNoCookieNorIdentifiers(t *testing.T) {
	e := newEnv(t)
	requests := make(chan *http.Request, 2)
	e.cfg.ProbesAllowed = []string{e.server("allowed0.test", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "id", Value: "42"})
		requests <- r
	})}

	e.probe(false)
	e.probe(false)

	for range 2 {
		r := <-requests
		if r.Method != http.MethodHead {
			t.Errorf("method %s", r.Method)
		}
		if ua := r.Header.Get("User-Agent"); ua != "Mozilla/5.0" {
			t.Errorf("User-Agent %q", ua)
		}
		for name := range r.Header {
			// Connection: close, as every address is asked once.
			if !slices.Contains([]string{"User-Agent", "Connection"}, name) {
				t.Errorf("header %s: %q", name, r.Header.Values(name))
			}
		}
	}
}

func TestProxyFromTheEnvironmentIsIgnored(t *testing.T) {
	proxy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer proxy.Close()
	var proxied atomic.Int32
	go func() {
		for {
			conn, err := proxy.Accept()
			if err != nil {
				return
			}
			proxied.Add(1)
			conn.Close()
		}
	}()
	for _, name := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "ALL_PROXY"} {
		t.Setenv(name, "http://"+proxy.Addr().String())
	}
	t.Setenv("NO_PROXY", "")
	e := newEnv(t)
	e.cfg.ProbesAllowed = []string{e.answering("allowed0.test")}

	result := e.probe(false)

	if !slices.Equal(result.Allowed, []regime.ProbeOutcome{regime.Reachable}) || proxied.Load() != 0 {
		t.Fatalf("allowed %v, proxied %d", result.Allowed, proxied.Load())
	}
}

func TestSocketsAreBoundToTheNetwork(t *testing.T) {
	e := newEnv(t)
	e.dns.silent.Store(true)
	e.s.networkDNSWait = 100 * time.Millisecond
	e.fallback.add("allowed0.test", "127.0.0.1")
	e.cfg.ProbesAllowed = []string{e.answering("allowed0.test")}

	if result := e.probe(false); result.Allowed[0] != regime.Reachable {
		t.Fatalf("allowed %v", result.Allowed)
	}
	bound := e.network.boundSockets()
	// The network's DNS, the whitelisted DNS and the connection.
	for _, socket := range []string{
		"udp4 " + e.dns.addr().String(),
		"udp4 " + e.fallback.addr().String(),
		"tcp4 " + hostPort(t, e.cfg.ProbesAllowed[0]),
	} {
		if !slices.Contains(bound, socket) {
			t.Errorf("socket %s not bound: %v", socket, bound)
		}
	}
	if e.dns.asked.Load() == 0 || e.fallback.asked.Load() == 0 {
		t.Fatalf("asked: network %d, whitelisted %d", e.dns.asked.Load(), e.fallback.asked.Load())
	}
}

func TestWhitelistedDNSAnswersWhenTheNetworkDNSIsSilent(t *testing.T) {
	e := newEnv(t)
	e.s.networkDNSWait = 200 * time.Millisecond
	address := e.answering("allowed0.test")
	e.dns.silent.Store(true)
	e.fallback.add("allowed0.test", "127.0.0.1")
	e.cfg.ProbesAllowed = []string{address}

	start := time.Now()
	result := e.probe(false)

	if result.Allowed[0] != regime.Reachable {
		t.Fatalf("allowed %v", result.Allowed)
	}
	if elapsed := time.Since(start); elapsed < e.s.networkDNSWait {
		t.Fatalf("the whitelisted DNS was asked after %v, before the network's DNS had its %v", elapsed, e.s.networkDNSWait)
	}
}

func TestNetworkDNSComesFirst(t *testing.T) {
	e := newEnv(t)
	e.cfg.ProbesAllowed = []string{e.answering("allowed0.test")}

	if result := e.probe(false); result.Allowed[0] != regime.Reachable {
		t.Fatalf("allowed %v", result.Allowed)
	}
	if e.fallback.asked.Load() != 0 {
		t.Fatal("the whitelisted DNS was asked although the network's DNS knew the name")
	}
}

func TestNextAddressIsTriedWhenOneRefuses(t *testing.T) {
	e := newEnv(t)
	address := e.answering("twice.test")
	port := hostPort(t, address)[len("127.0.0.1:"):]
	e.dns.set("twice.test", "127.0.0.2", "127.0.0.1")
	e.network.refuse("127.0.0.2:"+port, syscall.ECONNREFUSED)
	e.cfg.ProbesAllowed = []string{address}

	if result := e.probe(false); result.Allowed[0] != regime.Reachable {
		t.Fatalf("allowed %v", result.Allowed)
	}
}

func TestNetworkGoneMakesTheCheckInconclusive(t *testing.T) {
	e := newEnv(t)
	e.cfg.ProbesAllowed = []string{e.answering("allowed0.test"), e.answering("allowed1.test")}
	blocked := e.answering("blocked0.test")
	e.network.refuse(hostPort(t, blocked), syscall.ENETUNREACH)
	e.cfg.ProbesBlocked = []string{blocked}

	result := e.probe(false)

	if !slices.Equal(result.Blocked, []regime.ProbeOutcome{regime.NetworkGone}) || !result.Inconclusive() {
		t.Fatalf("blocked %v, inconclusive %v", result.Blocked, result.Inconclusive())
	}
	if result.Summary() != "allowed 2/2, blocked 0/1 reachable, 1 failed as the network went away" {
		t.Fatalf("summary %q", result.Summary())
	}
}

func TestLostLinkMakesTheCheckInconclusive(t *testing.T) {
	e := newEnv(t)
	e.cfg.ProbesAllowed = []string{e.answering("allowed0.test")}
	e.network.gone.Store(true)

	result := e.probe(false)

	if !result.LinkLost || !result.Inconclusive() || result.Regime() != regime.Whitelist {
		t.Fatalf("link lost %v, inconclusive %v, regime %s", result.LinkLost, result.Inconclusive(), result.Regime())
	}
	if result.Summary() != "allowed 1/1, blocked 0/0 reachable, the network was gone at the end" {
		t.Fatalf("summary %q", result.Summary())
	}
}

// within checks that a request ended between at and at plus a margin.
func within(t *testing.T, elapsed, at time.Duration) {
	t.Helper()
	if elapsed < at || elapsed > at+time.Second {
		t.Fatalf("ended after %v, expected about %v", elapsed, at)
	}
}

func TestSilentServerTimesOutAtTheReadTimeout(t *testing.T) {
	e := newEnv(t)
	e.s.readTimeout = 300 * time.Millisecond
	// Accepts the connection and says nothing, not even the TLS handshake.
	silent, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	go func() {
		for {
			conn, err := silent.Accept()
			if err != nil {
				return
			}
			defer conn.Close()
		}
	}()
	e.dns.add("allowed0.test", "127.0.0.1")
	e.cfg.ProbesAllowed = []string{"https://allowed0.test:" + strconv.Itoa(int(addrPort(silent).Port())) + "/"}

	start := time.Now()
	result := e.probe(false)

	if result.Allowed[0] != regime.Timeout {
		t.Fatalf("allowed %v", result.Allowed)
	}
	within(t, time.Since(start), e.s.readTimeout)
}

func TestServerWithoutAnswerTimesOutAtTheReadTimeout(t *testing.T) {
	e := newEnv(t)
	e.s.readTimeout = 300 * time.Millisecond
	// Completes the TLS handshake and never sends the response headers.
	e.cfg.ProbesAllowed = []string{e.server("allowed0.test", func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	})}

	start := time.Now()
	result := e.probe(false)

	if result.Allowed[0] != regime.Timeout {
		t.Fatalf("allowed %v", result.Allowed)
	}
	within(t, time.Since(start), e.s.readTimeout)
}

func TestStalledConnectionTimesOutAtTheConnectTimeout(t *testing.T) {
	e := newEnv(t)
	e.s.connectTimeout = 300 * time.Millisecond
	e.network.connectDelay = 600 * time.Millisecond
	e.cfg.ProbesAllowed = []string{e.answering("allowed0.test")}

	start := time.Now()
	result := e.probe(false)

	if result.Allowed[0] != regime.Timeout {
		t.Fatalf("allowed %v", result.Allowed)
	}
	// The stall cannot be interrupted, so it ends at the delay; the connection is not made after it.
	within(t, time.Since(start), e.network.connectDelay)
}

func TestSilentDNSEndsTheLookupAtItsBudget(t *testing.T) {
	e := newEnv(t)
	// 100 ms for the network's DNS, then the A question gets what is left of the budget, not its 2 s.
	e.s.networkDNSWait, e.s.fallbackDNSWait = 100*time.Millisecond, 2*time.Second
	e.s.lookupBudget = 500 * time.Millisecond
	e.dns.silent.Store(true)
	e.fallback.silent.Store(true)
	e.cfg.ProbesAllowed = []string{e.answering("allowed0.test")}

	start := time.Now()
	result := e.probe(false)

	// A name not found is no timeout, even when the servers stayed silent.
	if result.Allowed[0] != regime.Unreachable {
		t.Fatalf("allowed %v", result.Allowed)
	}
	within(t, time.Since(start), e.s.lookupBudget)
}

func TestDeadlineEndsTheRequest(t *testing.T) {
	e := newEnv(t)
	e.s.networkDNSWait, e.s.fallbackDNSWait = 300*time.Millisecond, 300*time.Millisecond
	e.s.lookupBudget, e.s.deadline = 5*time.Second, 500*time.Millisecond
	e.dns.silent.Store(true)
	e.fallback.silent.Store(true)
	e.cfg.ProbesAllowed = []string{e.answering("allowed0.test")}

	start := time.Now()
	result := e.probe(false)

	if result.Allowed[0] != regime.Timeout {
		t.Fatalf("allowed %v", result.Allowed)
	}
	within(t, time.Since(start), e.s.deadline)
}

func TestNetworkThatNetwatchNoLongerKnowsIsGone(t *testing.T) {
	// Handle 0 is no network: netwatch refuses to bind any socket to it, before anything is sent.
	cfg := checkconfig.Config{ProbesAllowed: []string{"https://allowed0.test/"}, WhitelistDNS: []string{"127.0.0.1"}}

	for _, mark := range []uint32{0, 0x2023} {
		result := Probe(t.Context(), Physical(0, mark), cfg, false)

		if !slices.Equal(result.Allowed, []regime.ProbeOutcome{regime.NetworkGone}) || !result.LinkLost {
			t.Fatalf("mark %#x: allowed %v, link lost %v", mark, result.Allowed, result.LinkLost)
		}
	}
}

func TestDefaultTimes(t *testing.T) {
	if defaults.connectTimeout != 4*time.Second || defaults.readTimeout != 4*time.Second ||
		defaults.deadline != 8*time.Second || defaults.lookupBudget != 4*time.Second ||
		defaults.networkDNSWait != 1500*time.Millisecond || defaults.fallbackDNSWait != 1500*time.Millisecond ||
		defaults.dnsPort != 53 || defaults.rootCAs != nil {
		t.Fatalf("defaults %+v", defaults)
	}
}

func TestPartialWhitelist(t *testing.T) {
	for _, c := range []struct {
		result  Result
		partial bool
	}{
		{Result{Allowed: []regime.ProbeOutcome{regime.Reachable, regime.Timeout}, Blocked: []regime.ProbeOutcome{regime.Unreachable}}, true},
		{Result{Allowed: []regime.ProbeOutcome{regime.Reachable, regime.Reachable}, Blocked: []regime.ProbeOutcome{regime.Unreachable}}, false},
		{Result{Allowed: []regime.ProbeOutcome{regime.Reachable, regime.Timeout}, Blocked: []regime.ProbeOutcome{regime.Reachable}}, false},
		{Result{Allowed: []regime.ProbeOutcome{regime.Timeout}, Blocked: []regime.ProbeOutcome{regime.Timeout}}, false},
	} {
		if c.result.Partial() != c.partial {
			t.Errorf("%v %v: partial %v", c.result.Allowed, c.result.Blocked, c.result.Partial())
		}
	}
}
