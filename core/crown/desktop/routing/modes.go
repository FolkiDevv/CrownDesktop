package routing

import "errors"

// Mode is «Режим трафика».
type Mode string

const (
	// ModeAuto is «Авто»: «Умный» in an ordinary network, the whitelist rules where the core finds whitelists. It runs
	// on the routing of «Умный», so «Авто» ↔ «Умный» switches in the core without a restart.
	ModeAuto Mode = "auto"
	// ModeSmart is «Умный».
	ModeSmart Mode = "smart"
	// ModeWhitelist is «Белые списки».
	ModeWhitelist Mode = "whitelist"
	// ModeCustom is «Свои правила» of the classic interface: a routing the user set up, kept as it is.
	ModeCustom Mode = "custom"
)

// Selectable reports whether the user can choose the mode («Свои правила» is only found, never chosen).
func (m Mode) Selectable() bool { return m == ModeAuto || m == ModeSmart || m == ModeWhitelist }

// Route is a routing profile as the mode logic sees it.
type Route struct {
	ID int64
	// OwnDNS: the profile carries its own DNS (customDns), which replaces the global DNS settings.
	OwnDNS bool
}

// RouteState is where the routing in effect comes from (scope-settings.md): the routing of the chosen server's group
// when it has its own, else the global one.
type RouteState struct {
	GlobalRoute int64
	// GroupRoute is the own routing of the group of the server Crown would run, 0 for none.
	GroupRoute Route
	SmartRoute int64
	// WhitelistRoute is the managed routing of «Белые списки», 0 while missing.
	WhitelistRoute int64
}

// Effective is the routing profile in effect.
func (s RouteState) Effective() int64 {
	if s.GroupRoute.ID > 0 {
		return s.GroupRoute.ID
	}
	return s.GlobalRoute
}

// CurrentMode is TrafficModes::Resolve: the routing in effect against the managed ones; stored is the mode last
// chosen («Авто» runs on the routing of «Умный»).
func CurrentMode(s RouteState, stored Mode) Mode {
	effective := s.Effective()
	switch {
	case effective > 0 && effective == s.SmartRoute:
		if stored == ModeAuto {
			return ModeAuto
		}
		return ModeSmart
	case effective > 0 && effective == s.WhitelistRoute:
		return ModeWhitelist
	}
	return ModeCustom
}

// FirstMode is the mode of a first start: «Авто» on a clean profile (untouched: Throne's one default routing, no
// group with its own), «Свои правила» when the classic interface set routing up before.
func FirstMode(untouched bool) Mode {
	if untouched {
		return ModeAuto
	}
	return ModeCustom
}

// ErrNeedsConfirmation: the mode would replace the own routing of the server's group (and its own DNS). The user sees
// what changes and confirms first (scope-settings.md); without confirmation nothing changes.
var ErrNeedsConfirmation = errors.New("routing: the group's own routing would be replaced")

// ErrNotSelectable: «Свои правила» or an unknown mode.
var ErrNotSelectable = errors.New("routing: the mode cannot be chosen")

// ModeChange is what selecting a mode does.
type ModeChange struct {
	Mode Mode
	// Route is the managed routing to put in effect.
	Route int64
	// DropGroupRoute: the group's own routing gives way (confirmed by the user).
	DropGroupRoute bool
	// DNSChanges: the routing given way to had its own DNS.
	DNSChanges bool
	// Reconnect: a running VPN reconnects; «Авто» ↔ «Умный» does not, the core switches its clash mode.
	Reconnect bool
}

// PlanMode is TrafficModes::select without its side effects. smartRoute and whitelistRoute are the ensured managed
// routes; connected says a VPN runs; confirmed is the user's answer to ErrNeedsConfirmation.
func PlanMode(s RouteState, stored, next Mode, connected, confirmed bool) (ModeChange, error) {
	if !next.Selectable() {
		return ModeChange{}, ErrNotSelectable
	}
	route := s.SmartRoute
	if next == ModeWhitelist {
		route = s.WhitelistRoute
	}
	c := ModeChange{Mode: next, Route: route}
	if s.GroupRoute.ID > 0 && s.GroupRoute.ID != route {
		if !confirmed {
			return ModeChange{}, ErrNeedsConfirmation
		}
		c.DropGroupRoute, c.DNSChanges = true, s.GroupRoute.OwnDNS
	}
	current := CurrentMode(s, stored)
	sameRoute := s.Effective() == route && !c.DropGroupRoute
	sharedSmart := (current == ModeAuto || current == ModeSmart) && (next == ModeAuto || next == ModeSmart)
	c.Reconnect = connected && !(sameRoute && (current == next || sharedSmart))
	return c, nil
}

// OverridesApply reports whether «Свои правила» and «Сервисы маршрутизации» shape the routing: never in «Белые
// списки», and not while «Авто» runs the whitelist rules in a network with whitelists.
func OverridesApply(mode Mode, whitelistNetwork bool) bool {
	switch mode {
	case ModeSmart:
		return true
	case ModeAuto:
		return !whitelistNetwork
	}
	return false
}
