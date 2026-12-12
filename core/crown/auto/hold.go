package auto

import (
	"context"
	"fmt"
	"time"

	"ThroneCore/crown/netwatch"
	"ThroneCore/crown/regime"
)

// holdOutcome is what a network change does to the result in force.
type holdOutcome int

const (
	// holdNone: no hold, the result of the network before is forgotten as without one.
	holdNone holdOutcome = iota
	// holdHolding: the result in force stays for now; the new network is checked.
	holdHolding
	// holdBack: back in the network whose result is in force, known in this session: nothing changes, no check.
	holdBack
)

// holdLocked takes a change to h (also the first network of the session): the result in force stays until h has held
// settleMs (regime.HoldSettleMs, 0 for the first network) and has a result of its own, at most regime.HoldMaxMs.
func (w *Watcher) holdLocked(s *session, h netwatch.Handle, settleMs int64) holdOutcome {
	var stored *netwatch.Handle
	if w.record != nil {
		network := w.record.Network
		stored = &network
	}
	// A result of another network stored meanwhile is the one in force now, and a finding of any other network is not.
	if s.held != nil && (stored == nil || *stored != *s.held) {
		w.endHoldLocked(s)
		if s.lastResult != nil && (stored == nil || s.lastResult.Network != *stored) {
			s.lastResult = nil
		}
	}
	var known *regime.Regime
	if s.lastResult != nil && s.lastResult.Network == h {
		known = s.lastResult.Regime
	}
	switch regime.HoldArrival(h, s.held, stored, known) {
	case regime.ArrivalNone:
		return holdNone
	case regime.ArrivalBack:
		w.endHoldLocked(s)
		// The check of the network before runs on, and its result is discarded: it is not the latest any more.
		w.gate.Invalidate()
		w.log("network %d came back while its result %s was in force: nothing changes, no new check", h, *known)
		return holdBack
	case regime.ArrivalBackCheck:
		w.endHoldLocked(s)
		w.log("network %d came back while its result was in force: it stays, the network is checked", h)
		return holdHolding
	case regime.ArrivalStart:
		held := *stored
		s.held = &held
		s.holdGen++
		gen := s.holdGen
		s.holdOver = time.AfterFunc(ms(regime.HoldMaxMs), func() { w.onHoldOver(s, gen) })
		w.log("physical network %d, the result of network %d stays in force until %d holds %d ms and has its own result, at most %d ms",
			h, held, h, settleMs, regime.HoldMaxMs)
	case regime.ArrivalContinue:
		w.log("physical network %d, the result of network %d still in force", h, *s.held)
	}
	// awaitSettled counts HoldSettleMs from it: a shorter settleMs moves it back.
	s.heldArrivedMs = w.monoMs() - (regime.HoldSettleMs - settleMs)
	if s.settle != nil {
		s.settle.Stop()
	}
	s.settleGen++
	gen := s.settleGen
	s.settle = time.AfterFunc(ms(settleMs), func() { w.onSettled(s, h, gen) })
	return holdHolding
}

// endHoldLocked ends the hold: the result in force counts only for its own network again.
func (w *Watcher) endHoldLocked(s *session) {
	s.held = nil
	if s.settle != nil {
		s.settle.Stop()
		s.settle = nil
	}
	if s.holdOver != nil {
		s.holdOver.Stop()
		s.holdOver = nil
	}
	s.settleGen++
	s.holdGen++
}

// commitHoldLocked ends the hold in favour of the current network h; a finding of another network goes.
func (w *Watcher) commitHoldLocked(s *session, h netwatch.Handle) {
	if s.held == nil {
		return
	}
	w.endHoldLocked(s)
	if s.lastResult != nil && s.lastResult.Network != h {
		s.lastResult = nil
	}
}

// afterStoredLocked follows a result of the current network h put in force: the hold ends in its favour.
func (w *Watcher) afterStoredLocked(s *session, h netwatch.Handle) {
	if s.lastResult != nil && s.lastResult.Network != h {
		s.lastResult = nil
	}
	w.commitHoldLocked(s, h)
}

// onSettled: h held regime.HoldSettleMs during the hold. A verdict remembered for it applies now, and the check in
// flight confirms or corrects it; without one the result in force stays until the check or onHoldOver.
func (w *Watcher) onSettled(s *session, h netwatch.Handle, gen int) {
	w.access.Lock()
	if w.session != s || s.settleGen != gen || s.held == nil || s.network != h {
		w.access.Unlock()
		return
	}
	now := w.monoMs()
	recent := w.recent.Find(h, now)
	if recent == nil {
		w.access.Unlock()
		w.log("network %d held %d ms, no recent result of it: the result in force stays until its check", h, regime.HoldSettleMs)
		return
	}
	if w.record != nil && w.record.Network == h {
		// The check's own result came first, and it is newer.
		w.access.Unlock()
		return
	}
	verdict := recent.Regime
	// A verdict taken from Recent is not remembered again: only a check makes it new.
	w.record = &regime.Record[netwatch.Handle]{Regime: &verdict, Network: h}
	w.afterStoredLocked(s, h)
	s.applied = string(verdict)
	age := (now - recent.AtMs) / 1000
	w.access.Unlock()
	w.sync(fmt.Sprintf("network %d: its result %s from %d s ago", h, verdict, age))
	w.log("network %d held %d ms: its result %s from %d s ago applied, its check confirms it", h, regime.HoldSettleMs, verdict, age)
}

// onHoldOver: regime.HoldMaxMs after the hold began, the current network has no result yet: the smart rules until it
// has one.
func (w *Watcher) onHoldOver(s *session, gen int) {
	w.access.Lock()
	if w.session != s || s.holdGen != gen || s.held == nil {
		w.access.Unlock()
		return
	}
	h := s.network
	if h == 0 {
		w.endHoldLocked(s)
		w.access.Unlock()
		w.log("the hold ran out without a physical network")
		return
	}
	w.commitHoldLocked(s, h)
	w.log("network %d has no result after %d ms", h, regime.HoldMaxMs)
	forgot := w.forgetOtherNetworkLocked(h)
	w.access.Unlock()
	if forgot {
		w.sync(fmt.Sprintf("network %d not checked yet", h))
	}
}

// forgetOtherNetworkLocked: a result of another network no longer counts (traffic-modes «Моменты проверки белых
// списков»), so «Авто» routes like «Умный» until h has a result. It reports whether the result in force changed.
func (w *Watcher) forgetOtherNetworkLocked(h netwatch.Handle) bool {
	stored := w.record
	if stored != nil && stored.Network == h {
		return false
	}
	w.record = &regime.Record[netwatch.Handle]{Network: h}
	if stored != nil {
		w.log("physical network %d, the result of network %d (%s) no longer applies", h, stored.Network, regimeKey(stored.Regime))
	}
	return true
}

// awaitSettled: during a hold a verdict waits until its network has held regime.HoldSettleMs, so one gone again
// sooner changes nothing. It fails only when ctx is done.
func (w *Watcher) awaitSettled(ctx context.Context, s *session) error {
	for {
		w.access.Lock()
		held, arrived := s.held != nil, s.heldArrivedMs
		w.access.Unlock()
		if !held {
			return nil
		}
		wait := regime.HoldSettleWaitMs(arrived, w.monoMs())
		if wait <= 0 {
			return nil
		}
		if err := sleep(ctx, ms(wait)); err != nil {
			return err
		}
	}
}

// sleep waits d or until ctx is done, which it returns.
func sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func regimeKey(r *regime.Regime) string {
	if r == nil {
		return "none"
	}
	return string(*r)
}
