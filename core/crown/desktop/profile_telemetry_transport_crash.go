package desktop

import (
	"context"

	"ThroneCore/crown/api"
	"ThroneCore/crown/telemetry/crash"
	"google.golang.org/protobuf/proto"
)

const standCrashRPC = "CrownTelemetryReportCrash"

type standCrashKey struct{ pipe *telemetryPipe }

// Only the private crash drain gets this capability. Neither ordinary
// telemetry nor a remote session may submit a record or a stderr tail.
func (p *telemetryPipe) callCrash(ctx context.Context, method string, in, out proto.Message) error {
	req, ok := in.(*api.TelemetryReportCrashRequest)
	if p == nil || ctx == nil || method != standCrashRPC || !ok || req == nil {
		return errTelemetryPipe
	}
	return p.call(context.WithValue(ctx, standCrashKey{p}, req), method, req, out)
}

func standCrashMethod() telemetryMethod {
	// Allow the 64 KiB payload plus source, exit code, uptime and protobuf
	// framing. Cancellation of this mutating RPC must close the stream.
	return telemetryRPC[*api.TelemetryReportCrashRequest, *api.TelemetryReportCrashResponse](crash.MaxRecordBytes+64, 34, 0, false)
}

// A successful reply is empty or contains exactly one event_id. Check
// the wire before protobuf can merge duplicate fields or discard extras.
func boundedStandCrashReply(body []byte) bool {
	if len(body) == 0 {
		return true
	}
	if len(body) != 34 || body[0] != 0x0a || body[1] != 32 {
		return false
	}
	for _, c := range body[2:] {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}
