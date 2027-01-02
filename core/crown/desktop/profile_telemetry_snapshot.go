package desktop

import (
	"slices"

	"ThroneCore/crown/desktop/connection"
	"ThroneCore/crown/desktop/routing"
	"ThroneCore/crown/desktop/telemetryclient"
)

// Verify the private library, committed roster and absence of in-flight
// edits before either sampling settings or resolving a checked selection.
func (w *profileWindow) settledStand() bool {
	if w == nil || !w.source.supportsSelectors() || w.source.DB == nil || w.peer != nil || w.telemetry == nil {
		return false
	}
	l, s := w.source.library, w.stand
	if l.options.allowPlan == nil || l.options.AllowURL == nil || l.peer != nil || l.identity != nil ||
		s == nil || !s.registered || s.group <= 0 || s.pipe == nil || s.pipe.ctx == nil || s.pipe.ctx.Err() != nil {
		return false
	}
	p := w.preferences
	if p.written != nil || p.current != p.desired || p.saveFailed || p.reschedule || !p.current.valid() ||
		w.choiceDone != nil || w.importDone != nil || w.batch.confirmed != nil || w.repaired != nil ||
		w.routeJob != nil || w.protectionPending || w.restoring || w.restoreRequired() ||
		w.startupDone != nil || w.startupPending || w.appUpdates.saved != nil || w.hotkeys.done != nil {
		return false
	}

	// standSubscriptions binds the exact URL to s.group. The committed
	// roster independently checks the URL projection, policy and archive bit.
	r := w.batch.roster
	if w.list.generation <= 0 || r == nil || r.eligibility == nil || !r.eligibility.eligible ||
		r.eligibility.providers <= 0 || r.eligibility.revision != w.list.generation ||
		w.browser.unavailable || w.browser.disabled == nil || w.browser.disabled[s.group] ||
		!slices.Contains(r.ids, s.group) || !slices.ContainsFunc(w.browser.items, func(item sourceSummary) bool {
		return item.group == s.group && item.host == "127.0.0.1"
	}) {
		return false
	}

	v, routes := w.list.view, w.list.routes
	if w.list.port == 0 || routes == nil || !routes.vm || !routes.plain() || routes.group || routes.dns ||
		routes.saved != nil || v.State.Mode != routing.ModeCustom || v.Mode != routing.ModeCustom ||
		w.list.learning || w.list.kept != nil || w.appUpdates.checker != nil || w.appUpdates.view.Supported {
		return false
	}
	return true
}

// standSnapshot runs on the window owner. RecordSettings still owns consent,
// cancellation and delivery. Nothing in this value aliases a live UI model.
func (w *profileWindow) standSnapshot() (telemetryclient.Settings, bool) {
	var zero telemetryclient.Settings
	if !w.settledStand() {
		return zero, false
	}
	p, s, v := w.preferences, w.stand, w.list.view
	method := connection.ModeProxyOnly
	if w.list.system {
		method = connection.ModeSystemProxy
	}
	out := telemetryclient.Settings{
		Throne: map[string]any{
			"language":           p.current.Language,
			"inbound_socks_port": int(w.list.port),
		},
		Crown: map[string]any{
			"theme":             p.current.Theme,
			"advanced_mode":     false,
			"connection_method": string(method),
			"traffic_mode":      string(v.State.Mode),
			// The isolated Simple owner cannot schedule updates or learn
			// routes. Override the Qt snapshot's enabled-by-default flags.
			"auto_learning":        false,
			"update_check_auto":    false,
			"update_wifi_download": false,
		},
		// The Simple roster proves membership, not Qt's other group flags.
		Groups: []telemetryclient.Group{{URL: standSubscription, IdentityOnly: true}},
	}
	if p.current.RefreshHours > 0 {
		out.Throne["sub_auto_update"] = p.current.RefreshHours * 60
	}
	if protection := w.list.protection; protection != (protectionSettings{}) {
		if !protection.valid() || protection.custom() {
			return zero, false
		}
		out.Throne["vpn_mtu"] = int(protection.MTU)
		out.Throne["vpn_ipv6"] = protection.IPv6
		out.Throne["vpn_strict_route"] = protection.StrictRoute
		out.Throne["kill_switch"] = protection.KillSwitch
		out.Throne["dns_disable_cache"] = !protection.DNSCache
	}

	choice := v.Selection.Stored
	if v.Selection.Lost != "" || choice != v.Selection.Effective {
		return zero, false
	}
	switch choice.Kind {
	case routing.ChoiceAuto:
		if choice != routing.AutoChoice() || v.State.Choice != "" && v.State.Choice != choice.Encode() {
			return zero, false
		}
		out.Auto = true
	case routing.ChoiceServer:
		if choice.Server <= 0 || choice != routing.ServerChoice(choice.Server) || v.State.Choice != choice.Encode() ||
			!slices.ContainsFunc(v.Servers.Subscriptions, func(server routing.Server) bool {
				return server.ID == choice.Server && server.Group == s.group && server.Key != "" && server.Reason == ""
			}) {
			return zero, false
		}
		out.Selected, out.SelectedURL = true, standSubscription
	default:
		return zero, false
	}
	return out, true
}
