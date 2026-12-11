package api

import (
	"context"
	"errors"
	"time"

	"ThroneCore/crown/telemetry"
)

// The telemetry methods of telemetry.proto (FolkiDevv/CrownDesktop#96). Every one is a function of its own here, so the
// task that fills a method (#99 crashes, #100 sending and remote changes) replaces only its function; until then it
// answers TelemetryNotReady. The filled ones put no URL or HWID into an error or the log.

// TelemetryNotReady is the error of a telemetry method whose task is not merged yet.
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
	enabled := telemetry.Std().SetDevice(subs, telemetry.Device{
		AppVersion: request.AppVersion, OSVersion: request.OsVersion, Model: request.Model,
	})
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

// TelemetryTrigger answers CrownTelemetryTrigger (#100).
func TelemetryTrigger(_ context.Context, _ *TelemetryTriggerRequest) (*TelemetryTriggerResponse, error) {
	return nil, TelemetryNotReady
}

// TelemetryRemoteChangesOf answers CrownTelemetryRemoteChanges (#100).
func TelemetryRemoteChangesOf(_ context.Context, _ *TelemetryRemoteChangesRequest) (*TelemetryRemoteChanges, error) {
	return nil, TelemetryNotReady
}

// TelemetryRemoteChangeResult answers CrownTelemetryRemoteChangeResult (#100).
func TelemetryRemoteChangeResult(_ context.Context, _ *TelemetryRemoteChangeResultRequest) (*TelemetryRemoteChangeResultResponse, error) {
	return nil, TelemetryNotReady
}

// TelemetryRemoteHistoryOf answers CrownTelemetryRemoteHistory (#100).
func TelemetryRemoteHistoryOf(_ context.Context, _ *TelemetryRemoteHistoryRequest) (*TelemetryRemoteHistory, error) {
	return nil, TelemetryNotReady
}

// TelemetrySendLog answers CrownTelemetrySendLog (#100).
func TelemetrySendLog(_ context.Context, _ *TelemetrySendLogRequest) (*TelemetrySendLogResponse, error) {
	return nil, TelemetryNotReady
}

// TelemetryReportCrash answers CrownTelemetryReportCrash (#99).
func TelemetryReportCrash(_ context.Context, _ *TelemetryReportCrashRequest) (*TelemetryReportCrashResponse, error) {
	return nil, TelemetryNotReady
}
