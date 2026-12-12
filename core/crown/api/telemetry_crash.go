package api

import (
	"context"
	"errors"
	"time"

	"ThroneCore/crown/telemetry"
	"ThroneCore/crown/telemetry/crash"
)

// The sources of CrownTelemetryReportCrash (#99): the client's crash record and the tail of a crashed core's stderr.
const (
	crashSourceNative = "native_record"
	crashSourceCore   = "core_stderr"
)

// maxUptimeS keeps a garbage uptime from overflowing a time.Duration.
const maxUptimeS = int64(time.Duration(1<<63-1) / time.Second)

var errBadCrashSource = errors.New("telemetry: the crash source is neither native_record nor core_stderr")

// crashTelemetry is the telemetry the crash events go to; a test gives its own.
var crashTelemetry = telemetry.Std

// TelemetryReportCrash answers CrownTelemetryReportCrash (#99): the crash becomes a crash event in the queue and the
// answer carries its id. The id is a hash of the record, so a record reported again (the client restarted before it
// deleted it) is not queued twice: the answer is then "", as for telemetry off and for a stderr without a crash. In
// every such case the client deletes the record; a broken record is an error.
func TelemetryReportCrash(_ context.Context, request *TelemetryReportCrashRequest) (*TelemetryReportCrashResponse, error) {
	if request.Source != crashSourceNative && request.Source != crashSourceCore {
		return nil, errBadCrashSource
	}
	t := crashTelemetry()
	if !t.Enabled() {
		return &TelemetryReportCrashResponse{}, nil
	}
	var event crash.Crash
	if request.Source == crashSourceCore {
		var found bool
		uptime := time.Duration(min(max(request.UptimeS, 0), maxUptimeS)) * time.Second
		if event, found = crash.FromCoreStderr(request.Payload, int(request.ExitCode), uptime); !found {
			return &TelemetryReportCrashResponse{}, nil
		}
	} else {
		var err error
		if event, err = crash.FromNativeRecord(request.Payload); err != nil {
			return nil, err
		}
	}
	// ExitCommon.vc and core are the crashed build's: the record's version, the running one for the core (the
	// desktop core ships with the client, one version for both).
	version := event.Version
	if version == "" {
		version = t.Device().AppVersion
	}
	event.Fields.VC = telemetry.VersionCode(version)
	event.Fields.Core = version
	queued, err := t.EmitRecorded(event.ID, event.Process, "crash", event.Fields, event.Happened)
	if err != nil || !queued {
		return &TelemetryReportCrashResponse{}, err
	}
	return &TelemetryReportCrashResponse{EventId: event.ID}, nil
}
