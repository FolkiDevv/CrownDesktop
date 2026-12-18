package api

import (
	"context"
	"errors"
	"time"

	"ThroneCore/crown/telemetry"
	"ThroneCore/crown/telemetry/sender"
)

// The telemetry methods of telemetry.proto (FolkiDevv/CrownDesktop#96), each a function of its own here: #96 the state,
// #99 crashes, #100 sending and remote changes. None puts a URL or an HWID into an error or the log.

// TelemetryNotReady was the answer of a method whose task was not merged yet; every method is filled now, and the
// client still takes it as "nothing to do" (src/crown/telemetry: Crashes.cpp, SupportLog.cpp).
var TelemetryNotReady = errors.New("telemetry: not ready")

// The bounds of CrownTelemetrySetDevice's device fields (contract BatchHeader: vn, model and os_version).
const (
	maxVersionBytes   = 64
	maxModelBytes     = 64
	maxOSVersionBytes = 64
)

var errBadDevice = errors.New("telemetry: a device field is over 64 bytes")

func telemetryHandlers() map[string]Handler {
	return map[string]Handler{
		"CrownTelemetrySetDevice":          handle(TelemetrySetDevice),
		"CrownTelemetryIsOwn":              handle(TelemetryIsOwn),
		"CrownTelemetryRecord":             handle(TelemetryRecord),
		"CrownTelemetryExportState":        handle(TelemetryExportState),
		"CrownTelemetryRestoreState":       handle(TelemetryRestoreState),
		"CrownTelemetryStatus":             handle(TelemetryStatusOf),
		"CrownTelemetryRunner":             handle(TelemetryRunner),
		"CrownTelemetryTrigger":            handle(TelemetryTrigger),
		"CrownTelemetryRemoteChanges":      handle(TelemetryRemoteChangesOf),
		"CrownTelemetryRemoteChangeResult": handle(TelemetryRemoteChangeResult),
		"CrownTelemetryRemoteHistory":      handle(TelemetryRemoteHistoryOf),
		"CrownTelemetrySendLog":            handle(TelemetrySendLog),
		"CrownTelemetryReportCrash":        handle(TelemetryReportCrash),
	}
}

// TelemetrySetDevice answers CrownTelemetrySetDevice (#96): the URLs go to no log and no error.
func TelemetrySetDevice(_ context.Context, request *TelemetrySetDeviceRequest) (*TelemetrySetDeviceResponse, error) {
	if len(request.OsVersion) > maxOSVersionBytes || len(request.Model) > maxModelBytes || len(request.AppVersion) > maxVersionBytes {
		return nil, errBadDevice
	}
	subs := make([]telemetry.Subscription, 0, len(request.Subscriptions))
	for _, sub := range request.Subscriptions {
		subs = append(subs, telemetry.Subscription{URL: sub.Url, HWID: sub.Hwid})
	}
	// The links and HWIDs stay in memory for the cleaning of a log bundle (#100).
	sender.Std().SetSubscriptions(subs)
	enabled := telemetry.Std().SetDevice(subs, telemetry.Device{
		AppVersion: request.AppVersion, OSVersion: request.OsVersion, Model: request.Model,
	})
	// The schedule of sending starts with the first SetDevice: before it no event is queued.
	if telemetry.Std().Config().Configured() {
		sender.Std().Start()
	}
	return &TelemetrySetDeviceResponse{Enabled: enabled}, nil
}

// TelemetryIsOwn answers CrownTelemetryIsOwn (#96).
func TelemetryIsOwn(_ context.Context, request *TelemetryIsOwnRequest) (*TelemetryIsOwnResponse, error) {
	return &TelemetryIsOwnResponse{Own: telemetry.Std().IsOwn(request.Urls)}, nil
}

// TelemetryRecord answers CrownTelemetryRecord (#96).
func TelemetryRecord(_ context.Context, request *TelemetryRecordRequest) (*TelemetryRecordResponse, error) {
	queued, err := telemetry.Std().Record(request.Type, []byte(request.FieldsJson))
	if err != nil {
		return nil, err
	}
	return &TelemetryRecordResponse{Queued: queued}, nil
}

// TelemetryExportState answers CrownTelemetryExportState (#96).
func TelemetryExportState(ctx context.Context, request *TelemetryExportStateRequest) (*TelemetryState, error) {
	wait := time.Duration(max(request.WaitMs, 0)) * time.Millisecond
	revision, state, err := telemetry.Std().ExportState(ctx, request.KnownRevision, wait)
	if err != nil {
		return nil, err
	}
	return &TelemetryState{Revision: revision, State: state}, nil
}

// TelemetryRestoreState answers CrownTelemetryRestoreState (#96).
func TelemetryRestoreState(_ context.Context, request *TelemetryRestoreStateRequest) (*TelemetryRestoreStateResponse, error) {
	if err := telemetry.Std().RestoreState(request.State); err != nil {
		return nil, err
	}
	return &TelemetryRestoreStateResponse{}, nil
}

// TelemetryRunner answers CrownTelemetryRunner: the game's leaderboard (#240), only while telemetry is on.
func TelemetryRunner(ctx context.Context, request *TelemetryRunnerRequest) (*TelemetryRunnerBoard, error) {
	board, err := sender.Std().Runner(ctx, request.GetScore(), request.GetNickname())
	if err != nil {
		return nil, err
	}
	return &TelemetryRunnerBoard{Top: board.Top, Best: board.Best, Rank: board.Rank, Nicknames: board.Nicknames,
		Nickname: board.Nickname}, nil
}

// TelemetryStatusOf answers CrownTelemetryStatus (#96; the fields of sending come from #100).
func TelemetryStatusOf(_ context.Context, _ *TelemetryStatusRequest) (*TelemetryStatus, error) {
	status := telemetry.Std().Status()
	return &TelemetryStatus{
		Enabled:         status.Enabled,
		PendingEvents:   int32(status.PendingEvents),
		LastDeliveryT:   status.LastDeliveryT,
		LastFailureT:    status.LastFailureT,
		LastFailureKind: status.LastFailureKind,
		LogPending:      status.LogPending,
		Farewell:        status.Farewell,
	}, nil
}

// TelemetryTrigger answers CrownTelemetryTrigger (#100): foreground, subscription, or exit (a short attempt now, at
// most 5 s, answered when it ends).
func TelemetryTrigger(ctx context.Context, request *TelemetryTriggerRequest) (*TelemetryTriggerResponse, error) {
	if err := sender.Std().Trigger(ctx, request.GetReason()); err != nil {
		return nil, err
	}
	return &TelemetryTriggerResponse{}, nil
}

// TelemetryRemoteChangesOf answers CrownTelemetryRemoteChanges (#100): a long poll of the checked changes waiting for
// the client.
func TelemetryRemoteChangesOf(ctx context.Context, request *TelemetryRemoteChangesRequest) (*TelemetryRemoteChanges, error) {
	wait := time.Duration(max(request.GetWaitMs(), 0)) * time.Millisecond
	answer, err := sender.Std().RemoteChanges(ctx, request.GetKnownRevision(), wait)
	if err != nil {
		return nil, err
	}
	response := &TelemetryRemoteChanges{
		Revision: answer.Revision, LogRequested: answer.LogRequest != "", LogRequestChangeId: answer.LogRequest,
	}
	for _, change := range answer.Changes {
		response.Changes = append(response.Changes, &TelemetryRemoteChange{
			Id: change.ID, N: change.N, Kid: change.Kid, SettingsJson: string(change.Settings),
			ActionsJson: string(change.Actions), Iat: change.Iat,
		})
	}
	return response, nil
}

// TelemetryRemoteChangeResult answers CrownTelemetryRemoteChangeResult (#100).
func TelemetryRemoteChangeResult(_ context.Context, request *TelemetryRemoteChangeResultRequest) (*TelemetryRemoteChangeResultResponse, error) {
	err := sender.Std().RemoteChangeResult(sender.RemoteResult{
		ChangeID: request.GetChangeId(), Status: request.GetStatus(), Reasons: request.GetReasons(),
		Skipped: request.GetSkipped(), LogID: request.GetLogId(),
	})
	if err != nil {
		return nil, err
	}
	return &TelemetryRemoteChangeResultResponse{}, nil
}

// TelemetryRemoteHistoryOf answers CrownTelemetryRemoteHistory (#100).
func TelemetryRemoteHistoryOf(_ context.Context, _ *TelemetryRemoteHistoryRequest) (*TelemetryRemoteHistory, error) {
	response := &TelemetryRemoteHistory{}
	for _, entry := range sender.Std().RemoteHistory() {
		response.Entries = append(response.Entries, &TelemetryRemoteHistoryEntry{
			ChangeId: entry.ChangeID, N: entry.N, ReceivedT: entry.ReceivedT, Status: entry.Status,
			SettingsJson: string(entry.Settings), ActionsJson: string(entry.Actions), Skipped: entry.Skipped,
			LogId: entry.LogID, Reasons: entry.Reasons,
		})
	}
	return response, nil
}

// TelemetrySendLog answers CrownTelemetrySendLog (#100): the log is cleaned, packed and sent with an attempt that
// starts now; the call waits for the answer up to wait_ms (at most 100 s).
func TelemetrySendLog(ctx context.Context, request *TelemetrySendLogRequest) (*TelemetrySendLogResponse, error) {
	result, err := sender.Std().SendLog(ctx, sender.LogRequest{
		Reason: request.GetReason(), Log: request.GetLogText(), CrashID: request.GetCrashId(),
		RemoteChangeID: request.GetRemoteChangeId(), RepairArchive: request.GetRepairArchive(),
		Profiles: request.GetProfiles(),
		Wait:     time.Duration(max(request.GetWaitMs(), 0)) * time.Millisecond,
	})
	if err != nil {
		return nil, err
	}
	return &TelemetrySendLogResponse{LogId: result.ID, Outcome: result.Outcome, Number: result.Number}, nil
}
