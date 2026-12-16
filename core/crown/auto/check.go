package auto

import (
	"context"
	"fmt"
	"time"

	"ThroneCore/crown/netwatch"
	"ThroneCore/crown/prober"
	"ThroneCore/crown/regime"
)

// startLocked cancels the check in flight and starts the next one on h. A retry does not move lastCheckMs.
func (w *Watcher) startLocked(s *session, h netwatch.Handle, reason string, retry bool) {
	ticket := w.gate.Begin(h, w.modeRevision, w.mode)
	if !retry {
		now := w.monoMs()
		s.lastCheckMs = &now
	}
	s.lastCheckAt, s.lastCheckReason = time.Now(), reason
	w.cancelRetryLocked(s)
	if !retry {
		w.hintAfterCheckLocked(s)
	}
	if s.check != nil {
		s.check.cancel()
	}
	ctx, cancel := context.WithCancel(s.ctx)
	run := &checkRun{cancel: cancel, running: true}
	s.check, s.checkNetwork = run, h
	go w.run(ctx, s, run, ticket, reason)
}

// run is one check: the probes, a second look when the answers prove nothing, the wait for the network to settle
// during a hold, and the result put in force if the gate lets it through.
func (w *Watcher) run(ctx context.Context, s *session, run *checkRun, ticket regime.Ticket[netwatch.Handle], reason string) {
	h := ticket.Network
	tag := fmt.Sprintf("check #%d on network %d", ticket.Generation, h)
	defer func() {
		run.cancel()
		w.access.Lock()
		run.running = false
		w.access.Unlock()
	}()

	w.access.Lock()
	// The verdict followed so far, also on the network before, for the journal and the hint count.
	previous := s.applied
	if previous == "" && w.record != nil && w.record.Regime != nil {
		previous = string(*w.record.Regime)
	}
	if previous == "" {
		previous = "none"
	}
	// Every check, not only the one of a network change: a check asked for right after a change can replace the
	// change's own check before it ran, and the result of the network before must not outlive it. During a hold the
	// result of the network before stays; the hold forgets it in its own time.
	forgot := s.held == nil && w.gate.IsLatest(ticket) && w.forgetOtherNetworkLocked(h)
	mode, use := w.mode, w.zoneUseLocked()
	w.access.Unlock()
	if forgot {
		w.sync(fmt.Sprintf("network %d not checked yet", h))
	}
	// Outside «Авто» a check only serves the hint outside the whitelist zone.
	if (mode == nil || *mode != regime.ModeAuto) && use == "" {
		w.log("%s (%s) skipped: the mode is «%s», not «Авто», and no configuration for whitelists is in effect", tag, reason, modeKey(mode))
		return
	}
	w.log("%s (%s) started", tag, reason)
	result, ok := w.probeOnce(ctx, h, tag, "")
	if !ok {
		return
	}
	// A network that went away during the check leaves partial answers, which can read as whitelists. Such a result,
	// and whitelists with an allowed address missing, get a second look a moment later; a network change cancels it.
	if result.Inconclusive() || result.Partial() {
		what := "partial"
		if result.Inconclusive() {
			what = "inconclusive"
		}
		w.log("%s: %s, checking again in %d ms", tag, what, RecheckDelay.Milliseconds())
		if sleep(ctx, RecheckDelay) != nil {
			w.log("%s cancelled, its result is discarded", tag)
			return
		}
		if result, ok = w.probeOnce(ctx, h, tag, " (second look)"); !ok {
			return
		}
		if result.Inconclusive() {
			w.log("%s: the network went away during the check, the traffic mode stays as it is", tag)
			w.retryLater(s, ticket, "after the network went away")
			return
		}
	}
	verdict := result.Regime()
	if verdict == regime.NoInternet {
		w.remember(s, ticket, verdict)
		w.log("%s: no internet, the traffic mode stays as it is", tag)
		w.retryLater(s, ticket, "after no internet")
		return
	}
	w.access.Lock()
	if w.gate.IsLatest(ticket) {
		s.retries = 0
	}
	w.access.Unlock()
	if w.awaitSettled(ctx, s) != nil {
		w.log("%s cancelled, its result is discarded", tag)
		return
	}

	w.access.Lock()
	var current *netwatch.Handle
	if w.session == s && s.network != 0 {
		network := s.network
		current = &network
	}
	gate := w.gate.Verdict(ticket, current, w.mode, w.modeRevision)
	if gate == regime.Accepted {
		w.record = &regime.Record[netwatch.Handle]{Regime: &verdict, Network: h}
		w.recent.Add(verdict, h, w.monoMs())
		w.afterStoredLocked(s, h)
		s.applied = string(verdict)
		w.rememberLocked(s, ticket, verdict)
		if string(verdict) != previous {
			s.hintsInRow = 0
		}
	}
	w.access.Unlock()

	switch gate {
	case regime.Accepted:
		// In effect without a rebuild; a core still being built takes it when it starts (WantedMode).
		w.sync(fmt.Sprintf("%s: %s", tag, verdict))
		w.log("%s: %s applied (was %s)", tag, verdict, previous)
		if w.onRegime != nil && string(verdict) != previous {
			w.onRegime(previous, string(verdict))
		}
	case regime.Superseded:
		w.log("%s: result %s discarded, a newer check replaced it", tag, verdict)
	case regime.OtherNetwork:
		w.log("%s: result %s discarded, the physical network changed", tag, verdict)
	case regime.ModeChanged:
		w.log("%s: result %s discarded, the mode was changed by the user", tag, verdict)
	}
}

// probeOnce runs the probes of one look at h; ok is false when the check was cancelled meanwhile.
func (w *Watcher) probeOnce(ctx context.Context, h netwatch.Handle, tag, look string) (result prober.Result, ok bool) {
	w.access.Lock()
	var mark uint32
	if w.core != nil {
		mark = w.core.Mark
	}
	w.access.Unlock()
	result = w.probe(ctx, h, mark, w.config())
	if ctx.Err() != nil {
		w.log("%s cancelled, its result is discarded", tag)
		return result, false
	}
	w.log("%s%s: %s in %d ms -> %s", tag, look, result.Summary(), result.Elapsed.Milliseconds(), result.Regime())
	return result, true
}

// retryLater: the latest check of the current network ended without a verdict, so the same network is checked again
// after regime.RetryDelayMs, at most regime.MaxRetries times in a row; then only the usual reasons.
func (w *Watcher) retryLater(s *session, ticket regime.Ticket[netwatch.Handle], after string) {
	w.access.Lock()
	defer w.access.Unlock()
	h := ticket.Network
	if w.session != s || s.network != h || !w.gate.IsLatest(ticket) {
		return
	}
	retry := s.retries + 1
	wait, ok := regime.RetryDelayMs(retry)
	if !ok {
		w.log("no more retries in network %d (%s), checks wait for the usual reasons", h, after)
		return
	}
	s.retries = retry
	reason := fmt.Sprintf("retry %d/%d %s", retry, regime.MaxRetries, after)
	w.log("%s in network %d in %d ms", reason, h, wait)
	w.cancelRetryLocked(s)
	gen := s.retryGen
	s.retry = time.AfterFunc(ms(wait), func() {
		w.access.Lock()
		defer w.access.Unlock()
		// A new check, a network change or the end of the session cancelled it; the retry is of its own network only.
		if w.session != s || s.retryGen != gen || s.network != h {
			return
		}
		s.retry = nil
		w.startLocked(s, h, reason, true)
	})
}

// cancelRetryLocked: a retry waiting is not needed any more.
func (w *Watcher) cancelRetryLocked(s *session) {
	if s.retry != nil {
		s.retry.Stop()
		s.retry = nil
	}
	s.retryGen++
}

func (w *Watcher) remember(s *session, ticket regime.Ticket[netwatch.Handle], found regime.Regime) {
	w.access.Lock()
	defer w.access.Unlock()
	if w.session == s {
		w.rememberLocked(s, ticket, found)
	}
}

// rememberLocked keeps what the check of ticket found in its network (State.Verdict). A verdict taken by a check that
// is no longer the latest leaves nothing known: the newer check has no result of its own yet.
func (w *Watcher) rememberLocked(s *session, ticket regime.Ticket[netwatch.Handle], found regime.Regime) {
	if w.gate.IsLatest(ticket) {
		s.lastResult = &regime.Record[netwatch.Handle]{Regime: &found, Network: ticket.Network}
		s.lastResultMs, s.lastResultTime = w.monoMs(), time.Now()
	} else if found != regime.NoInternet {
		s.lastResult = nil
	}
}

func (w *Watcher) zoneUseLocked() regime.ZoneUse {
	return regime.WhitelistZoneUse(w.mode, w.whitelistServer)
}

func modeKey(mode *regime.Mode) string {
	if mode == nil {
		return "not chosen"
	}
	return string(*mode)
}
