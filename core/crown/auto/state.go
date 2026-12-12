package auto

import (
	"time"

	"ThroneCore/crown/netwatch"
	"ThroneCore/crown/regime"
)

// State is a snapshot of the watcher for the client.
type State struct {
	// Session: a session runs (from «Подключение» to the disconnect).
	Session bool
	// Network is the physical network the session sees, 0 for none; Cellular is netwatch's word on it, for the
	// journal only.
	Network  netwatch.Handle
	Cellular bool
	// Verdict is what this session's checks last found in Network: Normal or Whitelist (taken), or NoInternet (never
	// taken); nil when nothing yet. VerdictAt is when that check found it.
	Verdict   *regime.Regime
	VerdictAt time.Time
	// Held: the rules in force are held over a network change.
	Held bool
	// WhitelistRules: the running core routes by the whitelist rules now.
	WhitelistRules bool
	// WhitelistSelector is the running core's copy of «Авто» that the whitelist rules route through, "" for none
	// (Running.WhitelistSelector).
	WhitelistSelector string
	// WantedMode is the clash mode the state asks for (see Watcher.WantedMode).
	WantedMode string
	// Checking: a check runs now. LastCheckAt and LastCheckReason are of the last check started in this session.
	Checking        bool
	LastCheckAt     time.Time
	LastCheckReason string
	// NetworkSince is when the session saw Network arrive (see Watcher.NetworkSince).
	NetworkSince time.Time
	// ZoneUse is what of the configuration is for whitelists, "" when nothing. Warn: the client shows the hint outside
	// the whitelist zone — a configuration for whitelists in a network the last check found without them, with a core
	// running (no warning while connecting, nor for a start that fails).
	ZoneUse regime.ZoneUse
	Warn    bool
	// NetworkUnusable: no internet was found in Network a short while ago, so a rebuild of an exhausted
	// auto-selector cannot help (regime.NetworkUnusable).
	NetworkUnusable bool
	// ConfigVersion is the version of the configuration of the checks in effect.
	ConfigVersion int
}

// State returns a snapshot of the watcher.
func (w *Watcher) State() State {
	version := w.config().Version
	w.access.Lock()
	defer w.access.Unlock()
	state := State{
		WhitelistRules: w.whitelistRules,
		WantedMode:     w.wantedLocked(),
		ZoneUse:        w.zoneUseLocked(),
		ConfigVersion:  version,
	}
	if w.core != nil {
		state.WhitelistSelector = w.core.WhitelistSelector
	}
	s := w.session
	if s == nil {
		return state
	}
	state.Session = true
	state.Network = s.network
	state.Held = s.held != nil
	state.Checking = s.check != nil && s.check.running
	state.LastCheckAt, state.LastCheckReason = s.lastCheckAt, s.lastCheckReason
	if s.network == 0 {
		return state
	}
	state.Cellular = w.network.Cellular(s.network)
	state.NetworkSince = s.since
	if s.lastResult != nil && s.lastResult.Network == s.network {
		state.Verdict, state.VerdictAt = s.lastResult.Regime, s.lastResultTime
		// Only while the watcher checks: a finding left from before a mode change is never checked again.
		checks := w.mode != nil && *w.mode == regime.ModeAuto || state.ZoneUse != ""
		state.NetworkUnusable = checks && regime.NetworkUnusable(s.lastResult.Regime, w.monoMs()-s.lastResultMs)
	}
	network := s.network
	state.Warn = w.core != nil && regime.WhitelistZoneWarns(state.ZoneUse, w.record, &network)
	return state
}

// NetworkSince is when the session saw the physical network it is in now arrive; zero without a session or a
// network. Server results older than it say nothing about this network (autotune.Params.NetworkSince).
func (w *Watcher) NetworkSince() time.Time {
	w.access.Lock()
	defer w.access.Unlock()
	if w.session == nil || w.session.network == 0 {
		return time.Time{}
	}
	return w.session.since
}
