package telemetryclient

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"time"

	"ThroneCore/crown/api"
	desktop "ThroneCore/crown/desktop/telemetry"
	"ThroneCore/crown/telemetry/remote"
	"ThroneCore/crown/telemetry/sender"
	"google.golang.org/protobuf/proto"
)

// RemoteOptions are supplied only by the isolated lab owner. Call is a
// separate capability from ordinary telemetry. Bind returns the applier
// for this exact consent or nil, and must stop waiting on revocation.
type RemoteOptions struct {
	Call Call
	Bind func(context.Context) desktop.Applier
}

// The single Service poll loop owns the batch from RemoteChanges until
// the next poll. No callback gets to substitute a newly granted consent.
type remoteSession struct {
	*core
	client        *Client
	options       RemoteOptions
	grant         context.Context
	revisionGrant context.Context
	bound         desktop.Applier
	batch         remoteBatch
	bundle        *sender.LogRequest
}

func (s *remoteSession) active() bool {
	return s.grant != nil && s.client.RemoteConsent() == s.grant
}

func (s *remoteSession) invoke(ctx context.Context, method string, in, out proto.Message, wait time.Duration) error {
	if ctx.Err() != nil || !s.active() {
		return errBlocked
	}
	op, cancel := context.WithTimeout(s.grant, wait+5*time.Second)
	defer cancel()
	stop := context.AfterFunc(ctx, cancel)
	defer stop()
	if op.Err() != nil || s.options.Call(op, "CrownTelemetry"+method, in, out) != nil || op.Err() != nil || ctx.Err() != nil || !s.active() || len(out.ProtoReflect().GetUnknown()) != 0 {
		return errBlocked
	}
	return nil
}

func (s *remoteSession) RemoteChanges(ctx context.Context, known int64, wait time.Duration) (sender.RemoteChanges, error) {
	s.grant, s.bound, s.batch, s.bundle = nil, nil, remoteBatch{}, nil
	if s.options.Call == nil || s.options.Bind == nil || known < 0 || wait < 0 || wait > sender.MaxRemoteWait {
		return sender.RemoteChanges{}, errBlocked
	}
	// No startup error and retry delay while the device and export are
	// settling. A queued wakeup is only a hint, never a grant in itself.
	for {
		s.grant = s.client.RemoteConsent()
		if s.grant != nil {
			break
		}
		select {
		case <-ctx.Done():
			return sender.RemoteChanges{}, ctx.Err()
		case <-s.client.Done():
			return sender.RemoteChanges{}, errBlocked
		case <-s.client.grants:
		}
	}
	// KnownRevision belongs to the last successfully returned grant. A
	// failed first poll on a new grant must keep starting at zero.
	if s.grant != s.revisionGrant {
		known = 0
	}
	req := &api.TelemetryRemoteChangesRequest{KnownRevision: known, WaitMs: int32(wait.Milliseconds())}
	var reply api.TelemetryRemoteChanges
	if err := s.invoke(ctx, "RemoteChanges", req, &reply, wait); err != nil {
		return sender.RemoteChanges{}, err
	}
	changes, batch, ok := checkedRemoteChanges(&reply, known)
	if !ok || !s.active() || ctx.Err() != nil {
		return sender.RemoteChanges{}, errBlocked
	}
	if len(changes.Changes) == 0 {
		s.revisionGrant = s.grant
		return changes, nil
	}
	// Never enter the service's at-most-once ledger without a live owner.
	if !s.client.ConfirmRemote(s.grant) || ctx.Err() != nil {
		return sender.RemoteChanges{}, errBlocked
	}
	bound := s.options.Bind(s.grant)
	if bound == nil || !s.active() || ctx.Err() != nil {
		return sender.RemoteChanges{}, errBlocked
	}
	s.bound, s.batch, s.revisionGrant = bound, batch, s.grant
	return changes, nil
}

func (s *remoteSession) ApplySettings(ctx context.Context, raw json.RawMessage) ([]string, bool, error) {
	if ctx.Err() != nil || s.bound == nil || !s.active() {
		return nil, false, errBlocked
	}
	return s.bound.ApplySettings(s.grant, raw)
}

func (s *remoteSession) Act(ctx context.Context, action string, target *remote.Server, reloaded bool) (string, bool, error) {
	if ctx.Err() != nil || s.bound == nil || !s.active() {
		return remote.ResultUnavailable, false, nil
	}
	return s.bound.Act(s.grant, action, target, reloaded)
}

func (s *remoteSession) SupportLog(ctx context.Context) ([]byte, []string, error) {
	b := &s.batch
	if !s.active() || ctx.Err() != nil || s.bound == nil || b.request == "" || len(b.logs) == 0 || b.logs[0] != b.request {
		return nil, nil, errBlocked
	}
	// The service immediately pairs this collection with SendLog. A
	// later poll or a different pending row cannot borrow the request.
	id := b.request
	b.request = ""
	data, profiles, err := s.bound.SupportLog(s.grant)
	if err != nil || !s.active() || ctx.Err() != nil || len(data) == 0 || len(data) > 3<<20 || len(profiles) == 0 || len(profiles) > 4096 {
		return nil, nil, errBlocked
	}
	s.bundle = &sender.LogRequest{RemoteChangeID: id, Log: bytes.Clone(data), Profiles: slices.Clone(profiles)}
	return data, profiles, nil
}

func (s *remoteSession) SendLog(ctx context.Context, r sender.LogRequest) (sender.LogResult, error) {
	bundle := s.bundle
	s.bundle = nil
	if bundle == nil || r.Reason != "remote" || r.RemoteChangeID != bundle.RemoteChangeID || r.Wait != 0 || r.CrashID != "" ||
		len(r.RepairArchive) != 0 || !bytes.Equal(r.Log, bundle.Log) || !slices.Equal(r.Profiles, bundle.Profiles) {
		return sender.LogResult{}, errBlocked
	}
	req := &api.TelemetrySendLogRequest{Reason: "remote", RemoteChangeId: bundle.RemoteChangeID, LogText: bundle.Log, Profiles: bundle.Profiles}
	var reply api.TelemetrySendLogResponse
	if proto.Size(req) > 4<<20 || s.invoke(ctx, "SendLog", req, &reply, 0) != nil || reply.Number != "" {
		return sender.LogResult{}, errBlocked
	}
	if reply.Outcome == sender.LogUnavailable && reply.LogId == "" {
		return sender.LogResult{Outcome: reply.Outcome}, nil
	}
	if reply.Outcome != sender.LogQueued || !remoteUUID.MatchString(reply.LogId) {
		return sender.LogResult{}, errBlocked
	}
	return sender.LogResult{ID: reply.LogId, Outcome: reply.Outcome}, nil
}

func (s *remoteSession) RemoteChangeResult(r sender.RemoteResult) error {
	if s.bound == nil || !s.active() || !s.batch.accepts(r) {
		return errBlocked
	}
	if len(s.batch.logs) > 0 && s.batch.logs[0] == r.ChangeID {
		s.batch.logs = s.batch.logs[1:]
	}
	req := &api.TelemetryRemoteChangeResultRequest{ChangeId: r.ChangeID, Status: r.Status, Skipped: slices.Clone(r.Skipped), LogId: r.LogID}
	return s.invoke(s.grant, "RemoteChangeResult", req, &api.TelemetryRemoteChangeResultResponse{}, 0)
}

func (s *remoteSession) notify(n desktop.Notice, notify bool) {
	if _, ok := s.batch.parts[n.ChangeID]; ok && s.bound != nil && s.active() {
		s.client.RemoteNotice(s.grant, n, notify)
	}
}
