package desktop

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"ThroneCore/crown/api"
	"ThroneCore/crown/telemetry/remote"
	"ThroneCore/crown/telemetry/sender"
	"google.golang.org/protobuf/proto"
)

const (
	pipePollRPC   = "CrownTelemetryRemoteChanges"
	pipeResultRPC = "CrownTelemetryRemoteChangeResult"
	pipeLogRPC    = "CrownTelemetrySendLog"
	pipeChangeID  = "11111111-1111-4111-8111-1111111111ab"
	pipeLogID     = "22222222-2222-4222-8222-2222222222ab"
)

func pipeStandLog(t *testing.T) *api.TelemetrySendLogRequest {
	t.Helper()
	data, profiles, err := collectStandLog(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return &api.TelemetrySendLogRequest{Reason: "remote", RemoteChangeId: pipeChangeID, LogText: data, Profiles: profiles}
}

func pipeStandPoll() *api.TelemetryRemoteChanges {
	row := &api.TelemetryRemoteChange{Id: pipeChangeID, N: 1, Kid: "stand", SettingsJson: "{}", ActionsJson: "[{\"action\":\"send_log\"}]", Iat: 17}
	return &api.TelemetryRemoteChanges{Revision: 2, Changes: []*api.TelemetryRemoteChange{row}, LogRequested: true, LogRequestChangeId: pipeChangeID}
}

func (f *telemetryPair) beginStandRemote(ctx context.Context, method string, in, out proto.Message) <-chan error {
	result := make(chan error, 1)
	go func() { result <- f.callRemote(ctx, method, in, out) }()
	return result
}

func TestStandSessionPipePrivateGrant(t *testing.T) {
	f := telemetryEndpoints(t)
	other := telemetryEndpoints(t)
	ctx := t.Context()
	for _, tc := range []struct {
		method    string
		in, reply proto.Message
	}{
		{pipePollRPC, &api.TelemetryRemoteChangesRequest{KnownRevision: 1, WaitMs: int32(sender.MaxRemoteWait.Milliseconds())}, pipeStandPoll()},
		{pipeResultRPC, &api.TelemetryRemoteChangeResultRequest{ChangeId: pipeChangeID, Status: remote.StatusApplied, Skipped: []string{"reconnect:service_off"}, LogId: pipeLogID}, &api.TelemetryRemoteChangeResultResponse{}},
		{pipeResultRPC, &api.TelemetryRemoteChangeResultRequest{ChangeId: pipeChangeID, Status: remote.StatusPartiallySkipped, Skipped: []string{"mtu:unavailable", "send_log:unavailable"}}, &api.TelemetryRemoteChangeResultResponse{}},
		{pipeLogRPC, pipeStandLog(t), &api.TelemetrySendLogResponse{LogId: pipeLogID, Outcome: sender.LogQueued}},
		{pipeLogRPC, pipeStandLog(t), &api.TelemetrySendLogResponse{Outcome: sender.LogUnavailable}},
	} {
		out := tc.reply.ProtoReflect().New().Interface()
		before := f.last
		if ordinary, ok := telemetryMethods[tc.method]; ok && (tc.method != pipeLogRPC || ordinary.accepts(tc.in, out)) {
			t.Fatal("remote method in public transport", tc.method)
		}
		if f.call(ctx, tc.method, tc.in, out) != errTelemetryPipe {
			t.Fatal("missing grant", tc.method)
		}
		for _, grant := range []standRemoteGrant{
			{other.telemetryPipe, tc.method, tc.in},
			{f.telemetryPipe, statusRPC, tc.in},
			{f.telemetryPipe, tc.method, proto.Clone(tc.in)},
		} {
			if f.call(context.WithValue(ctx, standRemoteKey{}, grant), tc.method, tc.in, out) != errTelemetryPipe {
				t.Fatal("borrowed grant", tc.method)
			}
		}
		if f.last != before || len(f.slots) != 0 {
			t.Fatal("denied remote call wrote a frame")
		}
		done := f.beginStandRemote(ctx, tc.method, tc.in, out)
		id := f.request(t, tc.method, tc.in)
		f.reply(t, id, tc.reply)
		if err := telemetryResult(t, done); err != nil || !proto.Equal(out, tc.reply) {
			t.Fatal(tc.method, err)
		}
	}
	// The shared method name must not let either caller borrow the other's policy.
	button := &api.TelemetrySendLogRequest{Reason: "button", LogText: []byte("synthetic"), Profiles: []string{"{}"}, WaitMs: 1}
	out := &api.TelemetrySendLogResponse{}
	if f.callRemote(ctx, pipeLogRPC, button, out) != errTelemetryPipe || f.callRemote(ctx, statusRPC, &api.TelemetryStatusRequest{}, &api.TelemetryStatus{}) != errTelemetryPipe {
		t.Fatal("private caller sent a public method")
	}
	done := f.begin(ctx, pipeLogRPC, button, out)
	id := f.request(t, pipeLogRPC, button)
	reply := &api.TelemetrySendLogResponse{Outcome: sender.LogSent, Number: "K7F2"}
	f.reply(t, id, reply)
	if err := telemetryResult(t, done); err != nil || !proto.Equal(reply, out) {
		t.Fatal("button", err)
	}
}

func TestStandSessionPipeRefusesRequests(t *testing.T) {
	f := telemetryEndpoints(t)
	bad := func(method string, in, out proto.Message) {
		t.Helper()
		if f.callRemote(t.Context(), method, in, out) != errTelemetryPipe || f.last != 1 || len(f.slots) != 0 {
			t.Fatal("invalid request admitted", method)
		}
	}
	for _, req := range []*api.TelemetryRemoteChangesRequest{
		nil, {KnownRevision: -1}, {WaitMs: -1}, {WaitMs: int32(sender.MaxRemoteWait.Milliseconds()) + 1},
	} {
		bad(pipePollRPC, req, &api.TelemetryRemoteChanges{})
	}
	bad(pipePollRPC, &api.TelemetryRemoteChangesRequest{}, &api.TelemetryStatus{})
	for _, edit := range []func(*api.TelemetryRemoteChangeResultRequest){
		func(r *api.TelemetryRemoteChangeResultRequest) { r.ChangeId = strings.ToUpper(r.ChangeId) },
		func(r *api.TelemetryRemoteChangeResultRequest) { r.LogId = "opaque" },
		func(r *api.TelemetryRemoteChangeResultRequest) { r.Status = "rejected" },
		func(r *api.TelemetryRemoteChangeResultRequest) { r.Reasons = []string{"free text"} },
		func(r *api.TelemetryRemoteChangeResultRequest) { r.Status = remote.StatusPartiallySkipped },
		func(r *api.TelemetryRemoteChangeResultRequest) { r.Skipped = []string{"send_log:unavailable"} },
		func(r *api.TelemetryRemoteChangeResultRequest) {
			r.Status = remote.StatusPartiallySkipped
			r.Skipped = []string{"send_log:unavailable"}
			r.LogId = pipeLogID
		},
		func(r *api.TelemetryRemoteChangeResultRequest) {
			r.Skipped = []string{"reconnect:service_off", "reconnect:service_off"}
		},
		func(r *api.TelemetryRemoteChangeResultRequest) { r.Skipped = []string{"run_repair:service_off"} },
		func(r *api.TelemetryRemoteChangeResultRequest) {
			r.Skipped = []string{"other:unavailable"}
			r.Status = remote.StatusPartiallySkipped
		},
		func(r *api.TelemetryRemoteChangeResultRequest) { r.Skipped = []string{"reconnect:free text"} },
	} {
		r := &api.TelemetryRemoteChangeResultRequest{ChangeId: pipeChangeID, Status: remote.StatusApplied}
		edit(r)
		bad(pipeResultRPC, r, &api.TelemetryRemoteChangeResultResponse{})
	}
	for _, edit := range []func(*api.TelemetrySendLogRequest){
		func(r *api.TelemetrySendLogRequest) { r.Reason = "crash" },
		func(r *api.TelemetrySendLogRequest) { r.WaitMs = 1 },
		func(r *api.TelemetrySendLogRequest) { r.RemoteChangeId = "" },
		func(r *api.TelemetrySendLogRequest) { r.CrashId = pipeLogID },
		func(r *api.TelemetrySendLogRequest) { r.RepairArchive = []byte("archive") },
		func(r *api.TelemetrySendLogRequest) { r.LogText = append(r.LogText, '!') },
		func(r *api.TelemetrySendLogRequest) { r.Profiles[0] = "{}" },
		func(r *api.TelemetrySendLogRequest) { r.Profiles = append(r.Profiles, "{}") },
		func(r *api.TelemetrySendLogRequest) { r.ProtoReflect().SetUnknown([]byte{80, 1}) },
	} {
		r := pipeStandLog(t)
		edit(r)
		bad(pipeLogRPC, r, &api.TelemetrySendLogResponse{})
	}
}

func TestStandSessionPipeCancelPollPermitsWithdrawal(t *testing.T) {
	f := telemetryEndpoints(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	req := &api.TelemetryRemoteChangesRequest{KnownRevision: 1, WaitMs: int32(sender.MaxRemoteWait.Milliseconds())}
	out := &api.TelemetryRemoteChanges{Revision: 41}
	done := f.beginStandRemote(ctx, pipePollRPC, req, out)
	id := f.request(t, pipePollRPC, req)
	cancel()
	if !errors.Is(telemetryResult(t, done), context.Canceled) || f.ctx.Err() != nil {
		t.Fatal("canceled poll killed session")
	}
	// The consent journal still needs a SetDevice with no subscriptions.
	const withdraw = "CrownTelemetrySetDevice"
	record := &api.TelemetrySetDeviceRequest{}
	reply := &api.TelemetrySetDeviceResponse{Enabled: true}
	next := f.begin(t.Context(), withdraw, record, reply)
	ack := f.request(t, withdraw, record)
	f.reply(t, id, pipeStandPoll())
	f.reply(t, ack, &api.TelemetrySetDeviceResponse{})
	if err := telemetryResult(t, next); err != nil || reply.Enabled || !proto.Equal(out, &api.TelemetryRemoteChanges{Revision: 41}) || len(f.slots) != 0 {
		t.Fatal("late poll changed caller output or disrupted withdrawal", err)
	}
}

func TestStandSessionPipeCancelMutationCloses(t *testing.T) {
	for _, tc := range []struct {
		method  string
		in, out proto.Message
	}{
		{pipeResultRPC, &api.TelemetryRemoteChangeResultRequest{ChangeId: pipeChangeID, Status: remote.StatusApplied}, &api.TelemetryRemoteChangeResultResponse{}},
		{pipeLogRPC, pipeStandLog(t), &api.TelemetrySendLogResponse{}},
	} {
		t.Run(tc.method, func(t *testing.T) {
			f := telemetryEndpoints(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := f.beginStandRemote(ctx, tc.method, tc.in, tc.out)
			f.request(t, tc.method, tc.in)
			cancel()
			if telemetryResult(t, done) == nil {
				t.Fatal("revoked mutation succeeded")
			}
			f.stopped(t)
		})
	}
}

func pipeStandWire(t *testing.T, v proto.Message) []byte {
	t.Helper()
	wire, err := proto.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return wire
}

func TestStandSessionPipeBoundedReplies(t *testing.T) {
	poll := &api.TelemetryRemoteChanges{}
	row := pipeStandPoll().Changes[0]
	single := pipeStandWire(t, &api.TelemetryRemoteChanges{Changes: []*api.TelemetryRemoteChange{row}})
	// The wire guard bounds allocation. The client checks row identity and ordering.
	if !boundedStandRemoteReply(bytes.Repeat(single, remote.MaxRows), poll) || !boundedStandRemoteReply(nil, poll) {
		t.Fatal("valid row count rejected")
	}
	duplicateN := append([]byte(nil), single...)
	duplicateN[1] += 2
	duplicateN = append(duplicateN, 16, 2)
	large := pipeStandPoll()
	large.Changes[0].SettingsJson = strings.Repeat("x", remote.MaxWrapperField+1)
	invalidKid := pipeStandPoll()
	invalidKid.Changes[0].Kid = strings.Repeat("x", 33)
	for i, b := range [][]byte{
		bytes.Repeat(single, remote.MaxRows+1), bytes.Repeat([]byte{18, 0}, standPollLimit/2), duplicateN,
		pipeStandWire(t, large), pipeStandWire(t, invalidKid), single[:len(single)-1],
		{8, 1, 8, 2}, {8, 128, 0}, {8, 128}, {18, 2, 8, 1}, {18, 130, 0, 8, 1}, {24, 1}, {24, 2}, {11, 12}, {40, 0}, {0x88, 0, 1},
		pipeStandWire(t, &api.TelemetryRemoteChanges{Revision: -1}),
	} {
		if boundedStandRemoteReply(b, poll) {
			t.Fatalf("invalid poll %d", i)
		}
	}
	if boundedStandRemoteReply([]byte{8, 1}, &api.TelemetryRemoteChangeResultResponse{}) {
		t.Fatal("nonempty ack")
	}
	for _, reply := range []*api.TelemetrySendLogResponse{
		{}, {Outcome: sender.LogQueued}, {Outcome: sender.LogQueued, LogId: "opaque"},
		{Outcome: sender.LogUnavailable, LogId: pipeLogID}, {Outcome: sender.LogUnavailable, Number: "K7F2"},
		{Outcome: sender.LogSent, LogId: pipeLogID},
	} {
		if boundedStandRemoteReply(pipeStandWire(t, reply), reply) {
			t.Fatal("invalid log reply")
		}
	}
}

func TestStandSessionPipeInvalidFrames(t *testing.T) {
	for _, tc := range []struct {
		name, method string
		in, out      proto.Message
		size         uint32
		body         []byte
	}{
		{"too large", pipePollRPC, &api.TelemetryRemoteChangesRequest{}, &api.TelemetryRemoteChanges{Revision: 3}, standPollLimit + 1, nil},
		{"duplicate scalar", pipePollRPC, &api.TelemetryRemoteChangesRequest{}, &api.TelemetryRemoteChanges{Revision: 3}, 4, []byte{8, 1, 8, 2}},
		{"nonempty ack", pipeResultRPC, &api.TelemetryRemoteChangeResultRequest{ChangeId: pipeChangeID, Status: remote.StatusApplied}, &api.TelemetryRemoteChangeResultResponse{}, 1, nil},
		{"missing log outcome", pipeLogRPC, pipeStandLog(t), &api.TelemetrySendLogResponse{Number: "old"}, 0, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := telemetryEndpoints(t)
			before := proto.Clone(tc.out)
			done := f.beginStandRemote(t.Context(), tc.method, tc.in, tc.out)
			id := f.request(t, tc.method, tc.in)
			f.frame(t, id, 0, tc.size, tc.body)
			f.stopped(t)
			if telemetryResult(t, done) == nil || !proto.Equal(tc.out, before) {
				t.Fatal("unsafe reply published")
			}
		})
	}
}
