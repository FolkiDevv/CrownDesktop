package protectionrecovery

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"sync"
	"time"
)

// A connection owns exactly one transaction. Fixed-size frames and one
// in-flight request. No deserialised arguments for privileged operations.
const (
	recoverOld byte = iota + 1
	prepare
	guard
	core
	capture
	verify
	beforeStop
	drain
	restore
)

type frame [38]byte

func request(op byte, pid int, config digest) frame {
	f := frame{op}
	binary.BigEndian.PutUint32(f[1:5], uint32(pid))
	copy(f[5:37], config[:])
	return f
}
func prepareRequest(p Plan) frame {
	f := request(prepare, int(p.MTU), digest{})
	if p.Guard {
		f[37] |= 1
	}
	if p.IPv6 {
		f[37] |= 2
	}
	if p.Strict {
		f[37] |= 4
	}
	return f
}

func (t *transaction) handle(ctx context.Context, f frame) error {
	switch f {
	case frame{recoverOld}:
		return t.recover(ctx)
	case prepareRequest(t.q.Plan):
		return t.prepare(ctx, t.q.Plan)
	case frame{capture}:
		return t.capture(ctx)
	case frame{verify}:
		return t.verify(ctx)
	case frame{beforeStop}:
		return t.readback(ctx, true)
	case frame{drain}:
		return t.rollback(ctx, true)
	case frame{restore}:
		return t.rollback(ctx, false)
	}
	pid := int(binary.BigEndian.Uint32(f[1:5]))
	if pid > 1 && (f == request(guard, pid, digest{}) || f == request(core, pid, t.q.Config)) {
		return t.bind(ctx, pid, f[0] == guard, t.q.Config)
	}
	return errUnsafe
}

func (t *transaction) serve(c net.Conn, peer func() bool) {
	defer c.Close()
	defer func() {
		if t.r != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()
			_ = t.rollback(ctx, false)
		}
	}()
	for {
		var f frame
		if _, err := io.ReadFull(c, f[:]); err != nil || !peer() {
			return
		}
		deadline := 8 * time.Second
		if f[0] == restore || f[0] == recoverOld {
			deadline = 15 * time.Second
		}
		ctx, cancel := context.WithTimeout(context.Background(), deadline)
		err := t.handle(ctx, f)
		cancel()
		if err != nil && (f[0] == recoverOld || f[0] == restore) {
			// Keep failed or foreign recovery pending. No implicit second try.
			t.r = nil
		}
		reply := byte(0)
		if err == nil {
			reply = f[0]
		}
		if c.SetWriteDeadline(time.Now().Add(time.Second)) != nil {
			return
		}
		if _, err := c.Write([]byte{reply}); err != nil || f[0] == recoverOld || f[0] == restore {
			return
		}
	}
}

type Watch struct {
	conn  net.Conn
	mu    sync.Mutex
	done  chan struct{}
	reply chan byte
}

func watch(c net.Conn) *Watch {
	w := &Watch{conn: c, done: make(chan struct{}), reply: make(chan byte, 1)}
	go func() {
		defer close(w.done)
		defer close(w.reply)
		defer c.Close()
		var b [1]byte
		for {
			if _, err := io.ReadFull(c, b[:]); err != nil {
				return
			}
			select {
			case w.reply <- b[0]:
			default:
				return
			}
		}
	}()
	return w
}
func (w *Watch) Done() <-chan struct{} { return w.done }
func (w *Watch) call(ctx context.Context, f frame) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if ctx.Err() != nil {
		return errUnsafe
	}
	if w.conn.SetWriteDeadline(time.Now().Add(time.Second)) != nil {
		return errUnsafe
	}
	if _, err := w.conn.Write(f[:]); err != nil {
		w.conn.Close()
		return errUnsafe
	}
	select {
	case ack, ok := <-w.reply:
		if !ok || ack != f[0] || ctx.Err() != nil {
			return errUnsafe
		}
		return nil
	case <-ctx.Done():
		// Drain a cancelled command's bounded reply before any guard close.
		// Closing here would orphan a live guarded transaction.
		select {
		case <-w.reply:
		case <-time.After(9 * time.Second):
			w.conn.Close()
		}
		return errUnsafe
	case <-time.After(17 * time.Second):
		w.conn.Close()
		return errUnsafe
	}
}
func (w *Watch) BindGuard(ctx context.Context, pid int) error {
	return w.call(ctx, request(guard, pid, digest{}))
}
func (w *Watch) BindCore(ctx context.Context, pid int, config []byte) error {
	return w.call(ctx, request(core, pid, hash(config)))
}
func (w *Watch) Capture(ctx context.Context) error    { return w.call(ctx, frame{capture}) }
func (w *Watch) Verify(ctx context.Context) error     { return w.call(ctx, frame{verify}) }
func (w *Watch) BeforeStop(ctx context.Context) error { return w.call(ctx, frame{beforeStop}) }
func (w *Watch) Drain(ctx context.Context) error      { return w.call(ctx, frame{drain}) }
func (w *Watch) Restore(ctx context.Context) error {
	defer w.conn.Close()
	return w.call(ctx, frame{restore})
}
