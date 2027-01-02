package desktop

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"ThroneCore/crown/api"
	"ThroneCore/crown/telemetry"
	"ThroneCore/crown/telemetry/remote"
	"google.golang.org/protobuf/proto"
)

// The synthetic peer implements only the documented frame format. The real
// dispatcher starts a host egress monitor, so never start it in these tests.
type telemetryPair struct {
	*telemetryPipe
	peer   net.Conn
	exited chan struct{}
	reaped atomic.Int32
}

func telemetryEndpoints(t *testing.T) *telemetryPair {
	t.Helper()
	local, peer := net.Pipe()
	f := &telemetryPair{peer: peer, exited: make(chan struct{})}
	f.telemetryPipe = startTelemetryPipe(t.Context(), local, f.exited, func() { f.reaped.Add(1) })
	t.Cleanup(func() {
		f.close()
		peer.Close()
		if f.reaped.Load() != 1 {
			t.Error("disposable child not reaped exactly once")
		}
	})
	return f
}

func (f *telemetryPair) request(t *testing.T, method string, want proto.Message) uint32 {
	t.Helper()
	if err := f.peer.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var h [6]byte
	if _, err := io.ReadFull(f.peer, h[:]); err != nil {
		t.Fatal(err)
	}
	name := make([]byte, binary.LittleEndian.Uint16(h[4:]))
	if _, err := io.ReadFull(f.peer, name); err != nil || string(name) != method {
		t.Fatal("wrong method", err)
	}
	var size uint32
	if err := binary.Read(f.peer, binary.LittleEndian, &size); err != nil || size > telemetry.MaxStateBytes+32 {
		t.Fatal("bad request length", err)
	}
	body := make([]byte, size)
	b, err := proto.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(f.peer, body); err != nil || !bytes.Equal(b, body) {
		t.Fatal("wrong request body", err)
	}
	return binary.LittleEndian.Uint32(h[:4])
}

func (f *telemetryPair) frame(t *testing.T, id uint32, status byte, n uint32, body []byte) {
	t.Helper()
	buf := binary.LittleEndian.AppendUint32(nil, id)
	buf = append(buf, status)
	buf = binary.LittleEndian.AppendUint32(buf, n)
	if err := f.peer.SetWriteDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.peer.Write(append(buf, body...)); err != nil {
		t.Fatal(err)
	}
}

func (f *telemetryPair) reply(t *testing.T, id uint32, v proto.Message) {
	t.Helper()
	body, err := proto.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	f.frame(t, id, 0, uint32(len(body)), body)
}

func (f *telemetryPair) begin(ctx context.Context, method string, in, out proto.Message) <-chan error {
	result := make(chan error, 1)
	go func() { result <- f.call(ctx, method, in, out) }()
	return result
}

func telemetryResult(t *testing.T, result <-chan error) error {
	t.Helper()
	select {
	case err := <-result:
		return err
	case <-time.After(3 * time.Second):
		t.Fatal("call stuck")
	}
	return nil
}

func (f *telemetryPair) stopped(t *testing.T) {
	t.Helper()
	select {
	case <-f.done:
	case <-time.After(3 * time.Second):
		t.Fatal("session stuck")
	}
	if len(f.pending) != 0 || f.reaped.Load() != 1 {
		t.Fatal("unclean shutdown")
	}
	if err := f.call(t.Context(), statusRPC, &api.TelemetryStatusRequest{}, &api.TelemetryStatus{}); err == nil {
		t.Fatal("accepted after shutdown")
	}
}

const statusRPC = "CrownTelemetryStatus"
const exportRPC = "CrownTelemetryExportState"

func TestTelemetryTransportInterleaving(t *testing.T) {
	f := telemetryEndpoints(t)
	poll := &api.TelemetryExportStateRequest{KnownRevision: -1, WaitMs: 20000}
	state := &api.TelemetryState{}
	a := f.begin(t.Context(), exportRPC, poll, state)
	id := f.request(t, exportRPC, poll)
	status := &api.TelemetryStatus{Farewell: true}
	b := f.begin(t.Context(), statusRPC, &api.TelemetryStatusRequest{}, status)
	second := f.request(t, statusRPC, &api.TelemetryStatusRequest{})
	if id != 2 || second != 3 {
		t.Fatal("handshake ID reused")
	}
	f.reply(t, second, &api.TelemetryStatus{PendingEvents: 7})
	if err := telemetryResult(t, b); err != nil || status.PendingEvents != 7 || status.Farewell {
		t.Fatal("status mismatch", err)
	}
	select {
	case <-a:
		t.Fatal("status completed long poll")
	default:
	}
	f.reply(t, id, &api.TelemetryState{Revision: 9, State: []byte("synthetic")})
	if err := telemetryResult(t, a); err != nil || state.Revision != 9 || string(state.State) != "synthetic" {
		t.Fatal("export mismatch", err)
	}
}

func TestTelemetryTransportLateRead(t *testing.T) {
	f := telemetryEndpoints(t)
	ctx, cancel := context.WithCancel(t.Context())
	out := &api.TelemetryStatus{}
	old := f.begin(ctx, statusRPC, &api.TelemetryStatusRequest{}, out)
	id := f.request(t, statusRPC, &api.TelemetryStatusRequest{})
	cancel()
	if !errors.Is(telemetryResult(t, old), context.Canceled) {
		t.Fatal("canceled read")
	}
	out.PendingEvents = 41
	// Reuse the same destination after returning. No decoder or pending
	// record may still own the pointer when the old frame arrives.
	newCall := f.begin(t.Context(), statusRPC, &api.TelemetryStatusRequest{}, out)
	next := f.request(t, statusRPC, &api.TelemetryStatusRequest{})
	f.reply(t, id, &api.TelemetryStatus{PendingEvents: 111})
	f.reply(t, next, &api.TelemetryStatus{PendingEvents: 42})
	if err := telemetryResult(t, newCall); err != nil || out.PendingEvents != 42 {
		t.Fatal("crossed replies", err)
	}
	f.frame(t, id, 0, 0, nil)
	f.stopped(t)
}

func TestTelemetryTransportPrivateError(t *testing.T) {
	f := telemetryEndpoints(t)
	v := &api.TelemetryStatus{PendingEvents: 43}
	result := f.begin(t.Context(), statusRPC, &api.TelemetryStatusRequest{}, v)
	id := f.request(t, statusRPC, &api.TelemetryStatusRequest{})
	body := []byte("SYNTHETIC_DIAGNOSTIC")
	f.frame(t, id, 1, uint32(len(body)), body)
	if err := telemetryResult(t, result); err != errTelemetryPipe || strings.Contains(err.Error(), string(body)) || v.PendingEvents != 43 {
		t.Fatal("private response escaped")
	}
	result = f.begin(t.Context(), statusRPC, &api.TelemetryStatusRequest{}, v)
	id = f.request(t, statusRPC, &api.TelemetryStatusRequest{})
	f.reply(t, id, &api.TelemetryStatus{})
	if err := telemetryResult(t, result); err != nil || v.PendingEvents != 0 {
		t.Fatal("stream desynchronized")
	}
}

func TestTelemetryTransportBoundedPending(t *testing.T) {
	f := telemetryEndpoints(t)
	var ids []uint32
	for i := 0; i < telemetryPending; i++ {
		ctx, cancel := context.WithCancel(t.Context())
		call := f.begin(ctx, statusRPC, &api.TelemetryStatusRequest{}, &api.TelemetryStatus{})
		ids = append(ids, f.request(t, statusRPC, &api.TelemetryStatusRequest{}))
		cancel()
		if err := telemetryResult(t, call); err == nil {
			t.Fatal("canceled read succeeded")
		}
	}
	busy := f.begin(t.Context(), statusRPC, &api.TelemetryStatusRequest{}, &api.TelemetryStatus{})
	if telemetryResult(t, busy) != errTelemetryPipe {
		t.Fatal("unbounded pending reads")
	}
	for i := len(ids) - 1; i >= 0; i-- {
		f.frame(t, ids[i], 0, 0, nil)
	}
	ok := f.begin(t.Context(), statusRPC, &api.TelemetryStatusRequest{}, &api.TelemetryStatus{})
	id := f.request(t, statusRPC, &api.TelemetryStatusRequest{})
	f.frame(t, id, 0, 0, nil)
	if err := telemetryResult(t, ok); err != nil {
		t.Fatal(err)
	}
}

func TestTelemetryTransportInterruptedWrite(t *testing.T) {
	f := telemetryEndpoints(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	first := f.begin(ctx, statusRPC, &api.TelemetryStatusRequest{}, &api.TelemetryStatus{})
	var one [1]byte
	_ = f.peer.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, err := io.ReadFull(f.peer, one[:]); err != nil {
		t.Fatal(err)
	}
	queued, stop := context.WithCancel(t.Context())
	second := f.begin(queued, statusRPC, &api.TelemetryStatusRequest{}, &api.TelemetryStatus{})
	stop()
	if !errors.Is(telemetryResult(t, second), context.Canceled) || f.ctx.Err() != nil {
		t.Fatal("queued cancellation killed active writer")
	}
	cancel()
	if telemetryResult(t, first) == nil {
		t.Fatal("truncated write succeeded")
	}
	f.stopped(t)
}

func TestTelemetryTransportShutdown(t *testing.T) {
	for _, what := range []string{"exit", "close", "cancel mutation", "disconnect", "owner"} {
		t.Run(what, func(t *testing.T) {
			f := telemetryEndpoints(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			a := f.begin(t.Context(), exportRPC, &api.TelemetryExportStateRequest{}, &api.TelemetryState{})
			f.request(t, exportRPC, &api.TelemetryExportStateRequest{})
			b := f.begin(ctx, "CrownTelemetrySetDevice", &api.TelemetrySetDeviceRequest{}, &api.TelemetrySetDeviceResponse{})
			f.request(t, "CrownTelemetrySetDevice", &api.TelemetrySetDeviceRequest{})
			var wg sync.WaitGroup
			switch what {
			case "exit":
				close(f.exited)
			case "close":
				for i := 0; i < 4; i++ {
					wg.Go(f.close)
				}
			case "cancel mutation":
				cancel()
			case "disconnect":
				_ = f.peer.Close()
			case "owner":
				f.cancel()
			}
			f.stopped(t)
			wg.Wait()
			if telemetryResult(t, a) == nil || telemetryResult(t, b) == nil {
				t.Fatal("pending request succeeded after shutdown")
			}
		})
	}
}

func TestTelemetryTransportAllowedMethods(t *testing.T) {
	f := telemetryEndpoints(t)
	for _, c := range []struct {
		name    string
		in, out proto.Message
	}{
		{"RestoreState", &api.TelemetryRestoreStateRequest{}, &api.TelemetryRestoreStateResponse{}},
		{"SetDevice", &api.TelemetrySetDeviceRequest{}, &api.TelemetrySetDeviceResponse{}},
		{"RemoteHistory", &api.TelemetryRemoteHistoryRequest{}, &api.TelemetryRemoteHistory{Entries: []*api.TelemetryRemoteHistoryEntry{{ReceivedT: 7, Status: "applied", Skipped: []string{"test"}}}}},
		{"Record", &api.TelemetryRecordRequest{Type: "settings_snapshot", FieldsJson: "{}"}, &api.TelemetryRecordResponse{Queued: true}},
		{"SendLog", &api.TelemetrySendLogRequest{Reason: "button", LogText: []byte("synthetic"), Profiles: []string{"{}"}}, &api.TelemetrySendLogResponse{Outcome: "unavailable"}},
		{"Runner", &api.TelemetryRunnerRequest{Score: 17}, &api.TelemetryRunnerBoard{Best: 17}},
	} {
		method := "CrownTelemetry" + c.name
		out := c.out.ProtoReflect().New().Interface()
		result := f.begin(t.Context(), method, c.in, out)
		id := f.request(t, method, c.in)
		f.reply(t, id, c.out)
		if err := telemetryResult(t, result); err != nil || !proto.Equal(out, c.out) {
			t.Fatal(c.name, err)
		}
	}
}

func TestTelemetryTransportRefused(t *testing.T) {
	f := telemetryEndpoints(t)
	unknown := &api.TelemetryStatusRequest{}
	unknown.ProtoReflect().SetUnknown([]byte{8, 1})
	for _, c := range []struct {
		name    string
		in, out proto.Message
	}{
		{"Start", &api.TelemetryStatusRequest{}, &api.TelemetryStatus{}},
		{"CrownTelemetryRemoteChangeResult", &api.TelemetryRemoteChangeResultRequest{}, &api.TelemetryRemoteChangeResultResponse{}},
		{"CrownTelemetryRemoteChanges", &api.TelemetryRemoteChangesRequest{}, &api.TelemetryRemoteChanges{}},
		{"CrownTelemetryTrigger", &api.TelemetryTriggerRequest{}, &api.TelemetryTriggerResponse{}},
		{"CrownTelemetrySendLog", &api.TelemetrySendLogRequest{Reason: "remote", LogText: []byte("test"), Profiles: []string{"{}"}}, &api.TelemetrySendLogResponse{}},
		{"CrownTelemetrySendLog", &api.TelemetrySendLogRequest{Reason: "button", RemoteChangeId: "test", LogText: []byte("test"), Profiles: []string{"{}"}}, &api.TelemetrySendLogResponse{}},
		{"CrownTelemetryRecord", &api.TelemetryRecordRequest{Type: "remote_change_result"}, &api.TelemetryRecordResponse{}},
		{"CrownTelemetryRestoreState", &api.TelemetryRestoreStateRequest{State: make([]byte, telemetry.MaxStateBytes+1)}, &api.TelemetryRestoreStateResponse{}},
		{statusRPC, &api.TelemetryStatusRequest{}, &api.TelemetryState{}},
		{statusRPC, (*api.TelemetryStatusRequest)(nil), &api.TelemetryStatus{}},
		{statusRPC, unknown, &api.TelemetryStatus{}},
		{statusRPC, &api.TelemetryStatusRequest{}, (*api.TelemetryStatus)(nil)},
		{statusRPC, &api.TelemetryExportStateRequest{}, &api.TelemetryStatus{}},
	} {
		if err := telemetryResult(t, f.begin(t.Context(), c.name, c.in, c.out)); err != errTelemetryPipe {
			t.Fatal("unexpected admission", c.name)
		}
	}
	if f.last != 1 || len(f.slots) != 0 {
		t.Fatal("denied method reached the wire")
	}
}

func TestTelemetryTransportRejectsBadReplies(t *testing.T) {
	for _, c := range []struct {
		name   string
		id     uint32
		status byte
		n      uint32
		body   []byte
	}{
		{"future", 3, 0, 0, nil}, {"handshake", 1, 0, 0, nil}, {"unknown status", 2, 3, 0, nil},
		{"oversize", 2, 0, ^uint32(0), nil}, {"oversize error", 2, 1, 4097, nil},
		{"malformed", 2, 0, 3, []byte{8, 1, 0xff}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := telemetryEndpoints(t)
			out := &api.TelemetryStatus{PendingEvents: 41}
			result := f.begin(t.Context(), statusRPC, &api.TelemetryStatusRequest{}, out)
			f.request(t, statusRPC, &api.TelemetryStatusRequest{})
			f.frame(t, c.id, c.status, c.n, c.body)
			f.stopped(t)
			if telemetryResult(t, result) == nil || out.PendingEvents != 41 || out.Enabled {
				t.Fatal("invalid reply published")
			}
		})
	}
	for _, bad := range [][]byte{bytes.Repeat([]byte{10, 0}, remote.MaxRows+1), {10, 5, 0}, {10, 1, 8}} {
		if decodeTelemetryReply(bad, &api.TelemetryRemoteHistory{}) {
			t.Fatal("unsafe history")
		}
	}
	f := telemetryEndpoints(t)
	f.mu.Lock()
	f.last = ^uint32(0)
	f.mu.Unlock()
	if f.call(t.Context(), statusRPC, &api.TelemetryStatusRequest{}, &api.TelemetryStatus{}) == nil {
		t.Fatal("wrapped ID")
	}
	f.stopped(t)
}

func TestTelemetryTransportNeedsVerifiedChild(t *testing.T) {
	local, peer := net.Pipe()
	defer peer.Close()
	b := &telemetryStandBinding{conn: local}
	for i := 0; i < 2; i++ {
		if p, err := b.bind(t.Context()); err == nil || p != nil {
			t.Fatal("missing verified stand accepted")
		}
	}
	_ = peer.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := peer.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Fatal("unbound connection left open", err)
	}
}

func TestTelemetryTransportConcurrentWriters(t *testing.T) {
	f := telemetryEndpoints(t)
	// Give each concurrent caller an independent value. ID order depends
	// on which writer ran first, so recover the expected value on the peer.
	var replies [telemetryPending]api.TelemetryState
	var results [telemetryPending]<-chan error
	for i := range replies {
		results[i] = f.begin(t.Context(), exportRPC, &api.TelemetryExportStateRequest{KnownRevision: int64(i + 1)}, &replies[i])
	}
	var revisions [telemetryPending]int64
	_ = f.peer.SetReadDeadline(time.Now().Add(3 * time.Second))
	for i := range revisions {
		var frame [10 + len(exportRPC) + 2]byte
		if _, err := io.ReadFull(f.peer, frame[:]); err != nil {
			t.Fatal(err)
		}
		n := 6 + len(exportRPC)
		if binary.LittleEndian.Uint32(frame[:4]) != uint32(i+2) || binary.LittleEndian.Uint16(frame[4:6]) != uint16(len(exportRPC)) ||
			string(frame[6:n]) != exportRPC || binary.LittleEndian.Uint32(frame[n:n+4]) != 2 {
			t.Fatal("interleaved request")
		}
		var req api.TelemetryExportStateRequest
		if err := proto.Unmarshal(frame[n+4:], &req); err != nil {
			t.Fatal(err)
		}
		revisions[i] = req.KnownRevision
	}
	for i := len(revisions) - 1; i >= 0; i-- {
		f.reply(t, uint32(i+2), &api.TelemetryState{Revision: revisions[i]})
	}
	for i := range results {
		if err := telemetryResult(t, results[i]); err != nil || replies[i].Revision != int64(i+1) {
			t.Fatal("misrouted reply", err)
		}
	}
}

func TestTelemetryTransportPartialReadOwnerCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	local, peer := net.Pipe()
	f := &telemetryPair{peer: peer, exited: make(chan struct{})}
	f.telemetryPipe = startTelemetryPipe(ctx, local, f.exited, func() { f.reaped.Add(1) })
	defer peer.Close()
	defer f.close()
	out := &api.TelemetryState{Revision: 20}
	result := f.begin(t.Context(), exportRPC, &api.TelemetryExportStateRequest{}, out)
	id := f.request(t, exportRPC, &api.TelemetryExportStateRequest{})
	f.frame(t, id, 0, 500, []byte{8, 1})
	cancel()
	f.stopped(t)
	if telemetryResult(t, result) == nil || out.Revision != 20 {
		t.Fatal("partial reply published")
	}
}

func TestTelemetryTransportHistoryWindow(t *testing.T) {
	const method = "CrownTelemetryRemoteHistory"
	for _, tc := range []struct {
		name    string
		pending func(int) bool
		want    int
	}{
		{"older pending", func(i int) bool { return i == 1 }, remote.MaxRows + 1},
		{"all pending", func(int) bool { return true }, remote.MaxRows + 1},
		{"newest pending", func(i int) bool { return i == remote.MaxRows+1 }, remote.MaxRows},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := remote.NewStore()
			for i := 1; i <= remote.MaxRows+1; i++ {
				change := &remote.Change{ID: fmt.Sprintf("00000000-0000-4000-8000-%012d", i), N: int64(i), HWID: "synthetic"}
				if ok, err := store.Claim(change, 1700000000000+change.N, remote.LeaseMs, func() (remote.Record, error) { return remote.Record{}, nil }); !ok || err != nil {
					t.Fatal("claim", i, err)
				}
				if !tc.pending(i) {
					store.Update(change.ID, remote.Record{Status: remote.StatusApplied}, remote.StateDone, 0)
				}
			}
			history := &api.TelemetryRemoteHistory{}
			for _, r := range store.History() {
				history.Entries = append(history.Entries, &api.TelemetryRemoteHistoryEntry{
					ChangeId: r.ID, N: r.N, ReceivedT: r.ReceivedAt, Status: r.Record.Status, SettingsJson: fmt.Sprintf(`{"mtu":%d}`, 1300+r.N),
				})
			}
			if len(history.Entries) != tc.want {
				t.Fatal("unexpected store size", len(history.Entries))
			}
			f := telemetryEndpoints(t)
			req := &api.TelemetryRemoteHistoryRequest{}
			out := &api.TelemetryRemoteHistory{}
			result := f.begin(t.Context(), method, req, out)
			f.reply(t, f.request(t, method, req), history)
			if err := telemetryResult(t, result); err != nil {
				t.Fatal(err)
			}
			if !proto.Equal(out, &api.TelemetryRemoteHistory{Entries: history.Entries[:remote.MaxRows]}) {
				t.Fatal("wrong history window")
			}
			status := &api.TelemetryStatus{}
			result = f.begin(t.Context(), statusRPC, &api.TelemetryStatusRequest{}, status)
			f.reply(t, f.request(t, statusRPC, &api.TelemetryStatusRequest{}), &api.TelemetryStatus{Enabled: true})
			if err := telemetryResult(t, result); err != nil || !status.Enabled {
				t.Fatal("status after history", err)
			}
		})
	}
}

func TestTelemetryTransportHistoryTail(t *testing.T) {
	const method = "CrownTelemetryRemoteHistory"
	// Include one valid overflow row before the bad data.
	prefix := bytes.Repeat([]byte{10, 2, 16, 1}, remote.MaxRows+1)
	for name, tail := range map[string][]byte{
		"empty":            {10, 0},
		"truncated":        {10, 2, 16},
		"bad varint":       {10, 1, 16},
		"bad string":       {10, 3, 34, 1, 0xff},
		"bad field number": {10, 6, 0x80, 0x80, 0x80, 0x80, 0x10, 0},
		"too many fields":  append([]byte{10, 0x82, 2}, bytes.Repeat([]byte{58, 0}, 129)...),
		"oversize":         nil,
	} {
		t.Run(name, func(t *testing.T) {
			f := telemetryEndpoints(t)
			req := &api.TelemetryRemoteHistoryRequest{}
			out := &api.TelemetryRemoteHistory{}
			result := f.begin(t.Context(), method, req, out)
			id := f.request(t, method, req)
			if tail == nil {
				f.frame(t, id, 0, (2<<20)+1, nil)
			} else {
				body := append(prefix, tail...)
				f.frame(t, id, 0, uint32(len(body)), body)
			}
			f.stopped(t)
			if telemetryResult(t, result) == nil || len(out.Entries) != 0 {
				t.Fatal("published partial history")
			}
		})
	}
}

func TestTelemetryTransportHistoryAllocationBound(t *testing.T) {
	empty := bytes.Repeat([]byte{10, 0}, remote.MaxRows)
	var out api.TelemetryRemoteHistory
	if !decodeTelemetryReply(empty, &out) || len(out.Entries) != remote.MaxRows {
		t.Fatal("empty entry control")
	}
	// The same newest rows incur the same allocations, even with many
	// older rows containing repeated strings to validate and discard.
	row := []byte{10, 8, 16, 1, 58, 1, 'a', 58, 1, 'b'}
	allocs := func(n int) float64 {
		body := bytes.Repeat(row, n)
		return testing.AllocsPerRun(5, func() {
			if !decodeTelemetryReply(body, &out) || len(out.Entries) != remote.MaxRows {
				t.Fatal("wrong history length")
			}
		})
	}
	if base, large := allocs(remote.MaxRows), allocs(10000); large > base {
		t.Fatalf("discarded entries allocated objects: %v vs %v", large, base)
	}
}
