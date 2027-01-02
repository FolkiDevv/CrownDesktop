package desktop

import (
	"reflect"
	"time"
	"unicode/utf8"

	"ThroneCore/crown/api"
	"ThroneCore/crown/desktop/telemetryclient"
	"ThroneCore/crown/telemetry"
	"ThroneCore/crown/telemetry/remote"
	"ThroneCore/crown/telemetry/sender"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

type telemetryMethod struct {
	in, out  reflect.Type
	request  int
	response uint32
	wait     time.Duration
	readOnly bool
	remote   bool
}

func telemetryRPC[I, O proto.Message](request int, response uint32, wait time.Duration, readOnly bool) telemetryMethod {
	return telemetryMethod{reflect.TypeFor[I](), reflect.TypeFor[O](), request, response, wait, readOnly, false}
}

// This is an allowlist, not a prefix match against the dispatcher table.
// Remote poll, result and log requests require the separate private grant.
var telemetryMethods = map[string]telemetryMethod{
	"CrownTelemetryRestoreState":  telemetryRPC[*api.TelemetryRestoreStateRequest, *api.TelemetryRestoreStateResponse](telemetry.MaxStateBytes+16, 0, 0, false),
	"CrownTelemetrySetDevice":     telemetryRPC[*api.TelemetrySetDeviceRequest, *api.TelemetrySetDeviceResponse](1<<20, 16, 0, false),
	"CrownTelemetryExportState":   telemetryRPC[*api.TelemetryExportStateRequest, *api.TelemetryState](32, telemetry.MaxStateBytes+32, telemetry.MaxStateWait, true),
	"CrownTelemetryStatus":        telemetryRPC[*api.TelemetryStatusRequest, *api.TelemetryStatus](0, 1024, 0, true),
	"CrownTelemetryRemoteHistory": telemetryRPC[*api.TelemetryRemoteHistoryRequest, *api.TelemetryRemoteHistory](0, 2<<20, 0, true),
	"CrownTelemetryRecord":        telemetryRPC[*api.TelemetryRecordRequest, *api.TelemetryRecordResponse]((64<<10)+128, 16, 0, false),
	"CrownTelemetrySendLog":       telemetryRPC[*api.TelemetrySendLogRequest, *api.TelemetrySendLogResponse](4<<20, 1024, sender.MaxLogWait, false),
	"CrownTelemetryRunner":        telemetryRPC[*api.TelemetryRunnerRequest, *api.TelemetryRunnerBoard](128, 4096, sender.RunnerTimeout, false),
}

func (m telemetryMethod) accepts(in, out proto.Message) bool {
	if reflect.TypeOf(in) != m.in || reflect.TypeOf(out) != m.out || !in.ProtoReflect().IsValid() || !out.ProtoReflect().IsValid() || len(in.ProtoReflect().GetUnknown()) != 0 {
		return false
	}
	if m.remote {
		return validStandRemoteRequest(in) && proto.Size(in) <= m.request
	}
	switch r := in.(type) {
	case *api.TelemetrySetDeviceRequest:
		if len(r.Subscriptions) > 4096 {
			return false
		}
		for _, s := range r.Subscriptions {
			if s == nil || len(s.ProtoReflect().GetUnknown()) != 0 {
				return false
			}
		}
	case *api.TelemetryRestoreStateRequest:
		if len(r.State) > telemetry.MaxStateBytes {
			return false
		}
	case *api.TelemetryReportCrashRequest:
		if !telemetryclient.ValidCrashRequest(r) {
			return false
		}
	case *api.RepairRecordRunRequest:
		if !validStandRepair(r) {
			return false
		}
	case *api.TelemetryRecordRequest:
		switch r.Type {
		case "settings_snapshot":
			if len(r.FieldsJson) > 64<<10 {
				return false
			}
		case "subscription_update":
			if !validStandUpdate(r.FieldsJson) {
				return false
			}
		default:
			return false
		}
	case *api.TelemetrySendLogRequest:
		if r.Reason != "button" || r.CrashId != "" || r.RemoteChangeId != "" || len(r.RepairArchive) != 0 ||
			len(r.LogText) == 0 || len(r.LogText) > 3<<20 || len(r.Profiles) == 0 || len(r.Profiles) > 4096 ||
			r.WaitMs < 0 || r.WaitMs > int32(m.wait.Milliseconds()) {
			return false
		}
	case *api.TelemetryExportStateRequest:
		if r.WaitMs < 0 || r.WaitMs > int32(m.wait.Milliseconds()) {
			return false
		}
	case *api.TelemetryRunnerRequest:
		if r.Score < 0 || r.Score > sender.MaxRunnerScore || r.Score != 0 && r.Nickname != "" {
			return false
		}
	}
	return proto.Size(in) <= m.request
}

// The store retains older pending changes beyond the newest MaxRows.
// Validate every row, but return only the byte length to unmarshal, or -1
// for a malformed reply. Discarded rows must not allocate protobuf objects.
func boundedTelemetryHistory(body []byte) int {
	visible := 0
	for count := 0; len(body) > 0; count++ {
		if body[0] != 0x0a {
			return -1
		}
		entry, n := protowire.ConsumeBytes(body[1:])
		if n < 0 || count >= remote.MaxRows && len(entry) == 0 {
			return -1
		}
		if count < remote.MaxRows {
			visible += 1 + n
		}
		body = body[1+n:]
		for fields := 0; len(entry) > 0; fields++ {
			if fields >= 128 {
				return -1
			}
			number, kind, k := protowire.ConsumeTag(entry)
			if k < 0 || !number.IsValid() || (kind != protowire.BytesType && kind != protowire.VarintType) {
				return -1
			}
			size := protowire.ConsumeFieldValue(number, kind, entry[k:])
			if size < 0 {
				return -1
			}
			// The generated decoder checks UTF-8 only for visible strings.
			// In TelemetryRemoteHistoryEntry fields 1 and 4–9 are strings.
			if count >= remote.MaxRows && kind == protowire.BytesType && (number == 1 || number >= 4 && number <= 9) {
				value, _ := protowire.ConsumeBytes(entry[k:])
				if !utf8.Valid(value) {
					return -1
				}
			}
			entry = entry[k+size:]
		}
	}
	return visible
}

func decodeTelemetryReply(body []byte, out proto.Message) bool {
	if _, crashReply := out.(*api.TelemetryReportCrashResponse); crashReply && !boundedStandCrashReply(body) {
		return false
	}
	if _, history := out.(*api.TelemetryRemoteHistory); history {
		n := boundedTelemetryHistory(body)
		if n < 0 {
			return false
		}
		body = body[:n]
	}
	options := proto.UnmarshalOptions{RecursionLimit: 8, DiscardUnknown: true}
	if options.Unmarshal(body, out) != nil {
		return false
	}
	if state, ok := out.(*api.TelemetryState); ok && len(state.State) > telemetry.MaxStateBytes {
		return false
	}
	return true
}
