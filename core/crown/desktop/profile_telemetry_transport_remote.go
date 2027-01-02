package desktop

import (
	"bytes"
	"context"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"ThroneCore/crown/api"
	"ThroneCore/crown/telemetry/remote"
	"ThroneCore/crown/telemetry/sender"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

// The private service gets this method separately from the ordinary RPC
// caller. Its grant cannot be forwarded to another pipe, method or body.
type standRemoteKey struct{}
type standRemoteGrant struct {
	pipe    *telemetryPipe
	method  string
	request proto.Message
}

func (p *telemetryPipe) callRemote(ctx context.Context, method string, in, out proto.Message) error {
	if _, ok := standRemoteMethod(method); !ok || p == nil || ctx == nil {
		return errTelemetryPipe
	}
	return p.call(context.WithValue(ctx, standRemoteKey{}, standRemoteGrant{p, method, in}), method, in, out)
}

func (g standRemoteGrant) resolve(p *telemetryPipe, method string, in proto.Message) (telemetryMethod, bool) {
	spec, ok := standRemoteMethod(method)
	return spec, ok && g.pipe == p && g.method == method && reflect.TypeOf(in) == spec.in && g.request == in
}

const standPollLimit = 2 << 20

func standRemoteMethod(name string) (telemetryMethod, bool) {
	var m telemetryMethod
	switch name {
	case "CrownTelemetryRemoteChanges":
		m = telemetryRPC[*api.TelemetryRemoteChangesRequest, *api.TelemetryRemoteChanges](32, standPollLimit, sender.MaxRemoteWait, true)
	case "CrownTelemetryRemoteChangeResult":
		m = telemetryRPC[*api.TelemetryRemoteChangeResultRequest, *api.TelemetryRemoteChangeResultResponse](1024, 0, 0, false)
	case "CrownTelemetrySendLog":
		m = telemetryRPC[*api.TelemetrySendLogRequest, *api.TelemetrySendLogResponse](512, 64, 0, false)
	default:
		return m, false
	}
	m.remote = true
	return m, true
}

var standRemoteUUID = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")

var standRemoteKid = regexp.MustCompile("^[a-zA-Z0-9._-]{1,32}$")

func validStandRemoteRequest(in proto.Message) bool {
	switch r := in.(type) {
	case *api.TelemetryRemoteChangesRequest:
		return r.KnownRevision >= 0 && r.WaitMs >= 0 && r.WaitMs <= int32(sender.MaxRemoteWait.Milliseconds())
	case *api.TelemetryRemoteChangeResultRequest:
		if !standRemoteUUID.MatchString(r.ChangeId) || len(r.Reasons) != 0 || len(r.Skipped) > len(remote.SettingsKeys)+len(remote.Actions) ||
			r.LogId != "" && !standRemoteUUID.MatchString(r.LogId) {
			return false
		}
		// The core handles rejected signatures. The desktop reports only
		// outcomes of the settings and actions it was given.
		seen := make(map[string]bool)
		status := remote.StatusApplied
		for _, part := range r.Skipped {
			if len(part) > 256 {
				return false
			}
			key, why, ok := strings.Cut(part, ":")
			if !ok || seen[key] || !slices.Contains(remote.SettingsKeys, key) && !slices.Contains(remote.Actions, key) {
				return false
			}
			seen[key] = true
			switch why {
			case remote.ResultUnavailable:
				status = remote.StatusPartiallySkipped
			case remote.ResultServiceOff:
				if key != remote.ActionReconnect && key != remote.ActionSelectServer {
					return false
				}
			default:
				return false
			}
		}
		return r.Status == status && (!seen[remote.ActionSendLog] || r.LogId == "")
	case *api.TelemetrySendLogRequest:
		if r.Reason != "remote" || !standRemoteUUID.MatchString(r.RemoteChangeId) || r.WaitMs != 0 ||
			r.CrashId != "" || len(r.RepairArchive) != 0 || len(r.Profiles) != 1 {
			return false
		}
		// The collector is pure and returns only the static redacted fixture.
		data, profiles, err := collectStandLog(context.Background())
		return err == nil && bytes.Equal(r.LogText, data) && slices.Equal(r.Profiles, profiles)
	}
	return false
}

// Only the fixed poll and log schemas can reach this decoder. Check each
// field before allocating protobuf rows or strings. Frames with duplicate
// scalars, unexpected wire types or unknown fields fail as a whole.
func boundedStandRemoteReply(body []byte, out proto.Message) bool {
	switch out.(type) {
	case *api.TelemetryRemoteChanges:
		return len(body) <= standPollLimit && boundedStandPoll(body, false)
	case *api.TelemetryRemoteChangeResultResponse:
		return len(body) == 0
	case *api.TelemetrySendLogResponse:
		if len(body) > 64 {
			return false
		}
		var id, outcome string
		for len(body) > 0 {
			tag, value, rest := standRemoteField(body)
			switch tag {
			case 10:
				if id != "" || !standRemoteUUID.MatchString(string(value)) {
					return false
				}
				id = string(value)
			case 18:
				if outcome != "" || len(value) == 0 {
					return false
				}
				outcome = string(value)
			default:
				return false
			}
			body = rest
		}
		return outcome == sender.LogQueued && id != "" || outcome == sender.LogUnavailable && id == ""
	}
	return false
}

// All allowed tags fit in one byte. Return tag zero on malformed or
// nonminimal wire encoding. Every integer is a nonnegative int64 or bool.
func standRemoteField(b []byte) (byte, []byte, []byte) {
	num, kind, k := protowire.ConsumeTag(b)
	if k != 1 || !num.IsValid() {
		return 0, nil, nil
	}
	data := b[1:]
	switch kind {
	case protowire.BytesType:
		value, n := protowire.ConsumeBytes(data)
		if n < 0 || n-len(value) > 1 && data[n-len(value)-1] == 0 {
			return 0, nil, nil
		}
		return b[0], value, data[n:]
	case protowire.VarintType:
		n := protowire.ConsumeFieldValue(num, kind, data)
		if n <= 0 || n > 9 || n > 1 && data[n-1] == 0 {
			return 0, nil, nil
		}
		return b[0], data[:n], data[n:]
	}
	return 0, nil, nil
}

// The only nested message is a change. The semantic checks (order,
// key identity and allowed JSON values) belong to the desktop client.
func boundedStandPoll(body []byte, row bool) bool {
	var seen [7]bool
	count := 0
	for len(body) > 0 {
		tag, value, rest := standRemoteField(body)
		field := tag >> 3
		if tag == 0 || int(field) >= len(seen) || seen[field] && (row || tag != 18) {
			return false
		}
		seen[field] = true
		if row {
			switch tag {
			case 10: // id
				if len(value) != 36 || !standRemoteUUID.MatchString(string(value)) {
					return false
				}
			case 16: // n
				if value[0] == 0 {
					return false
				}
			case 26: // kid
				if len(value) == 0 || len(value) > 32 || !standRemoteKid.MatchString(string(value)) {
					return false
				}
			case 34, 42: // settings_json, actions_json
				if len(value) < 2 || len(value) > remote.MaxWrapperField || !utf8.Valid(value) {
					return false
				}
			case 48: // iat
			default:
				return false
			}
		} else {
			switch tag {
			case 8: // revision
			case 18: // changes
				count++
				if count > remote.MaxRows || !boundedStandPoll(value, true) {
					return false
				}
			case 24: // log_requested
				if len(value) != 1 || value[0] != 1 {
					return false
				}
			case 34: // log_request_change_id
				if len(value) != 36 || !standRemoteUUID.MatchString(string(value)) {
					return false
				}
			default:
				return false
			}
		}
		body = rest
	}
	if row {
		return seen[1] && seen[2] && seen[3] && seen[4] && seen[5]
	}
	return seen[3] == seen[4]
}
