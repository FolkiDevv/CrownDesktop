package sender

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"regexp"
	"slices"
	"sort"
	"time"
	"unicode"

	"ThroneCore/crown/telemetry/remote"
)

// Удалённые изменения in the core (spec remote-changes, RemoteChanges.kt of FolkiDevv/Crown): the /v1/sync step hands
// the changes here; each is checked (#97). A rejected one gives one remote_change_result per change and reason and
// nothing else. An accepted one is claimed (last_n moves, the history gets a pending row) and waits for the client,
// which applies it (#105, CrownTelemetryRemoteChanges) and answers with CrownTelemetryRemoteChangeResult; the core then
// queues its remote_change_result. A row the client has not answered is served again, after a restart too.
//
// The action send_log: the core asks the client for its log (log_requested) while a pending change has it and no log
// was taken for it; the client sends it with CrownTelemetrySendLog, reason remote.

// MaxRemoteWait caps the long poll of RemoteChanges, under the client's 30-second call timeout.
const MaxRemoteWait = 20 * time.Second

var (
	uuidForm = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	// The reasons a result may carry (contract RemoteChangeResultEvent).
	resultReasons = []string{
		remote.ReasonBadSignature, remote.ReasonInvalidValue, remote.ReasonIdentityMismatch, remote.ReasonReplay,
		remote.ReasonExpired, remote.ReasonNotRemote,
	}
	errUnknownStatus = errors.New("telemetry: the status of a remote change result is applied, partially_skipped or rejected")
)

const (
	// maxSkipped bounds the skipped parts of one result; each is at most 256 bytes (contract).
	maxSkipped     = 64
	maxSkippedSize = 256
)

// RemoteChange is a checked change the client applies.
type RemoteChange struct {
	ID       string
	N        int64
	Kid      string
	Settings json.RawMessage
	Actions  json.RawMessage
	Iat      int64
}

// RemoteChanges is the answer of CrownTelemetryRemoteChanges.
type RemoteChanges struct {
	Revision int64
	Changes  []RemoteChange
	// LogRequest is the change whose log the core asks for, "" for none.
	LogRequest string
}

// RemoteResult is what the client did with a change.
type RemoteResult struct {
	ChangeID string
	Status   string
	Reasons  []string
	Skipped  []string
	LogID    string
}

// HistoryEntry is one row of CrownTelemetryRemoteHistory.
type HistoryEntry struct {
	ChangeID  string
	N         int64
	ReceivedT int64
	// Status is "" while the client has not answered.
	Status   string
	Settings json.RawMessage
	Actions  json.RawMessage
	Skipped  []string
	LogID    string
	Reasons  []string
}

// bumpRemote marks a change of what RemoteChanges answers.
func (s *Sender) bumpRemote() {
	s.access.Lock()
	s.remoteRevision++
	close(s.remoteChanged)
	s.remoteChanged = make(chan struct{})
	s.access.Unlock()
}

// received handles the changes of a /v1/sync 200, in the server's order (ascending n).
func (s *Sender) received(changes []remote.SignedChange) {
	if len(changes) == 0 {
		return
	}
	s.remoteAccess.Lock()
	defer s.remoteAccess.Unlock()
	log.Printf("telemetry: sync: %d remote change(s) received", len(changes))
	claimed := false
	for _, signed := range changes {
		if s.handle(signed) {
			claimed = true
		}
	}
	if claimed {
		s.bumpRemote()
	}
	s.changed()
}

// handle checks one change and claims it or reports its rejection; true when it was claimed.
func (s *Sender) handle(signed remote.SignedChange) bool {
	now := s.now().UnixMilli()
	var keys []remote.Key
	for _, key := range s.t.Config().Keys {
		keys = append(keys, remote.Key{Kid: key.Kid, Public: key.Key})
	}
	var pairs []remote.Pair
	for _, pair := range s.t.Pairs() {
		pairs = append(pairs, remote.Pair{Sub: pair.Sub, HWID: pair.HWID})
	}
	verdict := remote.Check(signed, remote.CheckState{
		Keys: keys, Pairs: pairs, LastN: s.remote.LastN, Known: s.remote.Known, NowMs: now,
		// The core does not know the own servers' names: the client looks a select_server name up when it applies.
		AnyServerName: true,
	})
	plan := remote.PlanFor(signed, verdict)
	if !plan.Apply() {
		s.reportRejected(plan, now)
		return false
	}
	record := remote.RecordFor(plan)
	record.Iat = plan.Change.Iat
	record.Settings = settingsRecord(plan.Change.Settings)
	claimed, err := s.remote.Claim(plan.Change, now, remote.LeaseMs, func() (remote.Record, error) { return record, nil })
	if err != nil || !claimed {
		log.Printf("telemetry: remote change %s n=%d not claimed", plan.ChangeID, plan.N)
		return false
	}
	log.Printf("telemetry: remote change %s n=%d kid=%s accepted: waits for the client", plan.ChangeID, plan.N, plan.Kid)
	return true
}

// reportRejected: a line in the log and one remote_change_result per change and reason, at most 20 new ones a day.
func (s *Sender) reportRejected(plan remote.Plan, now int64) {
	reason := ""
	if len(plan.Reasons) > 0 {
		reason = plan.Reasons[0]
	}
	log.Printf("telemetry: remote change %s n=%d kid=%s rejected: %s", plan.ChangeID, plan.N, plan.Kid, reason)
	fields := map[string]any{
		"change_id": plan.ChangeID,
		"status":    remote.StatusRejected,
		"reasons":   plan.Reasons,
		"kid":       plan.Kid,
	}
	if plan.N > 0 {
		fields["n"] = plan.N
	}
	if len(plan.Skipped) > 0 {
		fields["skipped"] = plan.Skipped
	}
	s.remote.ReportRejected(plan, now, func() bool {
		queued, err := s.t.EmitID(plan.EventID, remote.TypeResult, fields)
		return err == nil && queued
	})
}

// settingsRecord is the settings of a change as the history keeps them: each key with its new value.
func settingsRecord(settings remote.Settings) []remote.RecordSetting {
	values := map[string]any{}
	if settings.TrafficMode != nil {
		values["traffic_mode"] = *settings.TrafficMode
	}
	if settings.RemoteDNS != nil {
		values["remote_dns"] = *settings.RemoteDNS
	}
	if settings.DirectDNS != nil {
		values["direct_dns"] = *settings.DirectDNS
	}
	if settings.MTU != nil {
		values["mtu"] = *settings.MTU
	}
	if settings.VPNIPv6 != nil {
		values["vpn_ipv6"] = *settings.VPNIPv6
	}
	if settings.SubAutoUpdate != nil {
		values["sub_auto_update"] = *settings.SubAutoUpdate
	}
	out := []remote.RecordSetting{}
	for _, key := range settings.Keys() {
		value, found := values[key]
		if !found {
			continue
		}
		raw, _ := json.Marshal(value) // strings, numbers and booleans always marshal
		out = append(out, remote.RecordSetting{Key: key, After: raw})
	}
	return out
}

// settingsJSON is the settings of a record as one object, "{}" for none.
func settingsJSON(settings []remote.RecordSetting) json.RawMessage {
	object := map[string]json.RawMessage{}
	for _, setting := range settings {
		if len(setting.After) > 0 {
			object[setting.Key] = setting.After
		}
	}
	raw, _ := json.Marshal(object)
	return raw
}

func actionsJSON(actions json.RawMessage) json.RawMessage {
	if len(actions) == 0 {
		return json.RawMessage("[]")
	}
	return actions
}

// RemoteChanges answers CrownTelemetryRemoteChanges: the changes waiting for the client, oldest first. With wait > 0 it
// answers once the revision differs from known, or after wait (capped at MaxRemoteWait).
func (s *Sender) RemoteChanges(ctx context.Context, known int64, wait time.Duration) (RemoteChanges, error) {
	wait = min(wait, MaxRemoteWait)
	if wait > 0 {
		timer := time.NewTimer(wait)
		defer timer.Stop()
	poll:
		for {
			s.access.Lock()
			revision, changed := s.remoteRevision, s.remoteChanged
			s.access.Unlock()
			if revision != known {
				break
			}
			select {
			case <-changed:
			case <-timer.C:
				break poll
			case <-ctx.Done():
				return RemoteChanges{}, ctx.Err()
			}
		}
	}
	s.access.Lock()
	answer := RemoteChanges{Revision: s.remoteRevision}
	taken := map[string]bool{}
	for change := range s.st.RemoteLogs {
		taken[change] = true
	}
	s.access.Unlock()
	pending := s.pendingRows()
	for _, row := range pending {
		answer.Changes = append(answer.Changes, RemoteChange{
			ID: row.ID, N: row.N, Kid: row.Record.Kid, Settings: settingsJSON(row.Record.Settings),
			Actions: actionsJSON(row.Record.Actions), Iat: row.Record.Iat,
		})
		if answer.LogRequest == "" && !taken[row.ID] && hasAction(row.Record, remote.ActionSendLog) {
			answer.LogRequest = row.ID
		}
	}
	return answer, nil
}

// pendingRows are the claimed changes the client has not answered, by n.
func (s *Sender) pendingRows() []remote.Row {
	var rows []remote.Row
	for _, row := range s.remote.History() {
		if row.Pending() {
			rows = append(rows, row)
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].N < rows[j].N })
	return rows
}

func hasAction(record remote.Record, action string) bool {
	return slices.ContainsFunc(remote.ActionsOf(record.Actions), func(a remote.Action) bool { return a.Action == action })
}

// RemoteChangeResult answers CrownTelemetryRemoteChangeResult: the result of a pending change goes as its one
// remote_change_result (its id is fixed by the change) and the row is done. A change unknown or already answered is
// taken as done: the client may send a result again when the first answer was lost.
func (s *Sender) RemoteChangeResult(result RemoteResult) error {
	if !slices.Contains([]string{remote.StatusApplied, remote.StatusPartiallySkipped, remote.StatusRejected}, result.Status) {
		return errUnknownStatus
	}
	s.remoteAccess.Lock()
	defer s.remoteAccess.Unlock()
	row := s.remote.Row(result.ChangeID)
	if row == nil || !row.Pending() {
		return nil
	}
	record := row.Record
	reasons := slices.Clone(record.Reasons)
	for _, reason := range result.Reasons {
		if slices.Contains(resultReasons, reason) && !slices.Contains(reasons, reason) {
			reasons = append(reasons, reason)
		}
	}
	// The parts the core held back (not_remote) never reach the client: they lead the skipped ones and make an
	// applied change partially skipped, as remote.Outcome does.
	skipped := slices.Clone(record.Unapplied)
	for _, part := range cleanSkipped(result.Skipped) {
		// A client that plans the same parts out (RemoteChanges.cpp) names them again.
		if !slices.Contains(skipped, part) {
			skipped = append(skipped, part)
		}
	}
	skipped = skipped[:min(len(skipped), maxSkipped)]
	status := result.Status
	if status == remote.StatusApplied && len(record.Unapplied) > 0 {
		status = remote.StatusPartiallySkipped
	}
	s.access.Lock()
	// The Crown-Log-Id of the log the core itself took for this change; a log_id the core does not know never goes.
	logID := s.st.RemoteLogs[row.ID]
	s.access.Unlock()
	fields := map[string]any{
		"change_id": row.ID,
		"n":         row.N,
		"kid":       record.Kid,
		"status":    status,
		"reasons":   nonNil(reasons),
		"skipped":   nonNil(skipped),
	}
	if logID != "" {
		fields["log_id"] = logID
	}
	if _, err := s.t.EmitID(remote.ResultEventID(row.ID), remote.TypeResult, fields); err != nil {
		log.Printf("telemetry: the result of remote change %s not queued: %v", row.ID, err)
	}
	record.Status, record.Skipped, record.Reasons, record.LogID = status, skipped, reasons, logID
	s.remote.Update(row.ID, record, remote.StateDone, 0)
	log.Printf("telemetry: remote change %s n=%d: %s", row.ID, row.N, status)
	s.access.Lock()
	delete(s.st.RemoteLogs, row.ID)
	s.access.Unlock()
	s.bumpRemote()
	s.changed()
	return nil
}

func nonNil(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}

// cleanSkipped keeps the skipped parts the contract takes: at most maxSkipped, each printable and at most 256 bytes.
func cleanSkipped(skipped []string) []string {
	var out []string
	for _, part := range skipped {
		if len(out) == maxSkipped {
			break
		}
		if part == "" || len(part) > maxSkippedSize || !printable(part) {
			continue
		}
		out = append(out, part)
	}
	return out
}

func printable(text string) bool {
	for _, r := range text {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}

// RemoteHistory answers CrownTelemetryRemoteHistory, newest first.
func (s *Sender) RemoteHistory() []HistoryEntry {
	rows := s.remote.History()
	out := make([]HistoryEntry, 0, len(rows))
	for _, row := range rows {
		entry := HistoryEntry{
			ChangeID: row.ID, N: row.N, ReceivedT: row.ReceivedAt, Settings: settingsJSON(row.Record.Settings),
			Actions: actionsJSON(row.Record.Actions), Skipped: row.Record.Skipped, LogID: row.Record.LogID,
			Reasons: row.Record.Reasons,
		}
		if !row.Pending() {
			entry.Status = row.Record.Status
		}
		out = append(out, entry)
	}
	return out
}

// takeRemoteLog records that the log bundle id was taken for the pending change changeID; false when no pending
// change of that id asks for a log.
func (s *Sender) takeRemoteLog(changeID, id string) bool {
	s.remoteAccess.Lock()
	defer s.remoteAccess.Unlock()
	row := s.remote.Row(changeID)
	if row == nil || !row.Pending() || !hasAction(row.Record, remote.ActionSendLog) {
		return false
	}
	s.access.Lock()
	if s.st.RemoteLogs == nil {
		s.st.RemoteLogs = map[string]string{}
	}
	s.st.RemoteLogs[changeID] = id
	s.access.Unlock()
	s.bumpRemote()
	return true
}

// dropRemoteLog forgets the log bundle id that another one replaced before it was sent: the change it was taken for
// asks for a log again.
func (s *Sender) dropRemoteLog(id string) {
	s.remoteAccess.Lock()
	defer s.remoteAccess.Unlock()
	s.access.Lock()
	dropped := false
	for change, taken := range s.st.RemoteLogs {
		if taken == id {
			delete(s.st.RemoteLogs, change)
			dropped = true
		}
	}
	s.access.Unlock()
	if dropped {
		s.bumpRemote()
	}
}
