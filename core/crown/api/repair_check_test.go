package api

import (
	"context"
	"errors"
	"log"
	"net/netip"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ThroneCore/crown/checkconfig"
	"ThroneCore/crown/prober"
	"ThroneCore/crown/regime"
	"ThroneCore/crown/repair"

	"github.com/sagernet/sing/common/control"
	"google.golang.org/protobuf/proto"
)

// fakeNetwork is a physical network that is never dialed: the fake checks below take its place.
type fakeNetwork struct{ name string }

func (fakeNetwork) Control() control.Func    { return nil }
func (fakeNetwork) DNSServers() []netip.Addr { return nil }
func (fakeNetwork) Alive() bool              { return true }

// String names the network in the log line of a step, as prober.Physical does.
func (n fakeNetwork) String() string { return "network (" + n.name + ")" }

func newFakeNetwork(name string) prober.Network { return fakeNetwork{name} }

// fakeChecks measures what each test sets and counts the measurements; a check left unset fails the test.
type fakeChecks struct {
	t        *testing.T
	physical prober.Network
	internet func(context.Context) (repairInternet, error)
	clock    func(context.Context, prober.Network) (repairClock, error)
	direct   func(context.Context, prober.Network, string) (repairDNS, error)
	vpn      func(context.Context, string) (repairDNS, error)
	calls    atomic.Int32
}

func (f *fakeChecks) Physical() prober.Network { return f.physical }

func (f *fakeChecks) Internet(ctx context.Context, _ checkconfig.Config) (repairInternet, error) {
	f.calls.Add(1)
	if f.internet == nil {
		f.t.Error("internet measured")
		return repairInternet{}, nil
	}
	return f.internet(ctx)
}

func (f *fakeChecks) Clock(ctx context.Context, network prober.Network, _ checkconfig.Config) (repairClock, error) {
	f.calls.Add(1)
	if f.clock == nil {
		f.t.Error("clock measured")
		return repairClock{}, nil
	}
	return f.clock(ctx, network)
}

func (f *fakeChecks) DirectDNS(ctx context.Context, network prober.Network, server string, _ checkconfig.Config) (repairDNS, error) {
	f.calls.Add(1)
	if f.direct == nil {
		f.t.Error("direct DNS measured")
		return repairDNS{}, nil
	}
	return f.direct(ctx, network, server)
}

func (f *fakeChecks) VPNDNS(ctx context.Context, server string, _ checkconfig.Config) (repairDNS, error) {
	f.calls.Add(1)
	if f.vpn == nil {
		f.t.Error("VPN DNS measured")
		return repairDNS{}, nil
	}
	return f.vpn(ctx, server)
}

// useChecks puts fake checks in place of netcheck for the test, with a fresh run.
func useChecks(t *testing.T) *fakeChecks {
	t.Helper()
	f := &fakeChecks{t: t}
	saved, savedTimeout := repairNet, repairTimeout
	t.Cleanup(func() {
		repairNet, repairTimeout = saved, savedTimeout
		run.begin(true)
	})
	repairNet = f
	run.begin(true)
	return f
}

// probe is a result of «Интернет без VPN» with the given answers.
func probe(allowed, blocked []regime.ProbeOutcome) prober.Result {
	return prober.Result{Allowed: allowed, Blocked: blocked}
}

var (
	up   = regime.Reachable
	down = regime.Unreachable
)

// checkRPC asks CrownRepairCheck through the dispatch table, as the client does.
func checkRPC(t *testing.T, ctx context.Context, request *RepairCheckRequest) (*RepairStepResult, error) {
	t.Helper()
	payload, err := proto.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	answer, err := Handlers()["CrownRepairCheck"](ctx, payload)
	if err != nil {
		return nil, err
	}
	var result RepairStepResult
	if err := proto.Unmarshal(answer, &result); err != nil {
		t.Fatal(err)
	}
	return &result, nil
}

func check(t *testing.T, step repair.Step, inputs *RepairInputs, done ...*RepairStepResult) *RepairStepResult {
	t.Helper()
	result, err := checkRPC(t, context.Background(), &RepairCheckRequest{Step: string(step), Done: done, Inputs: inputs})
	if err != nil {
		t.Fatalf("%s: %v", step, err)
	}
	return result
}

func passed(step repair.Step) *RepairStepResult {
	return &RepairStepResult{Step: string(step), Status: string(repair.OK)}
}

func failed(step repair.Step, findings ...repair.Finding) *RepairStepResult {
	return &RepairStepResult{Step: string(step), Status: string(repair.Fail), Findings: keys(findings)}
}

// wants checks status, skip and findings of a result.
func wants(t *testing.T, got *RepairStepResult, status repair.Status, skip repair.Skip, findings ...repair.Finding) {
	t.Helper()
	if got.GetStatus() != string(status) || got.GetSkip() != string(skip) || !slices.Equal(got.GetFindings(), keys(findings)) {
		t.Errorf("%s: got %s/%q %v (note %q), want %s/%q %v", got.GetStep(), got.GetStatus(), got.GetSkip(),
			got.GetFindings(), got.GetNote(), status, skip, findings)
	}
}

func wantValues(t *testing.T, got *RepairStepResult, want map[string]int64) {
	t.Helper()
	if len(got.GetValues()) != len(want) {
		t.Errorf("%s values: got %v, want %v", got.GetStep(), got.GetValues(), want)
		return
	}
	for k, v := range want {
		if got.GetValues()[k] != v {
			t.Errorf("%s values: got %v, want %v", got.GetStep(), got.GetValues(), want)
		}
	}
}

// runInternet runs «Интернет без VPN» to begin a run with result on network.
func runInternet(t *testing.T, f *fakeChecks, network prober.Network, result prober.Result) *RepairStepResult {
	t.Helper()
	f.internet = func(context.Context) (repairInternet, error) {
		return repairInternet{Network: network, Result: result}, nil
	}
	return check(t, repair.Internet, nil)
}

func TestRepairPlanRPC(t *testing.T) {
	answer, err := Handlers()["CrownRepairPlan"](context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var plan RepairPlanResponse
	if err := proto.Unmarshal(answer, &plan); err != nil {
		t.Fatal(err)
	}
	order := repair.Order()
	if len(plan.Steps) != len(order) {
		t.Fatalf("got %v", plan.Steps)
	}
	for i, step := range order {
		if plan.Steps[i].Step != string(step) || plan.Steps[i].Owner != string(repair.OwnerOf(step)) {
			t.Errorf("step %d: got %v, want %s (%s)", i, plan.Steps[i], step, repair.OwnerOf(step))
		}
	}
}

func TestRepairInternet(t *testing.T) {
	network := newFakeNetwork("wifi")
	for name, c := range map[string]struct {
		result   prober.Result
		status   repair.Status
		findings []repair.Finding
		values   map[string]int64
	}{
		"normal":      {probe([]regime.ProbeOutcome{up, up}, []regime.ProbeOutcome{up, down}), repair.OK, nil, map[string]int64{"reached": 3, "asked": 4}},
		"whitelists":  {probe([]regime.ProbeOutcome{up, up}, []regime.ProbeOutcome{down, down}), repair.OK, nil, map[string]int64{"reached": 2, "asked": 4}},
		"no internet": {probe([]regime.ProbeOutcome{down, regime.Timeout}, []regime.ProbeOutcome{down}), repair.Fail, []repair.Finding{repair.FindingNothingAnswers}, map[string]int64{"reached": 0, "asked": 3}},
	} {
		t.Run(name, func(t *testing.T) {
			f := useChecks(t)
			got := runInternet(t, f, network, c.result)
			wants(t, got, c.status, "", c.findings...)
			wantValues(t, got, c.values)
			if got.GetStartedAtMs() == 0 {
				t.Error("no started_at_ms")
			}
		})
	}
	t.Run("no network", func(t *testing.T) {
		f := useChecks(t)
		got := runInternet(t, f, nil, prober.Result{})
		wants(t, got, repair.Fail, "", repair.FindingNoNetwork)
		// Nothing stays for the run: the whitelists have nothing to read.
		wants(t, check(t, repair.Whitelists, nil, passed(repair.Internet)), repair.Skipped, repair.SkipError)
	})
}

func TestRepairWhitelists(t *testing.T) {
	network := newFakeNetwork("wifi")
	for name, c := range map[string]struct {
		result  prober.Result
		status  repair.Status
		finding repair.Finding
	}{
		"found":        {probe([]regime.ProbeOutcome{up, up}, []regime.ProbeOutcome{down, down}), repair.OK, repair.FindingWhitelistsFound},
		"none":         {probe([]regime.ProbeOutcome{up, up}, []regime.ProbeOutcome{up, down}), repair.OK, repair.FindingNoWhitelists},
		"partial":      {probe([]regime.ProbeOutcome{up, down}, []regime.ProbeOutcome{down, down}), repair.Warn, repair.FindingWhitelistsFound},
		"network gone": {probe([]regime.ProbeOutcome{up, regime.NetworkGone}, []regime.ProbeOutcome{up}), repair.Warn, repair.FindingNoWhitelists},
	} {
		t.Run(name, func(t *testing.T) {
			f := useChecks(t)
			internet := runInternet(t, f, network, c.result)
			calls := f.calls.Load()
			wants(t, check(t, repair.Whitelists, nil, internet), c.status, "", c.finding)
			if f.calls.Load() != calls {
				t.Error("whitelists asked the network again")
			}
		})
	}
	t.Run("link lost", func(t *testing.T) {
		f := useChecks(t)
		result := probe([]regime.ProbeOutcome{up}, []regime.ProbeOutcome{down})
		result.LinkLost = true
		wants(t, check(t, repair.Whitelists, nil, runInternet(t, f, network, result)), repair.Warn, "", repair.FindingWhitelistsFound)
	})
}

func TestRepairRussianSites(t *testing.T) {
	network := newFakeNetwork("wifi")
	t.Run("reached", func(t *testing.T) {
		f := useChecks(t)
		internet := runInternet(t, f, network, probe([]regime.ProbeOutcome{up, down, up}, []regime.ProbeOutcome{up}))
		got := check(t, repair.RUDirect, nil, internet, passed(repair.Whitelists))
		wants(t, got, repair.OK, "")
		wantValues(t, got, map[string]int64{"reached": 2, "asked": 3})
	})
	t.Run("down", func(t *testing.T) {
		f := useChecks(t)
		internet := runInternet(t, f, network, probe([]regime.ProbeOutcome{down, regime.Timeout}, []regime.ProbeOutcome{up}))
		got := check(t, repair.RUDirect, nil, internet)
		wants(t, got, repair.Fail, "", repair.FindingRUSitesDown)
		wantValues(t, got, map[string]int64{"reached": 0, "asked": 2})
	})
}

// A step asked with nothing done starts a new run: the answers of the run before are gone.
func TestRepairNewRunForgetsProbe(t *testing.T) {
	f := useChecks(t)
	internet := runInternet(t, f, newFakeNetwork("wifi"), probe([]regime.ProbeOutcome{up}, []regime.ProbeOutcome{down}))
	f.clock = func(context.Context, prober.Network) (repairClock, error) { return repairClock{Found: true}, nil }
	check(t, repair.Clock, nil)
	got := check(t, repair.Whitelists, nil, internet)
	wants(t, got, repair.Skipped, repair.SkipError)
	if got.GetNote() == "" {
		t.Error("no note")
	}
}

// A check of a run before that ends after a new run began leaves nothing to it.
func TestRepairStaleRunLeavesNothing(t *testing.T) {
	useChecks(t)
	generation := run.begin(true)
	run.begin(true)
	run.remember(generation, newFakeNetwork("old"), &prober.Result{})
	if network, result := run.answers(run.begin(false)); network != nil || result != nil {
		t.Errorf("got %v %v", network, result)
	}
}

func TestRepairClock(t *testing.T) {
	network := newFakeNetwork("wifi")
	for name, c := range map[string]struct {
		offset int64
		status repair.Status
	}{
		"right":         {3, repair.OK},
		"at the limit":  {-60, repair.OK},
		"ahead":         {61, repair.Fail},
		"behind":        {-3600, repair.Fail},
		"far behind":    {-86400 * 400, repair.Fail},
		"centuries":     {-86400 * 365 * 300, repair.Fail},
		"right, behind": {-59, repair.OK},
	} {
		t.Run(name, func(t *testing.T) {
			f := useChecks(t)
			internet := runInternet(t, f, network, probe([]regime.ProbeOutcome{up}, []regime.ProbeOutcome{up}))
			f.clock = func(_ context.Context, on prober.Network) (repairClock, error) {
				if on != network {
					t.Errorf("clock on %v, want the internet check's network", on)
				}
				return repairClock{Found: true, OffsetSeconds: c.offset}, nil
			}
			got := check(t, repair.Clock, nil, internet, passed(repair.Whitelists))
			var findings []repair.Finding
			if c.status == repair.Fail {
				findings = []repair.Finding{repair.FindingClockOff}
			}
			wants(t, got, c.status, "", findings...)
			wantValues(t, got, map[string]int64{"clock_offset_s": c.offset})
		})
	}
	t.Run("no time source", func(t *testing.T) {
		f := useChecks(t)
		f.physical = newFakeNetwork("wifi")
		f.clock = func(context.Context, prober.Network) (repairClock, error) { return repairClock{}, nil }
		wants(t, check(t, repair.Clock, nil, failed(repair.Internet, repair.FindingNothingAnswers)), repair.Skipped, repair.SkipNoTimeSource)
	})
	// No physical network at all: not checked for no internet, as in Kotlin, and nothing measured.
	t.Run("no network", func(t *testing.T) {
		f := useChecks(t)
		internet := runInternet(t, f, nil, prober.Result{})
		calls := f.calls.Load()
		wants(t, check(t, repair.Clock, nil, internet), repair.Skipped, repair.SkipNoInternet)
		if f.calls.Load() != calls {
			t.Error("clock measured without a network")
		}
	})
	// The clock needs no passed internet check: with none in the run it asks through the physical network of now.
	t.Run("internet failed", func(t *testing.T) {
		f := useChecks(t)
		f.physical = newFakeNetwork("ethernet")
		f.clock = func(_ context.Context, on prober.Network) (repairClock, error) {
			if on != f.physical {
				t.Errorf("clock on %v, want the physical network", on)
			}
			return repairClock{Found: true, OffsetSeconds: 7200}, nil
		}
		wants(t, check(t, repair.Clock, nil, failed(repair.Internet, repair.FindingNothingAnswers)), repair.Fail, "", repair.FindingClockOff)
	})
}

func TestRepairDirectDNS(t *testing.T) {
	network := newFakeNetwork("wifi")
	inputs := &RepairInputs{DirectDns: "tls://1.1.1.1", ConnectionMethod: "tun"}
	for name, c := range map[string]struct {
		measured repairDNS
		status   repair.Status
		skip     repair.Skip
		findings []repair.Finding
	}{
		"answered":    {repairDNS{Answered: true}, repair.OK, "", nil},
		"no answer":   {repairDNS{Note: "i/o timeout"}, repair.Fail, "", []repair.Finding{repair.FindingDNSNoAnswer}},
		"unsupported": {repairDNS{Unsupported: true}, repair.Skipped, repair.SkipUnsupportedDNS, nil},
	} {
		t.Run(name, func(t *testing.T) {
			f := useChecks(t)
			internet := runInternet(t, f, network, probe([]regime.ProbeOutcome{up}, []regime.ProbeOutcome{up}))
			f.direct = func(_ context.Context, on prober.Network, server string) (repairDNS, error) {
				if on != network || server != inputs.DirectDns {
					t.Errorf("asked %q on %v", server, on)
				}
				return c.measured, nil
			}
			got := check(t, repair.DNSDirect, inputs, internet, passed(repair.Clock))
			wants(t, got, c.status, c.skip, c.findings...)
			if got.GetNote() != c.measured.Note {
				t.Errorf("note %q, want %q", got.GetNote(), c.measured.Note)
			}
		})
	}
	t.Run("no network", func(t *testing.T) {
		useChecks(t)
		wants(t, check(t, repair.DNSDirect, inputs, passed(repair.Internet)), repair.Skipped, repair.SkipNoInternet)
	})
}

// done for the checks through the VPN: the connection's prerequisites passed.
func vpnReady() []*RepairStepResult {
	return []*RepairStepResult{passed(repair.Internet), passed(repair.Service), passed(repair.ProxyPort), passed(repair.Servers)}
}

func TestRepairVPNDNS(t *testing.T) {
	inputs := &RepairInputs{RemoteDns: "https://dns.example/dns-query", ConnectionMethod: "system_proxy", VpnConnected: true}
	for name, c := range map[string]struct {
		measured repairDNS
		status   repair.Status
		skip     repair.Skip
		findings []repair.Finding
	}{
		"answered":  {repairDNS{Answered: true}, repair.OK, "", nil},
		"no answer": {repairDNS{Note: "no addresses"}, repair.Fail, "", []repair.Finding{repair.FindingVPNDNSNoAnswer}},
		"core off":  {repairDNS{VPNOff: true}, repair.Skipped, repair.SkipVPNOff, nil},
	} {
		t.Run(name, func(t *testing.T) {
			f := useChecks(t)
			f.vpn = func(_ context.Context, server string) (repairDNS, error) {
				if server != inputs.RemoteDns {
					t.Errorf("asked %q", server)
				}
				return c.measured, nil
			}
			wants(t, check(t, repair.DNSVPN, inputs, vpnReady()...), c.status, c.skip, c.findings...)
		})
	}
	t.Run("connection down", func(t *testing.T) {
		f := useChecks(t)
		wants(t, check(t, repair.DNSVPN, &RepairInputs{VpnConnected: false}, vpnReady()...), repair.Skipped, repair.SkipVPNOff)
		if f.calls.Load() != 0 {
			t.Error("measured without a connection")
		}
	})
}

// A client step is the client's to run; a step after a failed internet check is not checked and not run.
func TestRepairClientAndDependencies(t *testing.T) {
	f := useChecks(t)
	for _, step := range []repair.Step{repair.OtherVPN, repair.Service, repair.ProxyPort, repair.Firewall, repair.Subscription, repair.Servers, repair.SitesVPN} {
		done := []*RepairStepResult{passed(repair.Internet)}
		if step == repair.SitesVPN {
			done = vpnReady()
		}
		got := check(t, step, nil, done...)
		wants(t, got, repair.Client, "")
		if got.GetStep() != string(step) {
			t.Errorf("step %q, want %q", got.GetStep(), step)
		}
	}
	internetDown := failed(repair.Internet, repair.FindingNothingAnswers)
	for _, step := range []repair.Step{repair.Whitelists, repair.DNSDirect, repair.RUDirect, repair.Servers} {
		wants(t, check(t, step, nil, internetDown), repair.Skipped, repair.SkipNoInternet)
	}
	wants(t, check(t, repair.DNSVPN, &RepairInputs{VpnConnected: true}, internetDown, passed(repair.Service),
		passed(repair.ProxyPort), passed(repair.Servers)), repair.Skipped, repair.SkipNoInternet)
	if f.calls.Load() != 0 {
		t.Errorf("%d measurements after a failed internet check", f.calls.Load())
	}
}

func TestRepairStepTimesOut(t *testing.T) {
	f := useChecks(t)
	f.physical = newFakeNetwork("wifi")
	repairTimeout = func(repair.Step) time.Duration { return 20 * time.Millisecond }
	// The fake is set once, before the checks: a check the step left behind still reads it. The first check hears its
	// context; the second does not and is left behind until release.
	var looks atomic.Int32
	release := make(chan struct{})
	entered, returned := make(chan struct{}, 2), make(chan struct{}, 2)
	f.clock = func(ctx context.Context, _ prober.Network) (repairClock, error) {
		defer func() { returned <- struct{}{} }()
		look := looks.Add(1)
		entered <- struct{}{}
		if look == 1 {
			<-ctx.Done()
			return repairClock{}, nil
		}
		<-release
		return repairClock{Found: true}, nil
	}
	// Registered after useChecks, so it runs before useChecks puts the real checks back: every check left behind must
	// have ended by then.
	t.Cleanup(func() {
		close(release)
		for range looks.Load() {
			select {
			case <-returned:
			case <-time.After(5 * time.Second):
				t.Error("a check left behind did not end")
				return
			}
		}
	})
	// Each check waits for the one before to reach the fake, so the first look is the first check's.
	reached := func() {
		t.Helper()
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			t.Fatal("the clock was not measured")
		}
	}
	wants(t, check(t, repair.Clock, nil, passed(repair.Internet)), repair.Skipped, repair.SkipTimedOut)
	reached()
	wants(t, check(t, repair.Clock, nil, passed(repair.Internet)), repair.Skipped, repair.SkipTimedOut)
	reached()
}

func TestRepairTimeouts(t *testing.T) {
	for _, step := range repair.Order() {
		want := 30 * time.Second
		if step == repair.DNSVPN {
			want = 150 * time.Second
		}
		if got := repairTimeout(step); got != want {
			t.Errorf("%s: %v, want %v", step, got, want)
		}
	}
}

func TestRepairStepErrorAndPanic(t *testing.T) {
	f := useChecks(t)
	f.internet = func(context.Context) (repairInternet, error) {
		return repairInternet{}, errors.New("socket: access denied")
	}
	got := check(t, repair.Internet, nil)
	wants(t, got, repair.Skipped, repair.SkipError)
	if got.GetNote() != "socket: access denied" {
		t.Errorf("note %q", got.GetNote())
	}
	f.internet = func(context.Context) (repairInternet, error) { panic("boom") }
	got = check(t, repair.Internet, nil)
	wants(t, got, repair.Skipped, repair.SkipError)
	if !strings.Contains(got.GetNote(), "boom") {
		t.Errorf("note %q", got.GetNote())
	}
}

// The client stops «Починка»: the call ends with the cancellation.
func TestRepairStepStopped(t *testing.T) {
	f := useChecks(t)
	ctx, cancel := context.WithCancel(context.Background())
	f.internet = func(ctx context.Context) (repairInternet, error) {
		cancel()
		<-ctx.Done()
		return repairInternet{}, ctx.Err()
	}
	if _, err := checkRPC(t, ctx, &RepairCheckRequest{Step: string(repair.Internet)}); !errors.Is(err, context.Canceled) {
		t.Errorf("error %v, want context.Canceled", err)
	}
}

// Every key from the client goes through the model's Parse functions; status client is no result.
func TestRepairCheckRefusesBadKeys(t *testing.T) {
	useChecks(t)
	for name, request := range map[string]*RepairCheckRequest{
		"unknown step":      {Step: "battery"},
		"empty step":        {Step: ""},
		"done unknown step": {Step: "whitelists", Done: []*RepairStepResult{{Step: "background", Status: "ok"}}},
		"done client":       {Step: "whitelists", Done: []*RepairStepResult{{Step: "internet", Status: "client"}}},
		"done no status":    {Step: "whitelists", Done: []*RepairStepResult{{Step: "internet"}}},
		"unknown status":    {Step: "whitelists", Done: []*RepairStepResult{{Step: "internet", Status: "great"}}},
		"unknown finding":   {Step: "whitelists", Done: []*RepairStepResult{{Step: "internet", Status: "fail", Findings: []string{"private_dns"}}}},
		"unknown skip":      {Step: "whitelists", Done: []*RepairStepResult{{Step: "internet", Status: "skipped", Skip: "headless"}}},
		"unknown fix":       {Step: "dns_direct", Done: []*RepairStepResult{passed(repair.Internet), {Step: "clock", Status: "fixed", Fix: "routes_updated"}}},
		"unknown undone":    {Step: "dns_direct", Done: []*RepairStepResult{passed(repair.Internet), {Step: "clock", Status: "ok", UndoneFix: "x"}}},
		"unknown rollback":  {Step: "dns_direct", Done: []*RepairStepResult{passed(repair.Internet), {Step: "clock", Status: "ok", RolledBack: []string{"x"}}}},
		"step twice":        {Step: "clock", Done: []*RepairStepResult{passed(repair.Internet), passed(repair.Internet)}},
		"step done already": {Step: "internet", Done: []*RepairStepResult{passed(repair.Internet)}},
	} {
		t.Run(name, func(t *testing.T) {
			if got, err := checkRPC(t, context.Background(), request); err == nil {
				t.Errorf("answered %v", got)
			}
		})
	}
}

func verdictRPC(t *testing.T, results ...*RepairStepResult) (*RepairVerdict, error) {
	t.Helper()
	payload, err := proto.Marshal(&RepairVerdictRequest{Results: results})
	if err != nil {
		t.Fatal(err)
	}
	answer, err := Handlers()["CrownRepairVerdict"](context.Background(), payload)
	if err != nil {
		return nil, err
	}
	var verdict RepairVerdict
	if err := proto.Unmarshal(answer, &verdict); err != nil {
		t.Fatal(err)
	}
	return &verdict, nil
}

// The verdict goes through the wire both ways: the results in, repair.Verdict's outcome out.
func TestRepairVerdictRPC(t *testing.T) {
	skipped := func(step repair.Step, reason repair.Skip) *RepairStepResult {
		return &RepairStepResult{Step: string(step), Status: string(repair.Skipped), Skip: string(reason)}
	}
	for name, c := range map[string]struct {
		results []*RepairStepResult
		want    *RepairVerdict
	}{
		"clock": {
			[]*RepairStepResult{failed(repair.Internet, repair.FindingNothingAnswers), skipped(repair.Whitelists, repair.SkipNoInternet),
				{Step: "clock", Status: "fail", Findings: []string{"clock_off"}, Values: map[string]int64{"clock_offset_s": -3600}}},
			&RepairVerdict{Kind: "cause_found", Cause: "clock", NotChecked: []string{"whitelists"}},
		},
		"fixed": {
			[]*RepairStepResult{passed(repair.Internet), {Step: "servers", Status: "fixed", Fix: "switched_server",
				FixChange: &RepairFixChange{Setting: "server", Before: "1", After: "2"},
				Servers:   &RepairServers{Total: 2, Answering: 1, ChosenId: 2, Delays: map[int64]int32{1: -1, 2: 120}}}},
			&RepairVerdict{Kind: "fixed", Fixes: []*RepairVerdictFix{{Step: "servers", Fix: "switched_server"}}},
		},
		"whitelists, servers down": {
			[]*RepairStepResult{passed(repair.Internet), {Step: "whitelists", Status: "ok", Findings: []string{"whitelists_found"}},
				{Step: "servers", Status: "fail", Findings: []string{"no_server_answers"}, Servers: &RepairServers{Total: 3, WhitelistTotal: 1}}},
			&RepairVerdict{Kind: "cause_found", Cause: "whitelists_servers_down"},
		},
		"nothing found": {
			[]*RepairStepResult{passed(repair.Internet), skipped(repair.Service, repair.SkipNotApplicable), passed(repair.DNSVPN)},
			&RepairVerdict{Kind: "unknown", NothingFound: true},
		},
		"not checked": {
			[]*RepairStepResult{passed(repair.Internet), skipped(repair.RUDirect, repair.SkipTimedOut), skipped(repair.Clock, repair.SkipNoTimeSource),
				skipped(repair.Service, repair.SkipNotApplicable)},
			&RepairVerdict{Kind: "unknown", NothingFound: true, NotChecked: []string{"clock", "ru_direct"}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := verdictRPC(t, c.results...)
			if err != nil {
				t.Fatal(err)
			}
			if !proto.Equal(got, c.want) {
				t.Errorf("got %v, want %v", got, c.want)
			}
		})
	}
}

func TestRepairVerdictRefusesBadKeys(t *testing.T) {
	for name, results := range map[string][]*RepairStepResult{
		"client":      {{Step: "other_vpn", Status: "client"}},
		"unknown":     {{Step: "background", Status: "ok"}},
		"finding":     {{Step: "internet", Status: "fail", Findings: []string{"battery_optimized"}}},
		"duplicate":   {passed(repair.Internet), failed(repair.Internet)},
		"cause words": {{Step: "internet", Status: "cause_found"}},
	} {
		t.Run(name, func(t *testing.T) {
			if got, err := verdictRPC(t, results...); err == nil {
				t.Errorf("answered %v", got)
			}
		})
	}
}

// A result keeps every field through parseResults and back.
func TestRepairResultsRoundTrip(t *testing.T) {
	message := &RepairStepResult{
		Step: "servers", Status: "warn", Findings: []string{"current_server_down"}, Fix: "", UndoneFix: "switched_server",
		FixChange:  &RepairFixChange{Setting: "server", Before: "1", After: "2"},
		RolledBack: []string{"subscription_updated"},
		Values:     map[string]int64{"reached": 1},
		Servers:    &RepairServers{Total: 5, Answering: 2, WhitelistTotal: 1, WhitelistAnswering: 1, ChosenId: 3, CurrentAnswers: false, Delays: map[int64]int32{1: -1, 3: 90}},
		Note:       "n", StartedAtMs: 1765400000000, ElapsedMs: 1500,
	}
	results, err := parseResults([]*RepairStepResult{message})
	if err != nil {
		t.Fatal(err)
	}
	if back := stepResultMessage(repair.Servers, results[repair.Servers]); !proto.Equal(back, message) {
		t.Errorf("got %v, want %v", back, message)
	}
}

// logged captures the log of the steps run in f.
func logged(t *testing.T) *strings.Builder {
	t.Helper()
	var b strings.Builder
	saved := log.Writer()
	log.SetOutput(&b)
	t.Cleanup(func() { log.SetOutput(saved) })
	return &b
}

// The log line of a step names the physical network it ran on (#217): «Интернет без VPN», the time and the direct DNS
// on the run's network, «нет физической сети» said as such, the steps on no network without one.
func TestRepairLogNamesTheNetwork(t *testing.T) {
	t.Run("on the internet check's network", func(t *testing.T) {
		f := useChecks(t)
		out := logged(t)
		network := newFakeNetwork("Ethernet")
		// Another network now: the time and the direct DNS still name the run's.
		f.physical = newFakeNetwork("Radmin VPN")
		internet := runInternet(t, f, network, probe([]regime.ProbeOutcome{up}, []regime.ProbeOutcome{up}))
		whitelists := check(t, repair.Whitelists, nil, internet)
		f.clock = func(context.Context, prober.Network) (repairClock, error) {
			return repairClock{Found: true}, nil
		}
		clock := check(t, repair.Clock, nil, internet, whitelists)
		f.direct = func(context.Context, prober.Network, string) (repairDNS, error) {
			return repairDNS{Answered: true}, nil
		}
		check(t, repair.DNSDirect, &RepairInputs{DirectDns: "udp://1.1.1.1", ConnectionMethod: "tun"}, internet, whitelists, clock)
		for _, want := range []string{
			"crown repair: internet on network (Ethernet) -> ok map[asked:2 reached:2]\n",
			"crown repair: whitelists -> ok",
			"crown repair: clock on network (Ethernet) -> ok",
			"crown repair: dns_direct on network (Ethernet) -> ok\n",
		} {
			if !strings.Contains(out.String(), want) {
				t.Errorf("log %q has no %q", out.String(), want)
			}
		}
		if strings.Contains(out.String(), "whitelists on") || strings.Contains(out.String(), "Radmin") {
			t.Errorf("log %q names a network for the whitelists or the network now", out.String())
		}
	})
	t.Run("nothing answers", func(t *testing.T) {
		f := useChecks(t)
		out := logged(t)
		runInternet(t, f, newFakeNetwork("Ethernet"), probe([]regime.ProbeOutcome{down}, []regime.ProbeOutcome{down}))
		if want := "crown repair: internet on network (Ethernet) -> fail nothing_answers map[asked:2 reached:0]\n"; !strings.Contains(out.String(), want) {
			t.Errorf("log %q has no %q", out.String(), want)
		}
	})
	t.Run("the time without the internet check", func(t *testing.T) {
		f := useChecks(t)
		out := logged(t)
		f.physical = newFakeNetwork("Wi-Fi")
		f.clock = func(context.Context, prober.Network) (repairClock, error) { return repairClock{}, nil }
		check(t, repair.Clock, nil, failed(repair.Internet, repair.FindingNothingAnswers))
		if want := "crown repair: clock on network (Wi-Fi) -> skipped (no_time_source)\n"; !strings.Contains(out.String(), want) {
			t.Errorf("log %q has no %q", out.String(), want)
		}
	})
	t.Run("no network", func(t *testing.T) {
		f := useChecks(t)
		out := logged(t)
		runInternet(t, f, nil, prober.Result{})
		if want := "crown repair: internet on no physical network -> fail no_network\n"; !strings.Contains(out.String(), want) {
			t.Errorf("log %q has no %q", out.String(), want)
		}
	})
}
