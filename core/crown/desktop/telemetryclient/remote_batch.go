package telemetryclient

import (
	"bytes"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"ThroneCore/crown/api"
	"ThroneCore/crown/telemetry/remote"
	"ThroneCore/crown/telemetry/sender"
	"google.golang.org/protobuf/proto"
)

var (
	remoteUUID = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")
	remoteKid  = regexp.MustCompile("^[a-zA-Z0-9._-]{1,32}$")
)

type remoteBatch struct {
	parts   map[string][]string
	logs    []string
	request string
}

// The private peer verifies the signature, pair, expiry and replay.
// Recheck the desktop plan as a whole before the ledger sees any row.
// The isolated stand has just one pair, so N must strictly increase.
func checkedRemoteChanges(out *api.TelemetryRemoteChanges, known int64) (sender.RemoteChanges, remoteBatch, bool) {
	if out == nil || known < 0 || out.Revision < known || len(out.Changes) > remote.MaxRows ||
		out.LogRequested != (out.LogRequestChangeId != "") || len(out.ProtoReflect().GetUnknown()) != 0 || proto.Size(out) > 2<<20 {
		return sender.RemoteChanges{}, remoteBatch{}, false
	}
	batch := remoteBatch{parts: make(map[string][]string), request: out.LogRequestChangeId}
	answer := sender.RemoteChanges{Revision: out.Revision, LogRequest: batch.request}
	var previous int64
	for _, row := range out.Changes {
		if row == nil || len(row.ProtoReflect().GetUnknown()) != 0 || !remoteUUID.MatchString(row.Id) ||
			row.N <= previous || batch.parts[row.Id] != nil || !remoteKid.MatchString(row.Kid) ||
			len(row.SettingsJson) > remote.MaxWrapperField || len(row.ActionsJson) > remote.MaxWrapperField ||
			!utf8.ValidString(row.SettingsJson) || !utf8.ValidString(row.ActionsJson) {
			return sender.RemoteChanges{}, remoteBatch{}, false
		}
		previous = row.N
		settings, actions := []byte(row.SettingsJson), []byte(row.ActionsJson)
		var keys []string
		if row.SettingsJson != "{}" {
			values, ok := remote.DesktopSettings(settings)
			if !ok {
				return sender.RemoteChanges{}, remoteBatch{}, false
			}
			keys = values.Keys()
		}
		// ActionsOf drops unknown entries and normalizes targets. Only the
		// sender's complete, canonical encoding may cross this boundary.
		parsed := remote.ActionsOf(actions)
		if !bytes.Equal(remote.ActionsJSON(parsed), actions) || len(keys)+len(parsed) == 0 {
			return sender.RemoteChanges{}, remoteBatch{}, false
		}
		last := -1
		for _, action := range parsed {
			index := slices.Index(remote.Actions, action.Action)
			if index <= last || (action.Action == remote.ActionSelectServer) != (action.Server != nil) {
				return sender.RemoteChanges{}, remoteBatch{}, false
			}
			last = index
			// Only the owner can prove exact membership against its live roster.
			if target := action.Server; target != nil && !target.Auto && !remote.ServerNameValid(target.Name, map[string]bool{target.Name: true}) {
				return sender.RemoteChanges{}, remoteBatch{}, false
			}
			if action.Action == remote.ActionSendLog {
				batch.logs = append(batch.logs, row.Id)
			}
			keys = append(keys, action.Action)
		}
		batch.parts[row.Id] = keys
		answer.Changes = append(answer.Changes, sender.RemoteChange{ID: row.Id, N: row.N, Kid: row.Kid, Iat: row.Iat, Settings: settings, Actions: actions})
	}
	if out.LogRequested && !slices.Contains(batch.logs, batch.request) {
		return sender.RemoteChanges{}, remoteBatch{}, false
	}
	return answer, batch, true
}

// Cached answers can outlive a process. Do not send a result for a
// different row or let a stale ledger inject arbitrary skipped strings.
func (b remoteBatch) accepts(r sender.RemoteResult) bool {
	parts, ok := b.parts[r.ChangeID]
	if !ok || len(r.Reasons) != 0 || len(r.Skipped) > len(parts) {
		return false
	}
	status := remote.StatusApplied
	seen := map[string]bool{}
	for _, part := range r.Skipped {
		key, reason, found := strings.Cut(part, ":")
		if !found || seen[key] || !slices.Contains(parts, key) {
			return false
		}
		seen[key] = true
		switch reason {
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
	// Even a cached successful send_log needs the sender's bundle ID.
	hasLog := slices.Contains(parts, remote.ActionSendLog) && !seen[remote.ActionSendLog]
	if hasLog != (r.LogID != "") || hasLog && !remoteUUID.MatchString(r.LogID) {
		return false
	}
	return r.Status == status
}
