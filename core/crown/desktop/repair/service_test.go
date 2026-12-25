package repair

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"ThroneCore/crown/redact"
	shared "ThroneCore/crown/repair"
)

// fakeApp answers every check; failing steps fail until a fix's value is in place.
type fakeApp struct {
	mu        sync.Mutex
	facts     Facts
	factsErr  error
	settings  *memSettings
	vpnStarts int
	vpnStops  int
	// sitesNeed: sites_vpn passes only while vpn_mtu has this value.
	sitesNeed string
	coreErr   error
	// onStep runs before a step answers (to cancel mid-run).
	onStep func(shared.Step)
}

func (a *fakeApp) Facts(context.Context) (Facts, error) { return a.facts, a.factsErr }

func (a *fakeApp) CoreStep(_ context.Context, step shared.Step, _ shared.Results) (shared.StepResult, error) {
	if a.onStep != nil {
		a.onStep(step)
	}
	if a.coreErr != nil {
		return shared.StepResult{}, a.coreErr
	}
	r := shared.Ok()
	r.Note = "asked vpn.example-server.net"
	return r, nil
}

func (a *fakeApp) AppStep(_ context.Context, step shared.Step, _ shared.Results) (shared.StepResult, error) {
	if a.onStep != nil {
		a.onStep(step)
	}
	if step == shared.SitesVPN && a.sitesNeed != "" && a.settings.get("vpn_mtu") != a.sitesNeed {
		return shared.Failed(shared.FindingVPNSitesDown), nil
	}
	return shared.Ok(), nil
}

func (a *fakeApp) StartVPN(context.Context) (func() error, error) {
	a.mu.Lock()
	a.vpnStarts++
	a.mu.Unlock()
	return func() error { a.mu.Lock(); a.vpnStops++; a.mu.Unlock(); return nil }, nil
}

func (a *fakeApp) FixesFor(step shared.Step, _ shared.StepResult, _ shared.Results) []Fix {
	if step != shared.SitesVPN {
		return nil
	}
	var out []Fix
	for _, v := range []string{"1400", "1280"} {
		if f, err := NewSettingFix(shared.FixMTULowered, a.settings, "vpn_mtu", v); err == nil {
			out = append(out, f)
		}
	}
	return out
}

// fakePlatform: everything answers clean.
type fakePlatform struct{ service ServiceState }

func (fakePlatform) OS() string { return "windows" }
func (p fakePlatform) Service(context.Context) (ServiceState, error) {
	if p.service == 0 {
		return ServiceRunning, nil
	}
	return p.service, nil
}
func (fakePlatform) FirewallBlocks(context.Context, []string) ([]string, error) { return nil, nil }
func (fakePlatform) DefaultRouteTunnels(context.Context) ([]Adapter, error)     { return nil, nil }
func (fakePlatform) Processes(context.Context) ([]Process, error)               { return nil, nil }
func (fakePlatform) Listeners(context.Context, []int) ([]Listener, error)       { return nil, nil }
func (fakePlatform) ProxySlots(context.Context) ([]ProxySlot, error)            { return nil, nil }
func (fakePlatform) EnableService(context.Context, bool) error                  { return ErrUnsupported }
func (fakePlatform) DisableProxySlot(context.Context, string) (func() error, func() (bool, error), error) {
	return nil, nil, ErrUnsupported
}

func newTestService(t *testing.T, app *fakeApp) *Service {
	t.Helper()
	r := redact.New([]string{"vpn.example-server.net"}, nil, nil, nil, nil)
	return NewService(app, fakePlatform{}, JournalFileIn(t.TempDir()), r)
}

func TestRunFixesKeepsAndCleansOutput(t *testing.T) {
	s := newMem("vpn_mtu", "1500")
	app := &fakeApp{facts: Facts{Method: MethodTUN, VPNConnected: true, Port: 2080}, settings: s, sitesNeed: "1280"}
	svc := newTestService(t, app)
	var phases []Phase
	out, err := svc.Run(t.Context(), OriginLocal, func(p Progress) {
		if p.Step == shared.SitesVPN {
			phases = append(phases, p.Phase)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	res := out.Results[shared.SitesVPN]
	if res.Status != shared.Fixed || res.Fix != shared.FixMTULowered || len(res.RolledBack) != 1 || s.get("vpn_mtu") != "1280" {
		t.Fatalf("sites = %+v mtu=%s", res, s.get("vpn_mtu"))
	}
	if out.Verdict == nil || out.Verdict.Kind != shared.KindFixed {
		t.Fatalf("verdict = %+v", out.Verdict)
	}
	if recs, _ := svc.File.Records(); len(recs) != 0 {
		t.Fatal("kept fix left on disk")
	}
	if !strings.Contains(strings.Join(func() []string {
		var s []string
		for _, p := range phases {
			s = append(s, string(p))
		}
		return s
	}(), ","), "rolled_back") {
		t.Fatalf("phases = %v", phases)
	}
	for _, v := range out.Steps {
		if strings.Contains(v.Details, "example-server") {
			t.Fatalf("server in details: %q", v.Details)
		}
	}
	text, err := svc.UserReport(out)
	if err != nil || strings.Contains(text, "example-server") {
		t.Fatalf("report: %v", err)
	}
	if svc.Last(OriginLocal) != out {
		t.Fatal("local outcome not kept")
	}
}

func TestRunCancelPutsEverythingBack(t *testing.T) {
	s := newMem("vpn_mtu", "1500")
	ctx, cancel := context.WithCancel(t.Context())
	app := &fakeApp{facts: Facts{Method: MethodTUN, VPNConnected: false, Port: 2080}, settings: s, sitesNeed: "1280"}
	svc := newTestService(t, app)
	// Stop right after the fix was kept: on the step after «Сайты через VPN».
	app.onStep = func(step shared.Step) {
		if step == shared.RUDirect {
			cancel()
		}
	}
	out, err := svc.Run(ctx, OriginLocal, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !out.Stopped || out.Verdict != nil {
		t.Fatal("stopped run has a verdict")
	}
	res := out.Results[shared.SitesVPN]
	if res.UndoneFix != shared.FixMTULowered || res.Fix != "" || s.get("vpn_mtu") != "1500" {
		t.Fatalf("sites = %+v mtu=%s", res, s.get("vpn_mtu"))
	}
	if app.vpnStarts != 1 || app.vpnStops != 1 {
		t.Fatalf("vpn %d/%d", app.vpnStarts, app.vpnStops)
	}
	if recs, _ := svc.File.Records(); len(recs) != 0 {
		t.Fatal("records left after a stop")
	}
}

func TestRunCancelledBeforeStartChangesNothing(t *testing.T) {
	s := newMem("vpn_mtu", "1500")
	app := &fakeApp{facts: Facts{Method: MethodTUN}, settings: s, sitesNeed: "1280"}
	svc := newTestService(t, app)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	out, _ := svc.Run(ctx, OriginLocal, nil)
	for step, r := range out.Results {
		if r.Skip != shared.SkipStopped {
			t.Fatalf("%s = %+v", step, r)
		}
	}
	if s.writes != 0 || app.vpnStarts != 0 {
		t.Fatal("cancelled run changed something")
	}
}

func TestRemoteRunDoesNotStartVPNFixOrReplaceUserOutcome(t *testing.T) {
	s := newMem("vpn_mtu", "1500")
	app := &fakeApp{facts: Facts{Method: MethodTUN, VPNConnected: false, Port: 2080}, settings: s, sitesNeed: "1280"}
	svc := newTestService(t, app)
	local, _ := svc.Run(t.Context(), OriginLocal, nil)
	// Back to the user's state for the remote run.
	app.vpnStarts, app.vpnStops = 0, 0
	_ = s.Write("vpn_mtu", "1500")
	s.writes = 0
	remote, err := svc.Run(t.Context(), OriginRemote, nil)
	if err != nil {
		t.Fatal(err)
	}
	if remote.Results[shared.SitesVPN].Skip != shared.SkipVPNOff || remote.Results[shared.DNSVPN].Skip != shared.SkipVPNOff {
		t.Fatalf("remote vpn checks = %+v", remote.Results[shared.SitesVPN])
	}
	if app.vpnStarts != 0 || s.writes != 0 {
		t.Fatal("remote run started the VPN or changed a setting")
	}
	if svc.Last(OriginLocal) != local || svc.Last(OriginRemote) != remote {
		t.Fatal("remote outcome replaced the user's")
	}
}

func TestConcurrentRunIsBusy(t *testing.T) {
	s := newMem("vpn_mtu", "1500")
	started := make(chan struct{})
	release := make(chan struct{})
	app := &fakeApp{facts: Facts{Method: MethodTUN, VPNConnected: true}, settings: s}
	var once sync.Once
	app.onStep = func(shared.Step) {
		once.Do(func() { close(started); <-release })
	}
	svc := newTestService(t, app)
	done := make(chan struct{})
	go func() { _, _ = svc.Run(t.Context(), OriginLocal, nil); close(done) }()
	<-started
	_, err := svc.Run(t.Context(), OriginRemote, nil)
	var busy *BusyError
	if !errors.As(err, &busy) || busy.Running != OriginLocal || svc.Busy() != OriginLocal {
		t.Fatalf("err = %v", err)
	}
	close(release)
	<-done
	if svc.Busy() != "" {
		t.Fatal("still busy")
	}
}

func TestLostCoreAndMissingFactsFailClosed(t *testing.T) {
	app := &fakeApp{factsErr: errors.New("ui gone"), settings: newMem(), coreErr: ErrCoreLost}
	svc := newTestService(t, app)
	out, err := svc.Run(t.Context(), OriginLocal, nil)
	if err != nil {
		t.Fatal(err)
	}
	if r := out.Results[shared.Internet]; r.Status != shared.Skipped || r.Skip != shared.SkipError {
		t.Fatalf("internet = %+v", r)
	}
	if r := out.Results[shared.Service]; r.Skip != shared.SkipError || r.Note != "facts_unavailable" {
		t.Fatalf("service = %+v", r)
	}
	if out.Verdict == nil || out.Verdict.Kind != shared.KindUnknown || !out.Verdict.NotChecked {
		t.Fatalf("verdict = %+v", out.Verdict)
	}
}

func TestRunRefusesUnreadableJournal(t *testing.T) {
	app := &fakeApp{settings: newMem()}
	svc := newTestService(t, app)
	svc.File = &JournalFile{path: t.TempDir(), pending: map[string]bool{}} // a directory: unreadable
	if _, err := svc.Run(t.Context(), OriginLocal, nil); err == nil {
		t.Fatal("ran over an unreadable journal")
	}
	if svc.Busy() != "" {
		t.Fatal("busy after refusal")
	}
}

func TestUnrestoredCarriedToNextRun(t *testing.T) {
	s := newMem("vpn_mtu", "1500")
	ctx, cancel := context.WithCancel(t.Context())
	app := &fakeApp{facts: Facts{Method: MethodTUN, VPNConnected: true}, settings: s, sitesNeed: "1280"}
	app.onStep = func(step shared.Step) {
		if step == shared.RUDirect {
			s.failWrite["vpn_mtu"] = true
			cancel()
		}
	}
	svc := newTestService(t, app)
	out, _ := svc.Run(ctx, OriginLocal, nil)
	if out.Unrestored != 1 || s.get("vpn_mtu") != "1280" {
		t.Fatalf("unrestored = %d mtu=%s", out.Unrestored, s.get("vpn_mtu"))
	}
	if recs, _ := svc.File.Records(); len(recs) != 1 {
		t.Fatal("unrestored change has no record for the next start")
	}
	s.failWrite["vpn_mtu"] = false
	app.onStep, app.sitesNeed = nil, ""
	_, _ = svc.Run(t.Context(), OriginLocal, nil)
	if s.get("vpn_mtu") != "1500" {
		t.Fatal("carried change not put back before the next run")
	}
	if recs, _ := svc.File.Records(); len(recs) != 0 {
		t.Fatal("record left")
	}
}
