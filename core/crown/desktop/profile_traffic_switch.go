package desktop

import (
	"context"
	"time"

	"ThroneCore/crown/desktop/catalog"
	"ThroneCore/crown/desktop/routing"
)

// Standard and Intelligence share one verified plan. No other edit can
// change a live session. Stage the SQL update before the RPC and commit
// only after readback. The stream restores the old mode on commit failure.
type trafficChange struct {
	from, to  routing.Mode
	applied   chan error
	committed chan bool
}

func (s *trafficSession) commit(ctx context.Context, commit func() error, before profileList, next *routeSettings) error {
	old := before.routes.routePolicy
	if !trafficOverlay(old.Mode) || !trafficOverlay(next.Mode) || old.Mode == next.Mode || s.choice != before.view.Selection.Effective {
		return catalog.ErrChanged
	}
	old.Mode, old.Detect = next.Mode, next.Detect
	if !old.same(next.routePolicy) {
		return catalog.ErrChanged
	}
	change := trafficChange{from: before.routes.Mode, to: next.Mode, applied: make(chan error, 1), committed: make(chan bool, 1)}
	timer := time.NewTimer(2 * timeout)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-s.done:
		return catalog.ErrChanged
	case <-timer.C:
		return catalog.ErrChanged
	case s.changes <- change:
	}
	ok := false
	defer func() { change.committed <- ok }()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-s.done:
		return catalog.ErrChanged
	case <-timer.C:
		return catalog.ErrChanged
	case err := <-change.applied:
		if err != nil {
			return err
		}
	}
	if err := commit(); err != nil {
		return err
	}
	ok = true
	return nil
}

func (s *trafficSession) switchMode(ctx context.Context, ctrl trafficRPC, change trafficChange) (trafficSnapshot, error) {
	if s.mode != change.from {
		change.applied <- catalog.ErrChanged
		return trafficSnapshot{}, catalog.ErrChanged
	}
	err := s.setMode(ctx, ctrl, change.to)
	var snapshot trafficSnapshot
	if err == nil {
		snapshot, err = s.snapshot(ctx, ctrl)
	}
	change.applied <- err
	if err != nil {
		// An RPC failure leaves the state uncertain. Retire this child.
		return trafficSnapshot{}, err
	}
	select {
	case <-ctx.Done():
		return trafficSnapshot{}, ctx.Err()
	case ok := <-change.committed:
		if ok {
			return snapshot, nil
		}
	}
	if err = s.setMode(ctx, ctrl, change.from); err != nil {
		return trafficSnapshot{}, err
	}
	return s.snapshot(ctx, ctrl)
}
