package repair

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	shared "ThroneCore/crown/repair"
	"ThroneCore/crown/repair/report"
)

// Origin says who started a run.
type Origin string

const (
	// OriginLocal is the user's run from the UI.
	OriginLocal Origin = "local"
	// OriginRemote is a run asked for from outside (support, #109): it never starts a VPN that is off, applies no
	// fix, and its outcome never replaces the user's.
	OriginRemote Origin = "remote"
)

// BusyError: another run is in progress; nothing was started.
type BusyError struct{ Running Origin }

func (e *BusyError) Error() string { return "repair: a " + string(e.Running) + " run is in progress" }

// ErrCoreLost: the core stopped answering. ErrJournalUnreadable and it stop a run before it changes anything.
var ErrCoreLost = errors.New("repair: core lost")

// Facts are the client's state at the start of a run. A run without facts changes nothing: every client check is
// «не проверено: error».
type Facts struct {
	Method         Method
	VPNConnected   bool
	CorePrivileged bool
	// Port is Crown's local mixed port.
	Port int
	// OwnPIDs: this process, Crown's core, its own TUN service.
	OwnPIDs []int
	// OwnTunPrefix: the name of Crown's TUN adapter.
	OwnTunPrefix string
	// Programs: Crown's executables, for the firewall rules.
	Programs []string
}

// App is the rest of the client: the core, the connection and the settings. The parent wires it; tests fake it.
type App interface {
	Facts(ctx context.Context) (Facts, error)
	// CoreStep runs a check the core owns (the plan's OwnerCore, DNSVPN included).
	CoreStep(ctx context.Context, step shared.Step, done shared.Results) (shared.StepResult, error)
	// AppStep runs a client check that needs the app's state: subscription, servers, sites_vpn.
	AppStep(ctx context.Context, step shared.Step, done shared.Results) (shared.StepResult, error)
	// StartVPN raises the VPN for the checks through it and returns how to stop it again.
	StartVPN(ctx context.Context) (stop func() error, err error)
	// FixesFor returns the app's fixes for a failed check (settings: DNS, MTU, server, port), in the order to try.
	FixesFor(step shared.Step, result shared.StepResult, done shared.Results) []Fix
}

// Redactor cleans free text of servers, subscriptions and secrets (ThroneCore/crown/redact.Redactor).
type Redactor interface{ RedactText(string) string }

// Phase is what a run does with a step now.
type Phase string

const (
	PhaseChecking   Phase = "checking"
	PhaseFixing     Phase = "fixing"
	PhaseRechecking Phase = "rechecking"
	PhaseRolledBack Phase = "rolled_back"
	PhaseDone       Phase = "done"
)

// Progress is one event for the UI: keys only, no free text.
type Progress struct {
	Origin Origin
	Step   shared.Step
	Phase  Phase
	Status shared.Status
	Fix    shared.Fix
}

// StepView is one step as the UI shows it: the keys, the explanation line of the shared report, and the details
// cleaned by the Redactor (empty without one: no raw text ever leaves the service).
type StepView struct {
	Step        shared.Step
	Status      shared.Status
	Findings    []shared.Finding
	Skip        shared.Skip
	Fix         shared.Fix
	Explanation string
	Details     string
}

// Outcome is a finished (or stopped) run.
type Outcome struct {
	Origin  Origin
	Results shared.Results
	// Verdict is nil for a stopped run.
	Verdict *shared.Outcome
	Stopped bool
	Steps   []StepView
	// Unrestored: changes that could not be put back; retried before the next run and at the next start.
	Unrestored int
	EndedAtMs  int64
}

// Service runs «Починка» on the client: one run at a time, its journal on disk, the changes of earlier runs that
// could not be put back carried to the next run.
type Service struct {
	App      App
	Platform Platform
	File     *JournalFile
	Redactor Redactor
	// Device describes the computer for the reports.
	Device report.Device
	// ProbeTimeout bounds each OS probe (10 s by default).
	ProbeTimeout time.Duration

	now func() time.Time

	mu     sync.Mutex
	active *Origin
	carry  *Journal
	last   map[Origin]*Outcome
}

// NewService returns a service over app, the platform and the journal file.
func NewService(app App, platform Platform, file *JournalFile, redactor Redactor) *Service {
	return &Service{App: app, Platform: platform, File: file, Redactor: redactor, now: time.Now,
		carry: NewJournal(file), last: map[Origin]*Outcome{}}
}

// Last returns the last outcome of origin; a remote run never replaces the local one.
func (s *Service) Last(origin Origin) *Outcome {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.last[origin]
}

// Busy returns the origin of the run in progress, or "".
func (s *Service) Busy() Origin {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active == nil {
		return ""
	}
	return *s.active
}

func (s *Service) probeCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	d := s.ProbeTimeout
	if d <= 0 {
		d = 10 * time.Second
	}
	return context.WithTimeout(ctx, d)
}

// run is the state of one run.
type run struct {
	s        *Service
	origin   Origin
	journal  *Journal
	facts    Facts
	factsErr error
	results  shared.Results
	progress func(Progress)
	vpnTried bool
	vpnSkip  shared.Skip
}

func (r *run) emit(step shared.Step, phase Phase, status shared.Status, fix shared.Fix) {
	if r.progress != nil {
		r.progress(Progress{Origin: r.origin, Step: step, Phase: phase, Status: status, Fix: fix})
	}
}

// Run runs every check in the plan's order. Cancelling ctx (the user's stop, a lost UI) stops it: the steps not done
// are «не проверено: stopped», every change is put back, and the outcome has no verdict. A second Run while one is in
// progress returns *BusyError and touches nothing.
func (s *Service) Run(ctx context.Context, origin Origin, progress func(Progress)) (*Outcome, error) {
	if origin != OriginLocal && origin != OriginRemote {
		return nil, fmt.Errorf("repair: unknown origin %q", origin)
	}
	s.mu.Lock()
	if s.active != nil {
		running := *s.active
		s.mu.Unlock()
		return nil, &BusyError{Running: running}
	}
	s.active = &origin
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.active = nil
		s.mu.Unlock()
	}()

	// The journal file must be readable before anything is changed: a run that could not record its changes could
	// not put them back after a crash.
	if s.File != nil {
		if _, err := s.File.Records(); err != nil {
			return nil, err
		}
	}
	// Earlier changes that could not be put back go first, so this run reads the user's values.
	if ctx.Err() == nil {
		s.carry.RetryFailed()
	}

	r := &run{s: s, origin: origin, journal: NewJournal(s.File), results: shared.Results{}, progress: progress}
	r.journal.Atomically = s.carry.Atomically
	if s.App == nil {
		r.factsErr = errors.New("repair: no app")
	} else {
		r.facts, r.factsErr = s.App.Facts(ctx)
	}

	for _, step := range shared.Order() {
		if ctx.Err() != nil {
			r.results[step] = shared.NotChecked(shared.SkipStopped)
			continue
		}
		if reason := shared.SkipReason(step, r.results); reason != "" {
			r.results[step] = shared.NotChecked(reason)
			r.emit(step, PhaseDone, shared.Skipped, "")
			continue
		}
		r.results[step] = r.checkAndFix(ctx, step)
		// The VPN raised for the checks through it stays only while «Сайты через VPN» passes.
		if step == shared.SitesVPN && !r.results[step].Status.Passed() && ctx.Err() == nil {
			r.journal.RestoreKeptBy(shared.SitesVPN)
		}
	}

	stopped := ctx.Err() != nil
	if stopped {
		for _, e := range r.journal.RestoreAll() {
			if e.Kind == "" || !e.Reversed() {
				continue
			}
			res := r.results[e.Step]
			if res.Fix == e.Kind {
				res.UndoneFix, res.Fix = e.Kind, ""
				if res.Status == shared.Fixed {
					res.Status = shared.Fail
				}
				r.results[e.Step] = res
			}
		}
	}
	// What could not be put back is carried to the next run; its record stays on disk for the next start.
	s.carry.Adopt(r.journal.TakeRetriable())

	out := s.outcome(origin, r.results, stopped)
	out.Unrestored = len(r.journal.Unrestored()) + len(s.carry.Unrestored())
	s.mu.Lock()
	s.last[origin] = out
	s.mu.Unlock()
	return out, nil
}

func (s *Service) outcome(origin Origin, results shared.Results, stopped bool) *Outcome {
	out := &Outcome{Origin: origin, Results: results, Stopped: stopped, EndedAtMs: s.now().UnixMilli()}
	if !stopped {
		v := shared.Verdict(results)
		out.Verdict = &v
	}
	for _, step := range shared.Order() {
		res, ok := results[step]
		if !ok {
			continue
		}
		view := StepView{Step: step, Status: res.Status, Findings: slices.Clone(res.Findings), Skip: res.Skip,
			Fix: res.Fix, Explanation: report.Explain(step, res)}
		if s.Redactor != nil && res.Note != "" {
			view.Details = s.Redactor.RedactText(res.Note)
		}
		out.Steps = append(out.Steps, view)
	}
	return out
}

// UserReport is the Отчёт «Починки» the user exports: the shared report text, cleaned. Without a Redactor there is
// no report (fail closed).
func (s *Service) UserReport(out *Outcome) (string, error) {
	if s.Redactor == nil {
		return "", errors.New("repair: no redactor")
	}
	return s.Redactor.RedactText(report.Text(out.Results, out.Verdict, s.Device, out.EndedAtMs)), nil
}

// LogBundle is the Пакет журнала sent to support: the archive of the shared report package, every file cleaned by
// redactor. It is a separate action from UserReport and needs the full redactor of the report package.
func (s *Service) LogBundle(out *Outcome, log, config string, redactor report.Redactor) ([]byte, error) {
	if redactor == nil {
		return nil, errors.New("repair: no redactor")
	}
	return report.Archive(report.Input{Results: out.Results, Verdict: out.Verdict, Device: s.Device, Log: log,
		Config: config, CreatedAt: out.EndedAtMs}, redactor)
}

// checkAndFix runs step, and for a failure tries its fixes one by one: record, apply, recheck, keep or put back.
func (r *run) checkAndFix(ctx context.Context, step shared.Step) shared.StepResult {
	r.emit(step, PhaseChecking, "", "")
	res := r.check(ctx, step)
	if res.Status != shared.Fail || r.origin == OriginRemote || ctx.Err() != nil {
		r.emit(step, PhaseDone, res.Status, "")
		return res
	}
	for _, fix := range r.fixesFor(step, res) {
		if ctx.Err() != nil {
			break
		}
		r.emit(step, PhaseFixing, res.Status, fix.Kind())
		entry, err := recordFix(r.journal, step, fix)
		if err != nil {
			// Not on disk, not made.
			continue
		}
		if err := fix.Apply(ctx); err != nil || ctx.Err() != nil {
			if ctx.Err() != nil {
				// The stop puts it back with everything else.
				break
			}
			r.journal.Restore(entry)
			res.RolledBack = append(res.RolledBack, fix.Kind())
			r.emit(step, PhaseRolledBack, res.Status, fix.Kind())
			continue
		}
		r.emit(step, PhaseRechecking, res.Status, fix.Kind())
		again := r.check(ctx, step)
		if ctx.Err() != nil {
			break
		}
		if again.Status.Passed() {
			r.journal.Keep(entry)
			again.Status, again.Fix, again.FixChange = shared.Fixed, fix.Kind(), fix.Change()
			again.RolledBack = res.RolledBack
			r.emit(step, PhaseDone, again.Status, fix.Kind())
			return again
		}
		r.journal.Restore(entry)
		res.RolledBack = append(res.RolledBack, fix.Kind())
		r.emit(step, PhaseRolledBack, res.Status, fix.Kind())
	}
	r.emit(step, PhaseDone, res.Status, "")
	return res
}

func (r *run) fixesFor(step shared.Step, res shared.StepResult) []Fix {
	var fixes []Fix
	switch {
	case step == shared.Service && res.Has(shared.FindingServiceStopped):
		fixes = append(fixes, &serviceFix{p: r.s.Platform})
	case step == shared.ProxyPort && res.Has(shared.FindingStaleProxy):
		fixes = append(fixes, &staleProxyFix{s: r.s, port: r.facts.Port})
	}
	if r.s.App != nil {
		fixes = append(fixes, r.s.App.FixesFor(step, res, r.results)...)
	}
	return fixes
}

// check runs one step without fixing it.
func (r *run) check(ctx context.Context, step shared.Step) shared.StepResult {
	started := r.s.now()
	res := r.checkOnce(ctx, step)
	res.StartedAtMs, res.ElapsedMs = started.UnixMilli(), r.s.now().Sub(started).Milliseconds()
	return res
}

func errorResult(err error) shared.StepResult {
	switch {
	case errors.Is(err, context.Canceled):
		return shared.NotChecked(shared.SkipStopped)
	case errors.Is(err, context.DeadlineExceeded):
		return shared.NotChecked(shared.SkipTimedOut)
	case errors.Is(err, ErrCoreLost):
		return notChecked(shared.SkipError, "core_lost")
	default:
		// A neutral word: the error text may quote a server or a path.
		return notChecked(shared.SkipError, "error")
	}
}

func (r *run) checkOnce(ctx context.Context, step shared.Step) shared.StepResult {
	if step == shared.DNSVPN || step == shared.SitesVPN {
		if skip := r.ensureVPN(ctx); skip != "" {
			return shared.NotChecked(skip)
		}
	}
	if shared.OwnerOf(step) == shared.OwnerCore {
		if r.s.App == nil {
			return notChecked(shared.SkipError, "no_app")
		}
		res, err := r.s.App.CoreStep(ctx, step, r.results)
		if err != nil {
			return errorResult(err)
		}
		return res
	}
	switch step {
	case shared.OtherVPN, shared.Service, shared.ProxyPort, shared.Firewall:
		if r.factsErr != nil {
			return notChecked(shared.SkipError, "facts_unavailable")
		}
		if r.s.Platform == nil {
			return notChecked(shared.SkipUnsupportedOS, "")
		}
		return r.osCheck(ctx, step)
	default:
		if r.s.App == nil {
			return notChecked(shared.SkipError, "no_app")
		}
		res, err := r.s.App.AppStep(ctx, step, r.results)
		if err != nil {
			return errorResult(err)
		}
		return res
	}
}

func (r *run) osCheck(ctx context.Context, step shared.Step) shared.StepResult {
	pctx, cancel := r.s.probeCtx(ctx)
	defer cancel()
	p, f := r.s.Platform, r.facts
	switch step {
	case shared.OtherVPN:
		adapters, aerr := p.DefaultRouteTunnels(pctx)
		procs, perr := p.Processes(pctx)
		return DecideOtherVPN(ConflictInputs{OwnTunActive: f.VPNConnected && f.Method == MethodTUN,
			OwnTunPrefix: f.OwnTunPrefix, OS: p.OS(), OwnPIDs: f.OwnPIDs}, adapters, aerr, procs, perr)
	case shared.Service:
		state, err := p.Service(pctx)
		return DecideService(f.Method, f.CorePrivileged, state, err)
	case shared.Firewall:
		rules, err := p.FirewallBlocks(pctx, f.Programs)
		return DecideFirewall(rules, err)
	default:
		return DecideProxyPort(ProxyPortInputs{Port: f.Port, Method: f.Method, VPNConnected: f.VPNConnected,
			OwnPIDs: f.OwnPIDs}, scanProxy(pctx, p, f.Port))
	}
}

func scanProxy(ctx context.Context, p Platform, port int) ProxyPortScan {
	var scan ProxyPortScan
	scan.Slots, scan.SlotsErr = p.ProxySlots(ctx)
	scan.Listeners, scan.ListenersErr = p.Listeners(ctx, LocalPorts(port, scan.Slots))
	return scan
}

// ensureVPN: "" when the VPN is up (or was raised now for the checks); else why the checks through it cannot run. A
// remote run never raises it. A VPN raised here is a journal entry kept only while «Сайты через VPN» passes, never
// retried by a later run (it could stop a VPN the user started since).
func (r *run) ensureVPN(ctx context.Context) shared.Skip {
	if r.factsErr != nil {
		return shared.SkipError
	}
	if r.facts.VPNConnected {
		return ""
	}
	if r.vpnTried {
		return r.vpnSkip
	}
	r.vpnTried = true
	if r.origin == OriginRemote || r.s.App == nil {
		r.vpnSkip = shared.SkipVPNOff
		return r.vpnSkip
	}
	var stop func() error
	entry, err := r.journal.Record(shared.SitesVPN, "", RecordOptions{KeepIf: shared.SitesVPN, NotRetriable: true},
		func() error {
			if stop == nil {
				return nil
			}
			return stop()
		})
	if err != nil {
		r.vpnSkip = shared.SkipVPNStartFailed
		return r.vpnSkip
	}
	stop, err = r.s.App.StartVPN(ctx)
	if err != nil {
		r.journal.Restore(entry)
		r.vpnSkip = shared.SkipVPNStartFailed
		return r.vpnSkip
	}
	return ""
}

// serviceFix enables the TUN service (service_started).
type serviceFix struct{ p Platform }

func (f *serviceFix) Kind() shared.Fix                { return shared.FixServiceStarted }
func (f *serviceFix) Change() *shared.FixChange       { return nil }
func (f *serviceFix) Apply(ctx context.Context) error { return f.p.EnableService(ctx, true) }
func (f *serviceFix) Restore() error                  { return f.p.EnableService(context.Background(), false) }
func (f *serviceFix) Reversible() bool                { return true }
func (f *serviceFix) StillApplied() (bool, error) {
	state, err := f.p.Service(context.Background())
	return state == ServiceRunning, err
}

// staleProxyFix switches off every system proxy slot that is stale right before the write (stale_proxy_cleared). A
// proxy another live app set is never touched; a slot changed since is not put back.
type staleProxyFix struct {
	s        *Service
	port     int
	restores []func() error
	stillOff []func() (bool, error)
}

func (f *staleProxyFix) Kind() shared.Fix          { return shared.FixStaleProxyCleared }
func (f *staleProxyFix) Change() *shared.FixChange { return nil }
func (f *staleProxyFix) Reversible() bool          { return true }

func (f *staleProxyFix) Apply(ctx context.Context) error {
	pctx, cancel := f.s.probeCtx(ctx)
	defer cancel()
	scan := scanProxy(pctx, f.s.Platform, f.port)
	if scan.SlotsErr != nil || scan.ListenersErr != nil {
		return errors.Join(errors.New("repair: proxy not read, nothing switched off"), scan.SlotsErr, scan.ListenersErr)
	}
	byPort := map[int][]Listener{}
	for _, l := range scan.Listeners {
		byPort[l.Port] = append(byPort[l.Port], l)
	}
	var errs []error
	for _, slot := range scan.Slots {
		if !staleSlot(slot, byPort) {
			continue
		}
		restore, still, err := f.s.Platform.DisableProxySlot(pctx, slot.ID)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		f.restores, f.stillOff = append(f.restores, restore), append(f.stillOff, still)
	}
	if len(f.restores) == 0 {
		return errors.Join(append(errs, errors.New("repair: no stale proxy switched off"))...)
	}
	return errors.Join(errs...)
}

func (f *staleProxyFix) StillApplied() (bool, error) {
	for _, still := range f.stillOff {
		ok, err := still()
		if err != nil || !ok {
			return false, err
		}
	}
	return true, nil
}

func (f *staleProxyFix) Restore() error {
	var errs []error
	for i := len(f.restores) - 1; i >= 0; i-- {
		errs = append(errs, f.restores[i]())
	}
	return errors.Join(errs...)
}
