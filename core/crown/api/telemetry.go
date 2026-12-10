package api

import (
	"context"
	"errors"
)

// The telemetry methods of telemetry.proto (FolkiDevv/CrownDesktop#96). Every one is a function of its own here, so the
// task that fills a method (#99 crashes, #100 sending and remote changes) replaces only its function; until then it
// answers TelemetryNotReady.

// TelemetryNotReady is the error of a telemetry method whose task is not merged yet.
var TelemetryNotReady = errors.New("telemetry: not ready")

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

// TelemetrySetDevice answers CrownTelemetrySetDevice (#96).
func TelemetrySetDevice(_ context.Context, _ *TelemetrySetDeviceRequest) (*TelemetrySetDeviceResponse, error) {
	return nil, TelemetryNotReady
}

// TelemetryIsOwn answers CrownTelemetryIsOwn (#96).
func TelemetryIsOwn(_ context.Context, _ *TelemetryIsOwnRequest) (*TelemetryIsOwnResponse, error) {
	return nil, TelemetryNotReady
}

// TelemetryRecord answers CrownTelemetryRecord (#96).
func TelemetryRecord(_ context.Context, _ *TelemetryRecordRequest) (*TelemetryRecordResponse, error) {
	return nil, TelemetryNotReady
}

// TelemetryExportState answers CrownTelemetryExportState (#96).
func TelemetryExportState(_ context.Context, _ *TelemetryExportStateRequest) (*TelemetryState, error) {
	return nil, TelemetryNotReady
}

// TelemetryRestoreState answers CrownTelemetryRestoreState (#96).
func TelemetryRestoreState(_ context.Context, _ *TelemetryRestoreStateRequest) (*TelemetryRestoreStateResponse, error) {
	return nil, TelemetryNotReady
}

// TelemetryStatusOf answers CrownTelemetryStatus (#96; the fields of sending come from #100).
func TelemetryStatusOf(_ context.Context, _ *TelemetryStatusRequest) (*TelemetryStatus, error) {
	return nil, TelemetryNotReady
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
