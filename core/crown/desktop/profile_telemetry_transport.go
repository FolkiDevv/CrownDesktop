package desktop

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"runtime"
	"sync"
	"time"

	"ThroneCore/crown/api"
	"ThroneCore/crown/desktop/telemetryclient"
	"google.golang.org/protobuf/proto"
)

var errTelemetryPipe = errors.New("private telemetry call unavailable")

// Both private launchers must prove a fresh, exclusive connection before
// any RPC. The ordinary VPN core is never an input.
type telemetryStandBinding = telemetryBinding

type telemetryBinding struct {
	mu     sync.Mutex
	conn   net.Conn
	child  *child
	verify func(context.Context, *os.Process) error
}

// bind consumes ownership even on failure. Recheck the OS peer and reuse
// the desktop's ID 1 privilege handshake before starting a single reader.
func (b *telemetryBinding) bind(ctx context.Context) (*telemetryPipe, error) {
	b.mu.Lock()
	conn, ch, verify := b.conn, b.child, b.verify
	b.conn, b.child, b.verify = nil, nil, nil
	b.mu.Unlock()
	ok := false
	defer func() {
		if !ok {
			if conn != nil {
				_ = conn.Close()
			}
			if ch != nil && ch.process != nil && ch.done != nil {
				ch.stop()
			}
		}
	}()
	if ctx.Err() != nil || conn == nil || ch == nil || ch.process == nil || ch.process.Pid <= 0 || ch.done == nil || verify == nil {
		return nil, errTelemetryPipe
	}
	if _, unix := conn.(*net.UnixConn); runtime.GOOS != "windows" && !unix {
		return nil, errTelemetryPipe
	}
	pid, err := peerPID(conn)
	if err != nil || pid != ch.process.Pid || verify(ctx, ch.process) != nil || ctx.Err() != nil {
		return nil, errTelemetryPipe
	}
	if !telemetryHandshake(ctx, conn, pid) {
		return nil, errTelemetryPipe
	}
	select {
	case <-ch.done:
		return nil, errTelemetryPipe
	default:
	}
	ok = true
	return startTelemetryPipe(ctx, conn, ch.done, ch.stop), nil
}

func telemetryHandshake(ctx context.Context, conn net.Conn, pid int) bool {
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	elevated, err := privileges(conn, pid)
	return stop() && err == nil && !elevated && ctx.Err() == nil
}

const telemetryPending = 8

// The wire is internal/rpc/dispatch.go. Each active ID owns a private
// protobuf and a buffered completion, never a pointer to a caller's output.
// Even an abandoned read occupies a slot until its frame is consumed.
type telemetryPendingCall struct {
	reply   proto.Message
	limit   uint32
	remote  bool
	result  chan error
	expires *time.Timer
}

type telemetryPipe struct {
	ctx    context.Context
	cancel context.CancelFunc
	conn   net.Conn
	done   chan struct{}
	writer chan struct{}
	slots  chan struct{}

	mu      sync.Mutex
	last    uint32
	pending map[uint32]*telemetryPendingCall
	active  sync.WaitGroup
}

var _ telemetryclient.Call = (*telemetryPipe)(nil).call

// Only bind may transfer a real stream here. The owner must close the pipe
// with its telemetry client and cancel the client when the pipe terminates.
func startTelemetryPipe(parent context.Context, conn net.Conn, exited <-chan struct{}, reap func()) *telemetryPipe {
	ctx, cancel := context.WithCancel(parent)
	p := &telemetryPipe{ctx: ctx, cancel: cancel, conn: conn, done: make(chan struct{}),
		writer: make(chan struct{}, 1), slots: make(chan struct{}, telemetryPending),
		last: 1, pending: make(map[uint32]*telemetryPendingCall)}
	p.active.Go(p.readReplies)
	go func() {
		select {
		case <-ctx.Done():
		case <-exited:
			cancel()
		}
		_ = conn.Close()
		reap()
		p.mu.Lock()
		// Once canceled, no call can pass admission under this lock.
		for _, q := range p.pending {
			q.expires.Stop()
		}
		clear(p.pending)
		p.mu.Unlock()
		p.active.Wait()
		close(p.done)
	}()
	return p
}

func (p *telemetryPipe) close() {
	p.cancel()
	<-p.done
}

func (p *telemetryPipe) call(ctx context.Context, method string, in, out proto.Message) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	p.mu.Lock()
	if p.ctx.Err() != nil {
		p.mu.Unlock()
		return errTelemetryPipe
	}
	select {
	case p.slots <- struct{}{}:
		p.active.Add(1)
	default:
		p.mu.Unlock()
		return errTelemetryPipe
	}
	p.mu.Unlock()
	defer p.active.Done()

	// The reader takes over this slot only once a frame has an ID.
	q, spec, err := p.send(ctx, method, in, out)
	if err != nil {
		<-p.slots
		return err
	}
	select {
	case err = <-q.result:
	case <-p.ctx.Done():
		return errTelemetryPipe
	case <-ctx.Done():
		// dispatch has no cancel frame. Do not let a potentially mutating
		// request continue on a reusable session after revocation.
		if !spec.readOnly {
			p.cancel()
		}
		return ctx.Err()
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil || p.ctx.Err() != nil {
		return errTelemetryPipe
	}
	proto.Reset(out)
	proto.Merge(out, q.reply)
	return nil
}

// Serialize only the write. A queued caller can abandon its place without
// touching another writer's deadline. A partial write poisons the stream.
func (p *telemetryPipe) send(ctx context.Context, method string, in, out proto.Message) (*telemetryPendingCall, telemetryMethod, error) {
	spec, ok := telemetryMethods[method]
	if grant, private := ctx.Value(standRemoteKey{}).(standRemoteGrant); private {
		spec, ok = grant.resolve(p, method, in)
	} else if method == standCrashRPC {
		req, valid := in.(*api.TelemetryReportCrashRequest)
		ok = valid && req != nil && ctx.Value(standCrashKey{p}) == req
		spec = standCrashMethod()
	} else if method == standRepairRPC {
		req, valid := in.(*api.RepairRecordRunRequest)
		ok = valid && req != nil && ctx.Value(standRepairKey{p}) == req
		spec = telemetryRPC[*api.RepairRecordRunRequest, *api.RepairRecordRunResponse](2048, 16, 0, false)
	}
	if !ok || !spec.accepts(in, out) {
		return nil, spec, errTelemetryPipe
	}
	select {
	case p.writer <- struct{}{}:
	case <-ctx.Done():
		return nil, spec, ctx.Err()
	case <-p.ctx.Done():
		return nil, spec, errTelemetryPipe
	}
	defer func() { <-p.writer }()
	body, err := proto.Marshal(in)
	if err != nil || len(body) > spec.request {
		return nil, spec, errTelemetryPipe
	}
	frame := make([]byte, 0, 10+len(method)+len(body))
	frame = binary.LittleEndian.AppendUint32(frame, 0)
	frame = binary.LittleEndian.AppendUint16(frame, uint16(len(method)))
	frame = append(frame, method...)
	frame = binary.LittleEndian.AppendUint32(frame, uint32(len(body)))
	frame = append(frame, body...)
	q := &telemetryPendingCall{reply: out.ProtoReflect().New().Interface(), limit: spec.response, remote: spec.remote, result: make(chan error, 1)}
	p.mu.Lock()
	if ctx.Err() != nil {
		p.mu.Unlock()
		return nil, spec, ctx.Err()
	}
	if p.ctx.Err() != nil || p.last == ^uint32(0) {
		p.mu.Unlock()
		p.cancel()
		return nil, spec, errTelemetryPipe
	}
	p.last++
	binary.LittleEndian.PutUint32(frame, p.last)
	q.expires = time.AfterFunc(spec.wait+timeout, p.cancel)
	p.pending[p.last] = q
	p.mu.Unlock()

	// Limit a stuck writer independently of long poll duration. Wait for
	// any cancellation callback before releasing the shared write deadline.
	if p.conn.SetWriteDeadline(time.Now().Add(timeout)) != nil {
		p.cancel()
		return q, spec, nil
	}
	fired := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		if p.conn.SetWriteDeadline(time.Now()) != nil {
			p.cancel()
		}
		close(fired)
	})
	n, err := p.conn.Write(frame)
	if !stop() {
		<-fired
	}
	if err != nil || n != len(frame) || p.conn.SetWriteDeadline(time.Time{}) != nil {
		p.cancel()
	}
	return q, spec, nil
}

func (p *telemetryPipe) readReplies() {
	defer p.cancel()
	for {
		var h [9]byte
		if _, err := io.ReadFull(p.conn, h[:]); err != nil {
			return
		}
		id := binary.LittleEndian.Uint32(h[:4])
		n := binary.LittleEndian.Uint32(h[5:])
		p.mu.Lock()
		q := p.pending[id]
		p.mu.Unlock()
		if q == nil || h[4] > 1 || h[4] == 0 && n > q.limit || h[4] == 1 && n > 4096 {
			return
		}
		var result error
		if h[4] != 0 {
			// Never propagate a peer error string (it can include input).
			if _, err := io.CopyN(io.Discard, p.conn, int64(n)); err != nil {
				return
			}
			result = errTelemetryPipe
		} else {
			body := make([]byte, n)
			if _, err := io.ReadFull(p.conn, body); err != nil || q.remote && !boundedStandRemoteReply(body, q.reply) || !decodeTelemetryReply(body, q.reply) {
				return
			}
		}
		p.mu.Lock()
		delete(p.pending, id)
		q.expires.Stop()
		p.mu.Unlock()
		<-p.slots
		q.result <- result
	}
}
