package desktop

import (
	"context"
	"google.golang.org/protobuf/proto"

	"ThroneCore/crown/api"
	local "ThroneCore/crown/desktop/repair"
	"ThroneCore/crown/repair"
	"ThroneCore/crown/telemetry"
	"ThroneCore/crown/telemetry/repairrun"
)

// This closed, disconnected fixture is both the app and the platform.
// No real probe, profile, privileged action or OS fallback is available.
type standRepairFixture struct{}

func (standRepairFixture) Facts(ctx context.Context) (local.Facts, error) {
	return local.Facts{Method: local.MethodProxyOnly, Port: firstLibraryPort}, ctx.Err()
}

func (standRepairFixture) CoreStep(ctx context.Context, step repair.Step, _ repair.Results) (repair.StepResult, error) {
	switch step {
	case repair.Internet, repair.Whitelists, repair.Clock, repair.DNSDirect, repair.RUDirect:
		return repair.Ok(), ctx.Err()
	}
	return repair.StepResult{}, local.ErrUnsupported
}

func (standRepairFixture) AppStep(ctx context.Context, step repair.Step, _ repair.Results) (repair.StepResult, error) {
	switch step {
	case repair.Subscription, repair.Servers:
		return repair.Ok(), ctx.Err()
	}
	return repair.StepResult{}, local.ErrUnsupported
}

func (standRepairFixture) StartVPN(context.Context) (func() error, error) {
	return nil, local.ErrUnsupported
}
func (standRepairFixture) FixesFor(repair.Step, repair.StepResult, repair.Results) []local.Fix {
	return nil
}
func (standRepairFixture) OS() string { return "linux" }
func (standRepairFixture) Service(context.Context) (local.ServiceState, error) {
	return local.ServiceUnknown, local.ErrUnsupported
}
func (standRepairFixture) FirewallBlocks(ctx context.Context, _ []string) ([]string, error) {
	return nil, ctx.Err()
}
func (standRepairFixture) DefaultRouteTunnels(ctx context.Context) ([]local.Adapter, error) {
	return nil, ctx.Err()
}
func (standRepairFixture) Processes(ctx context.Context) ([]local.Process, error) {
	return nil, ctx.Err()
}
func (standRepairFixture) Listeners(ctx context.Context, _ []int) ([]local.Listener, error) {
	return nil, ctx.Err()
}
func (standRepairFixture) ProxySlots(ctx context.Context) ([]local.ProxySlot, error) {
	return nil, ctx.Err()
}
func (standRepairFixture) EnableService(context.Context, bool) error { return local.ErrUnsupported }
func (standRepairFixture) DisableProxySlot(context.Context, string) (func() error, func() (bool, error), error) {
	return nil, nil, local.ErrUnsupported
}

// A fresh service carries no journal, previous run or UI result. The
// choice worker owns this value until it returns to the profile owner.
type standRepairRun struct{ request *api.RepairRecordRunRequest }

func (r *standRepairRun) run(ctx context.Context) error {
	if ctx.Err() != nil || r.request != nil {
		return errTelemetryPipe
	}
	fixture := standRepairFixture{}
	service := local.NewService(fixture, fixture, nil, nil)
	out, err := service.Run(ctx, local.OriginRemote, nil)
	if err != nil || out == nil || out.Origin != local.OriginRemote || out.Stopped || out.Verdict == nil || out.Unrestored != 0 || ctx.Err() != nil {
		return errTelemetryPipe
	}
	req := &api.RepairRecordRunRequest{Trigger: repairrun.TriggerRemote, Subscriptions: []string{standSubscription}}
	for _, step := range repair.Order() {
		result := out.Results[step]
		req.Results = append(req.Results, &api.RepairStepResult{Step: string(step), Status: string(result.Status), Skip: string(result.Skip), ElapsedMs: result.ElapsedMs})
	}
	if !validStandRepair(req) || ctx.Err() != nil {
		return errTelemetryPipe
	}
	r.request = req
	return nil
}

// Only the measured durations may vary. Reject any other field, including
// free text, unknown protobuf fields, timestamps, fixes and server IDs.
func validStandRepair(req *api.RepairRecordRunRequest) bool {
	order := repair.Order()
	if req == nil || len(req.Results) != len(order) {
		return false
	}
	expected := &api.RepairRecordRunRequest{Trigger: repairrun.TriggerRemote, Subscriptions: []string{standSubscription}}
	for i, step := range order {
		var result repair.StepResult
		switch step {
		case repair.Service:
			result = repair.NotChecked(repair.SkipNotApplicable)
		case repair.DNSVPN, repair.SitesVPN:
			result = repair.NotChecked(repair.SkipVPNOff)
		case repair.Internet, repair.Whitelists, repair.Clock, repair.OtherVPN, repair.ProxyPort, repair.Firewall, repair.DNSDirect, repair.Subscription, repair.Servers, repair.RUDirect:
			result = repair.Ok()
		default:
			return false
		}
		ms := req.Results[i].GetElapsedMs()
		if ms < 0 || ms > (2*timeout).Milliseconds() {
			return false
		}
		expected.Results = append(expected.Results, &api.RepairStepResult{Step: string(step), Status: string(result.Status), Skip: string(result.Skip), ElapsedMs: ms})
	}
	return proto.Equal(expected, req)
}

// Only this bounded, authenticated call can use the dedicated method.
// The ordinary telemetry method table deliberately excludes it.
const standRepairRPC = "CrownRepairRecordRun"

type standRepairKey struct{ pipe *telemetryPipe }

func (a *standApplier) recordRepair(ctx context.Context, r *standRepairRun) {
	if r == nil || !a.canRepair || a.pipe == nil || a.pipe.ctx == nil || a.pipe.ctx.Err() != nil || ctx.Err() != nil || a.consent == nil || a.consent.Err() != nil ||
		!telemetry.IsOwn(standSubscription, telemetry.Std().Config().DomainHashes) || !validStandRepair(r.request) ||
		!a.client.ConfirmRemote(a.consent) || ctx.Err() != nil {
		return
	}
	op, cancel := context.WithTimeout(a.consent, timeout)
	defer cancel()
	stop := context.AfterFunc(ctx, cancel)
	defer stop()
	op = context.WithValue(op, standRepairKey{a.pipe}, r.request)
	_ = a.pipe.call(op, standRepairRPC, r.request, &api.RepairRecordRunResponse{})
}
