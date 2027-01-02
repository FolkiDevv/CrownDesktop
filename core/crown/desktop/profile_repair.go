package desktop

import (
	"context"
	"crypto/sha256"
	"errors"
	"maps"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"time"

	"ThroneCore/crown/desktop/catalog"
	local "ThroneCore/crown/desktop/repair"
	"ThroneCore/crown/redact"
	"ThroneCore/crown/repair"
	"ThroneCore/crown/repair/report"
)

// Only the private library may change this setting. The same small range
// bounds reconstruction of the expected proxy record during recovery.
const (
	firstLibraryPort = 2080
	lastLibraryPort  = 2095
)

type repairView struct {
	ID       int64  `json:"id"`
	Status   string `json:"status"`
	Next     uint16 `json:"next,omitempty"`
	Report   string `json:"report,omitempty"`
	Conflict bool   `json:"conflict,omitempty"`
	Firewall bool   `json:"firewall,omitempty"`
	Proxy    bool   `json:"proxy,omitempty"`
}

type repairResult struct {
	current repair.Step
	checks  repair.Results
	view    repairView
	text    string
	list    profileList
}

type profileRepair struct {
	repairID       int64
	result         repairResult
	probes         *repairSession
	repairProgress <-chan repairProgress
	repaired       <-chan repairResult
	cancelRepair   context.CancelFunc
}

func (w *profileWindow) repairView() *repairView {
	if w.result.view.ID == 0 {
		return nil
	}
	return &w.result.view
}

// Consent belongs to one displayed result. It cannot authorize a different
// port after a refresh, a duplicate click, or a later run.
func (w *profileWindow) repairAction(ctx context.Context, action string, id int64) {
	if w.source.systemDir == "" || w.source.library == nil || !w.state.Visible {
		return
	}
	if action == "stoprepair" {
		if w.cancelRepair != nil && id == w.repairID {
			w.result.view.Status = "stopping"
			w.cancelRepair()
		}
		return
	}
	if !w.canRepair() {
		return
	}
	var offer repairResult
	switch action {
	case "diagnose":
	case "fixport":
		offer = w.result
		if w.cancel != nil || offer.view.Next == 0 || id != offer.view.ID || offer.view.Status != "busy" {
			return
		}
	case "report":
		if id == w.result.view.ID && w.result.text != "" {
			if w.result.view.Report == "" {
				w.result.view.Report = w.result.text
			} else {
				w.result.view.Report = ""
			}
		}
		return
	default:
		return
	}
	w.repairID++
	src, before, runID := w.source, w.list, w.repairID
	op, cancel := context.WithTimeout(ctx, 20*time.Second)
	// Snapshot provider health on the owner. Never read a mutable browser
	// from a worker, and never carry a probe into a different connection.
	run := repairRun{live: w.cancel != nil, probes: w.probes, subscription: w.browser.subscriptionCheck(time.Now())}
	steps, done := make(chan repairProgress, len(repair.Order())+2), make(chan repairResult, 1)
	w.cancelRepair, w.repairProgress, w.repaired = cancel, steps, done
	w.result = repairResult{view: repairView{ID: runID, Status: "checking"}}
	go func() {
		r := src.runChecks(op, before, offer, local.NewPlatform(""), run, func(p repairProgress) {
			select {
			case steps <- p:
			case <-op.Done():
			}
		})
		r.view.ID = runID
		done <- r
	}()
}

func (w *profileWindow) finishRepair(r repairResult) {
	// A Stop can win the event loop even after the read-only worker sent
	// its answer. Never replace a committed port change with "unchanged".
	if w.result.view.Status == "stopping" && r.list.port == 0 {
		r = interruptedRepair(r.checks, repair.SkipStopped)
		r.view.ID = w.repairID
	}
	if r.view.Status == "stopped" {
		r.text = repairText(r.checks, nil, repairMethod(w.list))
	}
	w.cancelRepair()
	w.cancelRepair, w.repairProgress, w.repaired = nil, nil, nil
	if r.list.port != 0 {
		previous := w.list
		w.list = r.list
		w.recheckPeerEdit(previous)
		w.idle()
		r.list = profileList{}
	}
	w.result = r
}

// The DB stays open until the transaction has committed or rolled back.
// A replacement renderer cannot inherit an old offer or a visible report.
func (w *profileWindow) stopRepair() {
	if w.cancelRepair != nil {
		w.cancelRepair()
		w.finishRepair(<-w.repaired)
	}
	w.result = repairResult{}
}

func reserveLibraryPort(ctx context.Context, port uint16) (net.Listener, error) {
	var config net.ListenConfig
	return config.Listen(ctx, "tcp4", net.JoinHostPort(listenAddr, strconv.Itoa(int(port))))
}

func freeLibraryPort(ctx context.Context, except uint16) uint16 {
	for p := uint16(firstLibraryPort); p <= lastLibraryPort && ctx.Err() == nil; p++ {
		if p == except {
			continue
		}
		if l, err := reserveLibraryPort(ctx, p); err == nil {
			_ = l.Close()
			return p
		}
	}
	return 0
}

// In this disconnected preview the port has no legitimate listener. A
// successful OS table read alone cannot prove the loopback bind will work.
// On systems without a socket table, only judge the actual bind, never
// infer that a proxy slot is stale.
func inspectLibraryPort(ctx context.Context, p local.Platform, method local.Method, port uint16) repair.StepResult {
	slots, se := p.ProxySlots(ctx)
	listeners, le := p.Listeners(ctx, local.LocalPorts(int(port), slots))
	scan := local.ProxyPortScan{Slots: slots, SlotsErr: se, Listeners: listeners, ListenersErr: le}
	r := local.DecideProxyPort(local.ProxyPortInputs{Method: method, Port: int(port)}, scan)
	l, err := reserveLibraryPort(ctx, port)
	if err == nil {
		_ = l.Close()
		if r.Has(repair.FindingPortBusy) {
			// A listener bound only to another interface, or one which
			// has already exited, does not justify moving the port.
			scan.Listeners = slices.DeleteFunc(slices.Clone(listeners), func(l local.Listener) bool { return l.Port == int(port) })
			r = local.DecideProxyPort(local.ProxyPortInputs{Method: method, Port: int(port)}, scan)
		}
		if r.Status == repair.Skipped {
			return repair.Ok()
		}
		return r
	}
	if ctx.Err() != nil {
		return repair.NotChecked(repair.SkipStopped)
	}
	if !errors.Is(err, libraryAddressInUse) {
		return repair.NotChecked(repair.SkipError)
	}
	if !r.Has(repair.FindingPortBusy) {
		r.Findings = append(r.Findings, repair.FindingPortBusy)
	}
	r.Status, r.Skip = repair.Fail, ""
	return r
}

// Keep only known result keys, timings and the health probe latency.
// A rule, process name, server or even a core error can contain a literal
// secret the redactor cannot know. Never retain their free text.
func repairProjection(k repair.Step, v repair.StepResult) repair.StepResult {
	status, err := repair.ParseStatus(string(v.Status))
	if err != nil || status == repair.Client {
		return repair.NotChecked(repair.SkipError)
	}
	r := repair.StepResult{Status: status, StartedAtMs: v.StartedAtMs, ElapsedMs: v.ElapsedMs}
	if status == repair.Skipped {
		if r.Skip, err = repair.ParseSkip(string(v.Skip)); err != nil {
			r.Skip = repair.SkipError
		}
	}
	if v.Fix != "" {
		r.Fix, _ = repair.ParseFix(string(v.Fix))
	}
	for _, f := range v.Findings {
		if _, err := repair.ParseFinding(string(f)); err == nil {
			r.Findings = append(r.Findings, f)
		}
	}
	if n, ok := v.Values[repair.ValueLatencyMs]; k == repair.SitesVPN && v.Status == repair.OK && ok && n >= 0 {
		r.Values = map[string]int64{repair.ValueLatencyMs: n}
	}
	// The shared explanation otherwise treats a warning without a
	// finding as "no problem found". Keep a fixed reason for incomplete
	// platform probes, independent of the platform's message.
	if v.Status == repair.Warn && len(r.Findings) == 0 {
		r.Note = "Incomplete check. Some probes did not answer."
	}
	return r
}

func repairMethod(l profileList) local.Method {
	if l.protection.Tun {
		return local.MethodTUN
	}
	if l.system {
		return local.MethodSystemProxy
	}
	return local.MethodProxyOnly
}

func repairText(checks repair.Results, verdict *repair.Outcome, method local.Method) string {
	device := report.Device{OS: runtime.GOOS, App: "Crown", Build: "Simple preview", State: map[string]string{"connection_method": string(method)}}
	text := report.Text(checks, verdict, device, time.Now().UnixMilli(),
		"Subscription checks use saved data. No provider refresh.",
		"Only the selected outbound can be tested, against one configured health endpoint. No direct or all-server probes.")
	return redact.New(nil, nil, nil, nil, nil).RedactText(text)
}

func (out *repairResult) describe(results repair.Results, method local.Method) {
	safe := make(repair.Results, len(results))
	for k, v := range results {
		safe[k] = repairProjection(k, v)
	}
	verdict := repair.Verdict(safe)
	verdict.NotChecked = true // no physical network or all-server scan
	clean := repairText(safe, &verdict, method)
	status := "unknown"
	switch verdict.Cause {
	case repair.CauseOtherVPN:
		status = "conflict"
	case repair.CauseFirewall:
		status = "firewall"
	case repair.CausePortBusy:
		status = "busy"
	}
	port := safe[repair.ProxyPort]
	out.view.Conflict = safe[repair.OtherVPN].Status == repair.Fail
	out.view.Firewall = safe[repair.Firewall].Has(repair.FindingFirewallBlock)
	out.view.Proxy = port.Has(repair.FindingStaleProxy) || port.Has(repair.FindingForeignProxy)
	switch {
	case port.Has(repair.FindingPortBusy):
		status = "busy"
	case port.Fix == repair.FixPortChanged:
		status = "fixed"
	case out.view.Proxy:
		status = "proxy"
	case verdict.NothingFound:
		status = "clear"
	}
	out.view.Status, out.text = status, clean
	// The UI also needs final step statuses when there is no fix to offer.
	// An edit still requires the current busy result, nonce and proposed port.
	out.checks = safe
}

type portReservation func(context.Context, uint16) (net.Listener, error)

type repairRun struct {
	reserve      portReservation
	live         bool
	probes       *repairSession
	subscription repair.StepResult
}

func interruptedRepair(results repair.Results, reason repair.Skip) repairResult {
	status := "failed"
	if reason == repair.SkipStopped {
		status = "stopped"
	}
	checks := repair.Results{}
	for _, step := range repair.Order() {
		if r, ok := results[step]; ok {
			checks[step] = repairProjection(step, r)
		} else {
			checks[step] = repair.NotChecked(reason)
		}
	}
	return repairResult{view: repairView{Status: status}, checks: checks}
}

func (src ProfileSource) localChecks(ctx context.Context, before profileList, offer repairResult, p local.Platform, progress func(string)) repairResult {
	return src.runChecks(ctx, before, offer, p, repairRun{subscription: repair.NotChecked(repair.SkipNoSubscription)}, func(v repairProgress) { progress(v.stage) })
}

func (src ProfileSource) runChecks(ctx context.Context, before profileList, offer repairResult, p local.Platform, run repairRun, publish func(repairProgress)) repairResult {
	method := repairMethod(before)
	results := repair.Results{}
	bad := func() repairResult {
		reason := repair.SkipError
		switch ctx.Err() {
		case context.Canceled:
			reason = repair.SkipStopped
		case context.DeadlineExceeded:
			reason = repair.SkipTimedOut
		}
		return interruptedRepair(results, reason)
	}
	progress := func(stage string, step repair.Step) {
		publish(repairProgress{stage: stage, current: step, checks: maps.Clone(results)})
	}
	out := repairResult{}
	// Applying an offer is the continuation of its local checks. Retain
	// their individual timestamps. Never repeat a system-wide process
	// scan to find out if this particular loopback address is still busy.
	if next := offer.view.Next; next != 0 {
		results = maps.Clone(offer.checks)
		port := results[repair.ProxyPort]
		if run.live || !port.Has(repair.FindingPortBusy) || ctx.Err() != nil {
			return bad()
		}
		progress("recheck", repair.ProxyPort)
		began := time.Now()
		reserve := run.reserve
		if reserve == nil {
			reserve = reserveLibraryPort
		}
		if l, e := reserve(ctx, before.port); e == nil {
			_ = l.Close()
			// The problem cleared while asking. Never move a working port.
			return src.runChecks(ctx, before, repairResult{}, p, run, publish)
		} else if !errors.Is(e, libraryAddressInUse) {
			return bad()
		}
		updated, err := src.saveLibraryPort(ctx, before, next, reserve, func(stage string) { progress(stage, repair.ProxyPort) })
		if err != nil {
			return bad()
		}
		out.list = updated
		port.Status, port.Fix = repair.Fixed, repair.FixPortChanged
		port.ElapsedMs += time.Since(began).Milliseconds()
		port.Findings = slices.DeleteFunc(slices.Clone(port.Findings), func(f repair.Finding) bool { return f == repair.FindingPortBusy })
		if port.Has(repair.FindingForeignProxy) {
			port.Status = repair.Warn
		}
		if port.Has(repair.FindingStaleProxy) {
			port.Status = repair.Fail
		}
		results[repair.ProxyPort] = port
		out.describe(results, method)
		return out
	}
	for _, step := range repair.Order() {
		if ctx.Err() != nil {
			return bad()
		}
		began := time.Now()
		result := repair.NotChecked(repair.SkipNotApplicable)
		switch step {
		case repair.OtherVPN:
			if run.live && before.protection.Tun {
				// No owner-supplied TUN adapter identity. Do not flag our own.
				break
			}
			progress("adapters", step)
			adapters, ae := p.DefaultRouteTunnels(ctx)
			procs, pe := p.Processes(ctx)
			result = local.DecideOtherVPN(local.ConflictInputs{OS: p.OS(), OwnPIDs: []int{os.Getpid()}}, adapters, ae, procs, pe)
		case repair.Service:
			// A local diagnostic never requests elevated service access.
			result = local.DecideService(method, false, local.ServiceUnknown, local.ErrUnsupported)
		case repair.ProxyPort:
			if run.live {
				// The selected connection owns the listener. Never bind,
				// offer a port change or judge an active proxy from a scan.
				break
			}
			progress("port", step)
			result = inspectLibraryPort(ctx, p, method, before.port)
		case repair.Firewall:
			progress("rules", step)
			exe, e := os.Executable()
			if e != nil {
				return bad()
			}
			core := "ThroneCore"
			if runtime.GOOS == "windows" {
				core += ".exe"
			}
			rules, err := p.FirewallBlocks(ctx, []string{exe, filepath.Join(filepath.Dir(exe), core)})
			result = local.DecideFirewall(rules, err)
		case repair.Subscription:
			progress("checking", step)
			result = run.subscription
		case repair.DNSVPN, repair.SitesVPN:
			if !run.live {
				result = repair.NotChecked(repair.SkipVPNOff)
			} else if step == repair.SitesVPN && run.probes != nil {
				progress("checking", step)
				result = run.probes.check(ctx)
			}
		default:
			// Additional network access is outside this owner's scope.
			// TestCurrent cannot stand in for physical, DNS or all-server tests.
		}
		if ctx.Err() != nil {
			return bad()
		}
		result.StartedAtMs, result.ElapsedMs = began.UnixMilli(), time.Since(began).Milliseconds()
		results[step] = repairProjection(step, result)
	}
	if ctx.Err() != nil {
		return bad()
	}
	port := results[repair.ProxyPort]
	if port.Has(repair.FindingPortBusy) {
		out.view.Next = freeLibraryPort(ctx, before.port)
	}
	if ctx.Err() != nil {
		return bad()
	}
	out.describe(results, method)
	return out
}

// The only reversible write is a private SQLite setting. Keep it and the
// generation in one transaction. WAL recovery discards uncommitted changes
// before freshSource reads any setting, even after a process kill. There
// is no second file whose acknowledgement could race a newer user edit.
func (src ProfileSource) changeLibraryPort(ctx context.Context, before profileList, next uint16, progress func(string)) (profileList, error) {
	return src.saveLibraryPort(ctx, before, next, reserveLibraryPort, progress)
}

func (src ProfileSource) saveLibraryPort(ctx context.Context, before profileList, next uint16, reserve portReservation, progress func(string)) (profileList, error) {
	stale := func() (profileList, error) { return profileList{}, catalog.ErrChanged }
	if src.systemDir == "" || src.library == nil || next < firstLibraryPort || next > lastLibraryPort || next == before.port || before.port == 0 {
		return stale()
	}
	// A rejected SQLite COMMIT can leave the transaction open even
	// though database/sql has already marked the Tx done. Keep the
	// connection until that transaction is gone, including on retry.
	conn, err := src.DB.Conn(ctx)
	if err != nil {
		return stale()
	}
	defer conn.Close()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return stale()
	}
	defer tx.Rollback()
	var generation int64
	var prefs []byte
	if tx.QueryRowContext(ctx, readLibrarySettings).Scan(&generation, &prefs) != nil || generation != before.generation || sha256.Sum256(prefs) != before.settings {
		return stale()
	}
	if !changedOne(tx.ExecContext(ctx, "UPDATE settings SET value=? WHERE key='inbound_socks_port' AND value=?", strconv.Itoa(int(next)), strconv.Itoa(int(before.port)))) ||
		updateLibrarySettings(ctx, tx, generation, prefs, prefs) != nil {
		return stale()
	}
	progress("verifying")
	req, err := src.listener(ctx, tx, prefs, before.view)
	if err != nil || req.Listener.Host != listenAddr || req.Listener.Port != next {
		return stale()
	}
	l, err := reserve(ctx, next)
	if err != nil {
		return stale()
	}
	defer l.Close()
	if ctx.Err() != nil {
		return stale()
	}
	if tx.Commit() != nil {
		// SQLite may already have rolled back on its own.
		_, _ = conn.ExecContext(context.WithoutCancel(ctx), "ROLLBACK")
		return stale()
	}
	before.port = next
	before.generation++
	return before, nil
}
