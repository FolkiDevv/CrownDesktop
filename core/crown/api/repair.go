package api

import (
	"context"
	"errors"
)

// ErrNotImplemented answers a «Починка» method whose handler is not set yet.
var ErrNotImplemented = errors.New("not implemented")

// The handlers of the «Починка» methods (crown.proto, CrownRepair*). Each one lives in a file of its own,
// repair_<name>.go, which sets its variable in an init function; this file and Handlers need no change for it. Until
// then the method answers ErrNotImplemented.
var (
	repairPlan    func(context.Context, *RepairPlanRequest) (*RepairPlanResponse, error)
	repairCheck   func(context.Context, *RepairCheckRequest) (*RepairStepResult, error)
	repairVerdict func(context.Context, *RepairVerdictRequest) (*RepairVerdict, error)
	repairExport  func(context.Context, *RepairExportRequest) (*RepairExportResponse, error)
)

// answerRepairPlan answers CrownRepairPlan.
func answerRepairPlan(ctx context.Context, request *RepairPlanRequest) (*RepairPlanResponse, error) {
	return orNotImplemented(repairPlan, ctx, request)
}

// answerRepairCheck answers CrownRepairCheck.
func answerRepairCheck(ctx context.Context, request *RepairCheckRequest) (*RepairStepResult, error) {
	return orNotImplemented(repairCheck, ctx, request)
}

// answerRepairVerdict answers CrownRepairVerdict.
func answerRepairVerdict(ctx context.Context, request *RepairVerdictRequest) (*RepairVerdict, error) {
	return orNotImplemented(repairVerdict, ctx, request)
}

// answerRepairExport answers CrownRepairExport.
func answerRepairExport(ctx context.Context, request *RepairExportRequest) (*RepairExportResponse, error) {
	return orNotImplemented(repairExport, ctx, request)
}

func orNotImplemented[Req, Resp any](fn func(context.Context, Req) (Resp, error), ctx context.Context, request Req) (Resp, error) {
	if fn == nil {
		var zero Resp
		return zero, ErrNotImplemented
	}
	return fn(ctx, request)
}
