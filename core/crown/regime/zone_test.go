package regime

import "testing"

// Ports T/regime/WhitelistZoneTest.kt of FolkiDevv/Crown (traffic-modes «Подсказка вне зоны белых списков»). The
// desktop has no mode «Только выбранные приложения» (TrafficMode.APPS), so that case is left out.

func TestWhitelistModeOrServerIsAConfigurationForWhitelists(t *testing.T) {
	for _, c := range []struct {
		mode   *Mode
		server bool
		want   ZoneUse
	}{
		{whitelist, false, ZoneMode},
		// The mode names it even when a server for whitelists runs in it too.
		{whitelist, true, ZoneMode},
		{smart, true, ZoneServer},
		{auto, true, ZoneServer},
		{nil, true, ZoneServer},
	} {
		if got := WhitelistZoneUse(c.mode, c.server); got != c.want {
			t.Errorf("WhitelistZoneUse(%v, %v) = %q, want %q", deref(c.mode), c.server, got, c.want)
		}
	}
}

// «Авто» follows the network by itself; so does any mode with an ordinary server.
func TestOrdinaryConfigurationIsNot(t *testing.T) {
	for _, mode := range []*Mode{auto, smart, nil} {
		if got := WhitelistZoneUse(mode, false); got != "" {
			t.Errorf("WhitelistZoneUse(%v, false) = %q, want none", deref(mode), got)
		}
	}
}

func record(regime *Regime, network string) *Record[string] {
	return &Record[string]{Regime: regime, Network: network}
}

func assertWarns(t *testing.T, want bool, use ZoneUse, r *Record[string], current *string) {
	t.Helper()
	if got := WhitelistZoneWarns(use, r, current); got != want {
		t.Errorf("WhitelistZoneWarns(%q, %+v, %v) = %v, want %v", use, deref(r), deref(current), got, want)
	}
}

func TestWarnsInANetworkFoundWithoutWhitelists(t *testing.T) {
	assertWarns(t, true, ZoneMode, record(regimePtr(Normal), wifi), netPtr(wifi))
	assertWarns(t, true, ZoneServer, record(regimePtr(Normal), mobile), netPtr(mobile))
}

func TestNoWarningWhereWhitelistsAreOrNothingIsKnown(t *testing.T) {
	// Whitelists found: the configuration is right.
	assertWarns(t, false, ZoneMode, record(regimePtr(Whitelist), mobile), netPtr(mobile))
	// No internet says nothing about whitelists (and is never stored), a network not checked yet neither.
	assertWarns(t, false, ZoneMode, record(regimePtr(NoInternet), mobile), netPtr(mobile))
	assertWarns(t, false, ZoneMode, record(nil, mobile), netPtr(mobile))
	assertWarns(t, false, ZoneMode, nil, netPtr(mobile))
}

// The result of the Wi-Fi network says nothing once the device is in the mobile one (or in none).
func TestResultOfAnotherNetworkDoesNotWarn(t *testing.T) {
	assertWarns(t, false, ZoneMode, record(regimePtr(Normal), wifi), netPtr(mobile))
	assertWarns(t, false, ZoneMode, record(regimePtr(Normal), wifi), nil)
}

func TestNoConfigurationForWhitelistsNoWarning(t *testing.T) {
	assertWarns(t, false, "", record(regimePtr(Normal), wifi), netPtr(wifi))
}
