package regime

// The user still runs a configuration made for whitelists in a network without them (traffic-modes «Подсказка вне
// зоны белых списков»): the mode «Белые списки», or a server for whitelists chosen by hand. «Авто» follows the network
// by itself, so its managed selectors never count. Ports S/regime/WhitelistZone.kt.

// ZoneUse is what makes the configuration one for whitelists; the hint's text names it. "" is none.
type ZoneUse string

const (
	// ZoneMode: the traffic mode «Белые списки» (whatever server runs).
	ZoneMode ZoneUse = "mode"
	// ZoneServer: a plain server for whitelists chosen by hand, in any other mode.
	ZoneServer ZoneUse = "server"
)

// WhitelistZoneUse says what of the configuration is for whitelists: mode is the stored traffic mode (nil = never
// chosen), whitelistServer whether the selected profile is a plain server for whitelists (not an auto-selector).
func WhitelistZoneUse(mode *Mode, whitelistServer bool) ZoneUse {
	switch {
	case mode != nil && *mode == ModeWhitelist:
		return ZoneMode
	case whitelistServer:
		return ZoneServer
	default:
		return ""
	}
}

// WhitelistZoneWarns reports whether to warn: use is set, and the latest check of the physical network the device is
// in now (currentNetwork, nil = none) found no whitelists. A result of another network, a network not checked yet, or
// one without internet never warns.
func WhitelistZoneWarns[N comparable](use ZoneUse, record *Record[N], currentNetwork *N) bool {
	return use != "" && currentNetwork != nil && record != nil && record.Network == *currentNetwork &&
		record.Regime != nil && *record.Regime == Normal
}
