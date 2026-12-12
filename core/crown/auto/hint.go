package auto

import (
	"fmt"

	"ThroneCore/crown/netwatch"
	"ThroneCore/crown/regime"

	"github.com/sagernet/sing-box/protocol/group"
)

// onSelectorPoll reads the running core's managed auto-selector every HintPollInterval and checks the network when
// regime.HintDecide finds a check due. On the desktop every network may be mobile and the screen is always on.
func (w *Watcher) onSelectorPoll(s *session) {
	w.access.Lock()
	if w.session != s || s.network == 0 || w.core == nil {
		w.access.Unlock()
		return
	}
	h, running := s.network, *w.core
	w.access.Unlock()
	raw, status := managedStatus(running.Core.Selectors(), running.AutoTag, running.AutoWhitelistTag)
	signal := regime.HintSignal(status)

	w.access.Lock()
	defer w.access.Unlock()
	if w.session != s || s.network != h {
		return
	}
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
	reason := regime.HintDecide(regime.HintInput{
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
	})
	if reason == "" {
		return
	}
	s.hintsInRow++
	w.startLocked(s, h, fmt.Sprintf("hint %d/%d in this network: %s, %d of %d alive, tier %d",
		s.hintsInRow, regime.HintMaxInRow, reason, raw.MembersAlive, raw.MembersTotal, status.SelectedPriority), false)
}

// managedStatus picks the managed auto-selector the core runs, «Авто» first, and maps its state for the hint; a core
// without one gives an idle state, which hints nothing.
func managedStatus(statuses []group.AutoSelectorStatus, autoTag, autoWhitelistTag string) (group.AutoSelectorStatus, regime.SelectorStatus) {
	for _, tag := range []string{autoTag, autoWhitelistTag} {
		if tag == "" {
			continue
		}
		for _, status := range statuses {
			if status.Tag == tag {
				return status, selectorStatus(status)
			}
		}
	}
	return group.AutoSelectorStatus{}, regime.SelectorStatus{Phase: regime.SelectorIdle, SelectedPriority: -1}
}

// selectorStatus maps the core's state of a selector it runs: the desktop has no client phase of its own (Crown's
// AutoSelectorRuntime measures before the core starts), so a selector in the running core is always running.
func selectorStatus(status group.AutoSelectorStatus) regime.SelectorStatus {
	priority := -1
	for _, member := range status.Members {
		if member.Selected || member.Tag == status.Selected && status.Selected != "" {
			priority = member.Priority
			break
		}
	}
	return regime.SelectorStatus{
		Phase:            regime.SelectorRunning,
		Suspended:        status.Suspended,
		CorePhase:        status.Phase,
		RoundsCompleted:  status.RoundsCompleted,
		MembersProbed:    status.MembersProbed,
		MembersAlive:     status.MembersAlive,
		Pinned:           status.Pinned,
		SelectedPriority: priority,
		SelectorTag:      status.Tag,
	}
}
