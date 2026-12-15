package auto

import (
	"fmt"
	"time"

	"ThroneCore/crown/netwatch"
	"ThroneCore/crown/regime"
	"ThroneCore/crown/selector/crownauto"
)

// hintRecheck is how soon a hint that a check in flight held back is decided again.
const hintRecheck = 5 * time.Second

// selectorState is a managed auto-selector of the running core as its events told it (crownauto.Listen, ADR 0013):
// what the hints read, with no read of the selector itself.
type selectorState struct {
	// heard: an event told the tier of the selection or that nobody answers.
	heard    bool
	noAnswer bool
	pinned   bool
	// tier is the tier of the selection; ordinaryAnswers: the ordinary servers answer again while the servers for
	// whitelists go first (crownauto.EventTierAnswers), since the selection last moved to a server for whitelists and
	// since they last went silent (crownauto.EventTierSilent).
	tier            int
	ordinaryAnswers bool
}

// status is the state the rules of regime read for the selector tag: the ordinary servers that answer again count as
// the way back to an ordinary server, which they replace (the selection itself stays on the servers for whitelists
// while the whitelist rules run).
func (st *selectorState) status(tag string) regime.SelectorStatus {
	if st == nil || !st.heard {
		return regime.SelectorStatus{Phase: regime.SelectorIdle, SelectedPriority: -1}
	}
	status := regime.SelectorStatus{
		Phase: regime.SelectorRunning, CorePhase: "ready", RoundsCompleted: 1, MembersProbed: 1, MembersAlive: 1,
		SelectedPriority: st.tier, SelectorTag: tag,
	}
	if st.noAnswer {
		status.MembersAlive = 0
	}
	if st.pinned {
		status.Pinned = "pinned"
	}
	if st.ordinaryAnswers {
		status.SelectedPriority = 0
	}
	return status
}

// listenSelectors hears the events of the auto-selectors of r until the core detaches.
func (w *Watcher) listenSelectors(r *Running) (stop func()) {
	return r.Core.Listen(func(ev crownauto.Event) { w.onSelectorEvent(r, ev) })
}

// onSelectorEvent takes an event of a managed auto-selector of the running core r and checks the network when
// regime.HintDecide finds a check due. On the desktop every network may be mobile and the screen is always on.
func (w *Watcher) onSelectorEvent(r *Running, ev crownauto.Event) {
	w.access.Lock()
	defer w.access.Unlock()
	if w.core != r || ev.Policy == "" || (ev.Policy != r.AutoTag && ev.Policy != r.AutoWhitelistTag) {
		return
	}
	st := w.selectors[ev.Policy]
	if st == nil {
		st = &selectorState{tier: -1}
		w.selectors[ev.Policy] = st
	}
	pinChanged := st.pinned != ev.Pinned
	st.pinned = ev.Pinned
	switch ev.Kind {
	case crownauto.EventNoAnswer:
		st.heard, st.noAnswer, st.ordinaryAnswers = true, true, false
	case crownauto.EventAnswersAgain:
		st.noAnswer = false
	case crownauto.EventSelected:
		st.heard, st.noAnswer, st.tier = true, false, ev.Tier
		if ev.Tier > 0 {
			st.ordinaryAnswers = false
		}
	case crownauto.EventChecked:
		if ev.Selected && ev.OK && (!st.heard || st.tier != ev.Tier) {
			st.heard, st.tier = true, ev.Tier
		} else if !pinChanged {
			return
		}
	case crownauto.EventTierAnswers:
		if ev.Tier == 0 {
			st.heard, st.ordinaryAnswers = true, true
		} else if !pinChanged {
			return
		}
	case crownauto.EventTierSilent:
		if ev.Tier == 0 && st.ordinaryAnswers {
			st.ordinaryAnswers = false
		} else if !pinChanged {
			return
		}
	default:
		if !pinChanged {
			return
		}
	}
	if s := w.session; s != nil {
		w.hintLocked(s)
	}
}

// hintLocked decides the hint of the state heard so far and starts its check. A hint that only time holds back (the
// interval since the last check, a check in flight) is decided again then.
func (w *Watcher) hintLocked(s *session) {
	if s.hintTimer != nil {
		s.hintTimer.Stop()
		s.hintTimer = nil
	}
	if w.session != s || s.network == 0 || w.core == nil {
		return
	}
	h, running := s.network, w.core
	status := w.managedStatusLocked(running)
	signal := regime.HintSignal(status)
	now := w.monoMs()
	if signal == regime.HintWhitelistTier || signal == regime.HintOrdinaryTier {
		seen := regime.TierSeen[netwatch.Handle]{Network: h, SelectorTag: status.SelectorTag, Reason: signal}
		if regime.HintReturned(s.lastTier, seen) {
			s.returned, s.returnedNetwork = &now, h
		}
		if regime.HintTierChanged(s.lastTier, seen) {
			s.hintsInRow = 0
		}
		s.lastTier = &seen
	}
	if signal == "" {
		return
	}
	var known *regime.Regime
	if s.lastResult != nil && s.lastResult.Network == h {
		known = s.lastResult.Regime
	}
	if regime.HintAnswered(signal, known) {
		return
	}
	var returned *int64
	if s.returnedNetwork == h {
		returned = s.returned
	}
	inThisNetwork := w.record != nil && w.record.Network == h && w.record.Regime != nil
	in := regime.HintInput{
		Status:             status,
		AutoTag:            running.AutoTag,
		AutoWhitelistTag:   running.AutoWhitelistTag,
		Mode:               w.mode,
		HasNetwork:         true,
		Cellular:           true,
		ScreenOn:           true,
		WhitelistsDetected: inThisNetwork && *w.record.Regime == regime.Whitelist,
		CheckRunning:       s.check != nil && s.check.running,
		NowMs:              now,
		LastCheckMs:        s.lastCheckMs,
		HintsInRow:         s.hintsInRow,
		NormalDetected:     inThisNetwork && *w.record.Regime == regime.Normal,
		ReturnedMs:         returned,
	}
	reason := regime.HintDecide(in)
	if reason == "" {
		w.hintLaterLocked(s, in)
		return
	}
	s.hintsInRow++
	w.startLocked(s, h, fmt.Sprintf("hint %d/%d in this network: %s, tier %d",
		s.hintsInRow, regime.HintMaxInRow, reason, status.SelectedPriority), false)
}

// hintLaterLocked decides the hint of in again once time may have changed the answer: the end of the interval since
// the last check, or a check in flight that is over.
func (w *Watcher) hintLaterLocked(s *session, in regime.HintInput) {
	var wait time.Duration
	switch {
	case in.CheckRunning:
		wait = hintRecheck
	case in.LastCheckMs != nil:
		for _, interval := range []int64{regime.HintMinIntervalAfterNormalMs, regime.HintMinIntervalMs} {
			if left := *in.LastCheckMs + interval - in.NowMs; left > 0 {
				wait = ms(left)
				break
			}
		}
	}
	if wait <= 0 {
		return
	}
	s.hintTimer = time.AfterFunc(wait, func() {
		w.access.Lock()
		defer w.access.Unlock()
		if w.session == s {
			w.hintLocked(s)
		}
	})
}

// hintAfterCheckLocked decides the hint of the state heard so far again once the shortest interval after a check is
// over: a signal that stands (nobody answers) asks again with no new event.
func (w *Watcher) hintAfterCheckLocked(s *session) {
	if s.hintTimer != nil {
		s.hintTimer.Stop()
		s.hintTimer = nil
	}
	if len(w.selectors) == 0 {
		return
	}
	s.hintTimer = time.AfterFunc(ms(regime.HintMinIntervalAfterNormalMs), func() {
		w.access.Lock()
		defer w.access.Unlock()
		if w.session == s {
			w.hintLocked(s)
		}
	})
}

// managedStatusLocked is the state of the managed auto-selector the core runs, «Авто» first; a core without one, or
// one not heard from yet, gives an idle state, which hints nothing.
func (w *Watcher) managedStatusLocked(r *Running) regime.SelectorStatus {
	for _, tag := range []string{r.AutoTag, r.AutoWhitelistTag} {
		if st := w.selectors[tag]; tag != "" && st != nil {
			return st.status(tag)
		}
	}
	return regime.SelectorStatus{Phase: regime.SelectorIdle, SelectedPriority: -1}
}
