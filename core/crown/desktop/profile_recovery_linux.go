package desktop

import (
	"context"
	"io"
	"sync/atomic"

	"ThroneCore/crown/desktop/connection"
	"ThroneCore/crown/desktop/protectionrecovery"
)

// One helper connection per Manager. There is deliberately no platform
// registration here. A missing or unqualified service cannot grant TUN.
type linuxRecovery struct {
	active atomic.Pointer[linuxWatch]
}
type linuxWatch struct {
	*protectionrecovery.Watch
	owner *linuxRecovery
	bound atomic.Bool
}

func (l *linuxRecovery) Recover(ctx context.Context) error {
	if l.active.Load() != nil {
		return errProxyRestore
	}
	return protectionrecovery.Recover(ctx)
}
func (l *linuxRecovery) Prepare(ctx context.Context, s protectionSettings) (protectionWatch, error) {
	if !s.Tun || !s.valid() || l.active.Load() != nil {
		return nil, connection.ErrUnsupported
	}
	w, err := protectionrecovery.Prepare(ctx, protectionrecovery.Plan{MTU: s.MTU, IPv6: s.IPv6, Strict: s.StrictRoute, Guard: s.KillSwitch})
	if err != nil {
		return nil, err
	}
	watch := &linuxWatch{Watch: w, owner: l}
	if !l.active.CompareAndSwap(nil, watch) {
		end, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		_ = w.Restore(end)
		return nil, errProxyRestore
	}
	return watch, nil
}
func (w *linuxWatch) Restore(ctx context.Context) error {
	if w.owner.active.Load() != w || w.Watch.Restore(ctx) != nil || !w.owner.active.CompareAndSwap(w, nil) {
		return errProxyRestore
	}
	return nil
}

// Manager closes guard stdin only after confirmed Core.Stop. Keep the
// guard up while the independent service drains any confirmed residuals.
// If no core was authorised there is nothing to drain (including pre-READY
// cancellation). The manager still waits for guard exit and final readback.
type drainGuard struct {
	io.WriteCloser
	watch *linuxWatch
}

func (g drainGuard) Close() error {
	if g.watch.bound.Load() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*timeout)
		defer cancel()
		if g.watch.Drain(ctx) != nil {
			return errProxyRestore
		}
	}
	return g.WriteCloser.Close()
}

type linuxProtectedSession struct {
	*proxySession
	watch *linuxWatch
}

func (s *linuxProtectedSession) Stop(ctx context.Context) error {
	select {
	case <-s.done:
		return nil
	default:
	}
	if s.watch.BeforeStop(ctx) != nil {
		select {
		case <-s.done:
			return nil
		default:
			return errProxyRestore
		}
	}
	return s.proxySession.Stop(ctx)
}
