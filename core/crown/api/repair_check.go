package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"ThroneCore/crown/prober"
	"ThroneCore/crown/regime"
	"ThroneCore/crown/repair"
)

func init() { repairCheck = RepairCheck }

const (
	// RepairStepTimeout bounds a check of the core (S/repair/RepairEngine.kt defaultTimeout).
	RepairStepTimeout = 30 * time.Second
	// RepairVPNStepTimeout bounds «DNS через VPN»: the client may first start the connection for it.
	RepairVPNStepTimeout = 150 * time.Second
	// ClockToleranceS: a clock off by more seconds than this is a problem (connection-repair «Проверка времени на
	// устройстве»). Seconds, as the Date header tells the time.
	ClockToleranceS = 60
)

var (
	// repairTimeout is the time limit of a core step; tests shorten it.
	repairTimeout = func(step repair.Step) time.Duration {
		if step == repair.DNSVPN {
			return RepairVPNStepTimeout
		}
		return RepairStepTimeout
	}
	// repairNow is the clock of started_at_ms and elapsed_ms; tests fix it.
	repairNow = time.Now
)

// repairRun is what one run of «Починка» keeps between its steps: the answers of «Интернет без VPN», which
// «Белые списки» and «Российские сайты напрямую» read again, and the physical network it ran on, which the time and
// the direct DNS use too. The client's done tells the runs apart: a step asked with nothing done starts a new run.
// One run at a time: the client runs «Починка» once.
type repairRun struct {
	access sync.Mutex
	// generation grows with every new run: a check of a run before must not leave its answers to this one.
	generation uint64
	network    prober.Network
	probe      *prober.Result
}

var run repairRun

// begin starts a new run when done is empty and returns the generation of the run the step belongs to.
func (r *repairRun) begin(newRun bool) uint64 {
	r.access.Lock()
	defer r.access.Unlock()
	if newRun {
		r.generation++
		r.network, r.probe = nil, nil
	}
	return r.generation
}

// remember keeps the answers of «Интернет без VPN» while the run is generation.
func (r *repairRun) remember(generation uint64, network prober.Network, probe *prober.Result) {
	r.access.Lock()
	defer r.access.Unlock()
	if r.generation == generation {
		r.network, r.probe = network, probe
	}
}

// answers are the remembered answers of the run generation; nil and nil when there are none.
func (r *repairRun) answers(generation uint64) (prober.Network, *prober.Result) {
	r.access.Lock()
	defer r.access.Unlock()
	if r.generation != generation {
		return nil, nil
	}
	return r.network, r.probe
}

// repairStep runs one check of the core in the run generation.
type repairStep struct {
	generation uint64
	inputs     *RepairInputs
}

// RepairCheck answers CrownRepairCheck (S/repair/RepairEngine.kt runOne, DeviceRepairChecks.kt run):
//   - a step whose prerequisite in done did not pass is skipped with repair.SkipReason;
//   - the client's step is answered with status client;
//   - the core's step runs its network check within repairTimeout: one that runs out is skipped/timed_out, one that
//     fails or panics skipped/error with a note.
//
// A step the client stops (its call cancelled) answers the cancellation as the call's error.
func RepairCheck(ctx context.Context, request *RepairCheckRequest) (*RepairStepResult, error) {
	step, err := repair.ParseStep(request.GetStep())
	if err != nil {
		return nil, err
	}
	done, err := parseResults(request.GetDone())
	if err != nil {
		return nil, err
	}
	if _, ok := done[step]; ok {
		return nil, fmt.Errorf("repair: step %q is done already", step)
	}
	inputs := request.GetInputs()
	generation := run.begin(len(done) == 0)
	started := repairNow()
	if reason := repair.SkipReason(step, done); reason != "" {
		return stepResultMessage(step, stamped(repair.NotChecked(reason), started)), nil
	}
	if repair.OwnerOf(step) == repair.OwnerClient {
		return &RepairStepResult{Step: string(step), Status: string(repair.Client)}, nil
	}
	result, on, err := runCoreStep(ctx, step, repairStep{generation: generation, inputs: inputs})
	if err != nil {
		return nil, err
	}
	log.Print(logLine(step, on, result))
	return stepResultMessage(step, stamped(result, started)), nil
}

// stamped puts when the check started and how long it took on result.
func stamped(result repair.StepResult, started time.Time) repair.StepResult {
	result.StartedAtMs = started.UnixMilli()
	result.ElapsedMs = repairNow().Sub(started).Milliseconds()
	return result
}

// logLine is the line of a step's result for the log; on names the physical network the check ran on (stepOn), empty
// for a check that ran on none.
func logLine(step repair.Step, on string, result repair.StepResult) string {
	if on == "" {
		return fmt.Sprintf("crown repair: %s -> %s", step, describe(result))
	}
	return fmt.Sprintf("crown repair: %s on %s -> %s", step, on, describe(result))
}

// runCoreStep runs the core's check of step within its time limit and returns its result and the physical network it
// ran on (stepOn), empty when it ran on none or did not answer in time. Only the cancellation of ctx is an error.
func runCoreStep(ctx context.Context, step repair.Step, s repairStep) (repair.StepResult, string, error) {
	stepCtx, cancel := context.WithTimeout(ctx, repairTimeout(step))
	defer cancel()
	type outcome struct {
		result repair.StepResult
		on     string
		err    error
	}
	// Buffered: a check that ignores its context and ends after the limit must not block forever.
	answer := make(chan outcome, 1)
	go func() {
		defer func() {
			if p := recover(); p != nil {
				answer <- outcome{err: fmt.Errorf("panic: %v", p)}
			}
		}()
		result, on, err := s.check(stepCtx, step)
		answer <- outcome{result, on, err}
	}()
	var o outcome
	select {
	case o = <-answer:
	case <-stepCtx.Done():
	}
	switch {
	case ctx.Err() != nil:
		return repair.StepResult{}, "", ctx.Err()
	case errors.Is(stepCtx.Err(), context.DeadlineExceeded):
		// Also a check that answered as its time ran out: what it found then is the timeout's doing.
		return repair.NotChecked(repair.SkipTimedOut), o.on, nil
	case o.err != nil:
		result := repair.NotChecked(repair.SkipError)
		result.Note = o.err.Error()
		return result, o.on, nil
	default:
		return o.result, o.on, nil
	}
}

// check runs the core's step (S/repair/DeviceRepairChecks.kt) and names the physical network it ran on (stepOn):
// «Интернет без VPN», the time and the direct DNS run on one; the other steps on none.
func (s repairStep) check(ctx context.Context, step repair.Step) (repair.StepResult, string, error) {
	switch step {
	case repair.Internet:
		return s.internet(ctx)
	case repair.Whitelists:
		return s.whitelists(), "", nil
	case repair.Clock:
		network := s.network()
		result, err := s.clock(ctx, network)
		return result, stepOn(network), err
	case repair.DNSDirect:
		network := s.network()
		result, err := s.directDNS(ctx, network)
		return result, stepOn(network), err
	case repair.DNSVPN:
		result, err := s.vpnDNS(ctx)
		return result, "", err
	case repair.RUDirect:
		return s.russianSites(), "", nil
	default:
		return repair.StepResult{}, "", fmt.Errorf("repair: %q is no step of the core", step)
	}
}

// stepOn names network for the log line of a step (logLine): its interface, index and gateways where it tells them, as
// prober.Physical does; "no physical network" for none.
func stepOn(network prober.Network) string {
	if network == nil {
		return "no physical network"
	}
	if named, ok := network.(fmt.Stringer); ok {
		return named.String()
	}
	return "a physical network"
}

// internet: «Интернет без VPN». Every address of the configuration through the physical network; its answers stay for
// the rest of the run.
func (s repairStep) internet(ctx context.Context) (repair.StepResult, string, error) {
	measured, err := repairNet.Internet(ctx, CheckConfig())
	if err != nil {
		return repair.StepResult{}, "", err
	}
	on := stepOn(measured.Network)
	if measured.Network == nil {
		return repair.Failed(repair.FindingNoNetwork), on, nil
	}
	if ctx.Err() != nil {
		// Cut short: the answers prove nothing and must not stay for the run.
		return repair.StepResult{}, on, ctx.Err()
	}
	probe := measured.Result
	run.remember(s.generation, measured.Network, &probe)
	all := len(probe.Allowed) + len(probe.Blocked)
	reached := reachable(probe.Allowed) + reachable(probe.Blocked)
	values := map[string]int64{repair.ValueReached: int64(reached), repair.ValueAsked: int64(all)}
	result := repair.Ok()
	if probe.Regime() == regime.NoInternet {
		result = repair.Failed(repair.FindingNothingAnswers)
	}
	result.Values = values
	return result, on, nil
}

// whitelists: «Белые списки в сети», the answers of «Интернет без VPN» told apart by regime.Classify. An answer that
// is not whole (an allowed address silent while the others say whitelists, or the network gone during the check) is a
// warning: the finding may be wrong.
func (s repairStep) whitelists() repair.StepResult {
	_, probe := run.answers(s.generation)
	if probe == nil {
		return noteError("no answers of the internet check in this run")
	}
	finding := repair.FindingNoWhitelists
	if probe.Regime() == regime.Whitelist {
		finding = repair.FindingWhitelistsFound
	}
	if probe.Partial() || probe.Inconclusive() {
		return repair.Warning(finding)
	}
	return repair.Ok(finding)
}

// clock: «Время на устройстве». It needs a physical network, not a passed internet check: a clock far off breaks the
// HTTPS of «Интернет без VPN», and netcheck still tells the time over HTTP. Without any physical network it is
// skipped/no_internet, as in Kotlin. network is the run's (repairStep.network).
func (s repairStep) clock(ctx context.Context, network prober.Network) (repair.StepResult, error) {
	if network == nil {
		return repair.NotChecked(repair.SkipNoInternet), nil
	}
	measured, err := repairNet.Clock(ctx, network, CheckConfig())
	if err != nil {
		return repair.StepResult{}, err
	}
	if !measured.Found {
		return repair.NotChecked(repair.SkipNoTimeSource), nil
	}
	result := repair.Ok()
	if offset := measured.OffsetSeconds; offset > ClockToleranceS || offset < -ClockToleranceS {
		result = repair.Failed(repair.FindingClockOff)
	}
	result.Values = map[string]int64{repair.ValueClockOffsetS: measured.OffsetSeconds}
	return result, nil
}

// directDNS: «DNS напрямую», the direct DNS server of the settings through network, the run's (repairStep.network).
func (s repairStep) directDNS(ctx context.Context, network prober.Network) (repair.StepResult, error) {
	if network == nil {
		return repair.NotChecked(repair.SkipNoInternet), nil
	}
	measured, err := repairNet.DirectDNS(ctx, network, s.inputs.GetDirectDns(), CheckConfig())
	if err != nil {
		return repair.StepResult{}, err
	}
	switch {
	case measured.Unsupported:
		return repair.NotChecked(repair.SkipUnsupportedDNS), nil
	case measured.Answered:
		return repair.Ok(), nil
	default:
		return withNote(repair.Failed(repair.FindingDNSNoAnswer), measured.Note), nil
	}
}

// vpnDNS: «DNS через VPN», a blocked name through the running core with the remote DNS server of its config.
func (s repairStep) vpnDNS(ctx context.Context) (repair.StepResult, error) {
	if !s.inputs.GetVpnConnected() {
		return repair.NotChecked(repair.SkipVPNOff), nil
	}
	measured, err := repairNet.VPNDNS(ctx, s.inputs.GetRemoteDns(), CheckConfig())
	if err != nil {
		return repair.StepResult{}, err
	}
	switch {
	case measured.VPNOff:
		return repair.NotChecked(repair.SkipVPNOff), nil
	case measured.Answered:
		return repair.Ok(), nil
	default:
		return withNote(repair.Failed(repair.FindingVPNDNSNoAnswer), measured.Note), nil
	}
}

// russianSites: «Российские сайты напрямую», the allowed (Russian) addresses as «Интернет без VPN» asked them.
func (s repairStep) russianSites() repair.StepResult {
	_, probe := run.answers(s.generation)
	if probe == nil {
		return noteError("no answers of the internet check in this run")
	}
	reached := reachable(probe.Allowed)
	result := repair.Ok()
	if reached == 0 {
		result = repair.Failed(repair.FindingRUSitesDown)
	}
	result.Values = map[string]int64{repair.ValueReached: int64(reached), repair.ValueAsked: int64(len(probe.Allowed))}
	return result
}

// network is the physical network of the run's internet check, else the one now; nil for none.
func (s repairStep) network() prober.Network {
	if network, _ := run.answers(s.generation); network != nil {
		return network
	}
	return repairNet.Physical()
}

func reachable(outcomes []regime.ProbeOutcome) int {
	n := 0
	for _, o := range outcomes {
		if o.Reachable() {
			n++
		}
	}
	return n
}

func noteError(note string) repair.StepResult {
	return withNote(repair.NotChecked(repair.SkipError), note)
}

func withNote(result repair.StepResult, note string) repair.StepResult {
	result.Note = note
	return result
}

// describe is the line of a result for the log (DeviceRepairChecks.kt describe).
func describe(result repair.StepResult) string {
	var b strings.Builder
	b.WriteString(string(result.Status))
	if result.Skip != "" {
		fmt.Fprintf(&b, " (%s)", result.Skip)
	}
	if len(result.Findings) > 0 {
		b.WriteString(" " + strings.Join(keys(result.Findings), ", "))
	}
	if len(result.Values) > 0 {
		fmt.Fprintf(&b, " %v", result.Values)
	}
	if result.Note != "" {
		fmt.Fprintf(&b, " note %q", result.Note)
	}
	return b.String()
}
