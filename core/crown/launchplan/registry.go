package launchplan

import "strings"

// Saved says how a record kept from Qt may run (column «Сохранённый» of the matrix).
type Saved int

const (
	// SavedRuns: the record runs with its own fields once the whole chain is checked.
	SavedRuns Saved = iota
	// SavedLocal: a local group or chain; it runs only with every ID it links to.
	SavedLocal
	// SavedDependency: only as an explicit part of a supported route, never as the selected server (direct).
	SavedDependency
	// SavedKeep: the record is kept as it is and does not run (custom, extracore).
	SavedKeep
)

// Export says what can leave the device (column «Экспорт»).
type Export int

const (
	// ExportArchive: only inside a local copy.
	ExportArchive Export = iota
	// ExportLink: a share link and QR as well, when the record has no local bindings.
	ExportLink
)

// Launch says what the Go generator does with the type today.
type Launch int

const (
	// LaunchPending: the matrix allows the type, its generator is not ported yet. Refused with CodeNotPorted.
	LaunchPending Launch = iota
	// LaunchGo: this package builds a plan for it.
	LaunchGo
	// LaunchRefused: the matrix never lets it run here. Refused with CodeRefused.
	LaunchRefused
	// LaunchChecked: this package builds a plan that passes CheckConfig (Checked), but the launch and the transfer
	// of records are not approved yet: CanLaunch still refuses it with CodeNotPorted, and so does Plan.
	LaunchChecked
)

// Type is one row of the matrix (docs/design/migration/scope-protocols.md), keyed by the Qt ID.
type Type struct {
	// ID is the Qt ID (src/configs/common/Protocols.cpp).
	ID string
	// Schemes are the link schemes that import as this type, without "://".
	Schemes []string
	// SingBox and Clash are the outbound types of a typed entry that import as this type.
	SingBox []string
	Clash   []string
	// Import: the type can be added as a working profile.
	Import bool
	Saved  Saved
	// Subscription: a subscription may create and refresh records of this type.
	Subscription bool
	// Rename: the only edit allowed is the name; groups take the selection and the experience instead.
	Rename bool
	Export Export
	Launch Launch
	// Refusal is the reason for LaunchRefused, for the log.
	Refusal string
}

// The rows in the order of the Qt registry.
var registry = []Type{
	{ID: "autoselector", Saved: SavedLocal, Subscription: true, Export: ExportArchive},
	{ID: "socks", Schemes: []string{"socks5", "socks4", "socks4a", "socks"}, SingBox: []string{"socks"}, Clash: []string{"socks5"}, Import: true, Subscription: true, Rename: true, Export: ExportLink, Launch: LaunchGo},
	{ID: "http", Schemes: []string{"http", "https"}, SingBox: []string{"http"}, Clash: []string{"http"}, Import: true, Subscription: true, Rename: true, Export: ExportLink, Launch: LaunchGo},
	{ID: "shadowsocks", Schemes: []string{"ss"}, SingBox: []string{"shadowsocks"}, Clash: []string{"ss"}, Import: true, Subscription: true, Rename: true, Export: ExportLink, Launch: LaunchGo},
	{ID: "trojan", Schemes: []string{"trojan"}, SingBox: []string{"trojan"}, Clash: []string{"trojan"}, Import: true, Subscription: true, Rename: true, Export: ExportLink, Launch: LaunchGo},
	{ID: "vmess", Schemes: []string{"vmess"}, SingBox: []string{"vmess"}, Clash: []string{"vmess"}, Import: true, Subscription: true, Rename: true, Export: ExportLink, Launch: LaunchGo},
	{ID: "vless", Schemes: []string{"vless"}, SingBox: []string{"vless"}, Clash: []string{"vless"}, Import: true, Subscription: true, Rename: true, Export: ExportLink, Launch: LaunchGo},
	// vless:// and Clash vless become xrayvless by the engine choice, never by a lookup: see SchemeType.
	{ID: "xrayvless", Import: true, Subscription: true, Rename: true, Export: ExportLink},
	{ID: "hysteria", Schemes: []string{"hysteria", "hysteria2", "hy2", "hysteria2+realm", "hy2+realm", "hysteria2+realm+http", "hy2+realm+http"}, SingBox: []string{"hysteria", "hysteria2"}, Clash: []string{"hysteria", "hysteria2"}, Import: true, Subscription: true, Rename: true, Export: ExportLink, Launch: LaunchGo},
	{ID: "tuic", Schemes: []string{"tuic"}, SingBox: []string{"tuic"}, Clash: []string{"tuic"}, Import: true, Subscription: true, Rename: true, Export: ExportLink, Launch: LaunchGo},
	{ID: "naive", Schemes: []string{"naive+https", "naive+quic"}, SingBox: []string{"naive"}, Import: true, Subscription: true, Rename: true, Export: ExportLink},
	{ID: "trusttunnel", Schemes: []string{"tt"}, SingBox: []string{"trusttunnel"}, Clash: []string{"trusttunnel"}, Import: true, Subscription: true, Rename: true, Export: ExportLink},
	{ID: "anytls", Schemes: []string{"anytls"}, SingBox: []string{"anytls"}, Clash: []string{"anytls"}, Import: true, Subscription: true, Rename: true, Export: ExportLink, Launch: LaunchChecked},
	{ID: "mieru", Schemes: []string{"mierus", "mieru"}, SingBox: []string{"mieru"}, Clash: []string{"mieru"}, Import: true, Subscription: true, Rename: true, Export: ExportLink},
	{ID: "snell", Schemes: []string{"snell"}, SingBox: []string{"snell"}, Clash: []string{"snell"}, Import: true, Subscription: true, Rename: true, Export: ExportLink},
	{ID: "shadowtls", Schemes: []string{"shadowtls"}, SingBox: []string{"shadowtls"}, Import: true, Subscription: true, Rename: true, Export: ExportLink},
	{ID: "wireguard", Schemes: []string{"awg", "amneziawg", "wg", "wireguard"}, SingBox: []string{"wireguard", "awg"}, Clash: []string{"wireguard"}, Import: true, Subscription: true, Rename: true, Export: ExportLink, Launch: LaunchChecked},
	{ID: "masque", SingBox: []string{"masque"}, Clash: []string{"masque"}, Import: true, Subscription: true, Rename: true, Export: ExportArchive},
	// Parser::link sends the general masque:// to masque-client.
	{ID: "masque-client", Schemes: []string{"masque"}, SingBox: []string{"masque-client"}, Import: true, Subscription: true, Rename: true, Export: ExportLink},
	{ID: "openvpn", SingBox: []string{"openvpn-client"}, Clash: []string{"openvpn"}, Import: true, Subscription: true, Rename: true, Export: ExportArchive},
	{ID: "openconnect", SingBox: []string{"openconnect"}, Import: true, Subscription: true, Rename: true, Export: ExportArchive},
	{ID: "ikev2", SingBox: []string{"ikev2-client"}, Import: true, Subscription: true, Rename: true, Export: ExportArchive},
	{ID: "tailscale", SingBox: []string{"tailscale"}, Clash: []string{"tailscale"}, Import: true, Subscription: true, Rename: true, Export: ExportArchive},
	{ID: "ssh", Schemes: []string{"ssh"}, SingBox: []string{"ssh"}, Clash: []string{"ssh"}, Import: true, Subscription: true, Rename: true, Export: ExportLink, Launch: LaunchChecked},
	// dnst:// with the MasterDNS transport is masterdns: the transport decides, not the scheme.
	{ID: "dnstt", Schemes: []string{"dnst", "slipnet", "slipnet-enc", "slipnet-bundle-enc"}, SingBox: []string{"dnstt"}, Import: true, Subscription: true, Rename: true, Export: ExportLink},
	{ID: "masterdns", Schemes: []string{"masterdns", "stormdns"}, SingBox: []string{"masterdns"}, Import: true, Subscription: true, Rename: true, Export: ExportLink},
	{ID: "direct", Saved: SavedDependency, Export: ExportArchive, Launch: LaunchRefused,
		Refusal: "a direct profile alone sends traffic around the VPN"},
	{ID: "custom", Saved: SavedKeep, Export: ExportArchive, Launch: LaunchRefused,
		Refusal: "an arbitrary full configuration cannot run in this version"},
	{ID: "extracore", Saved: SavedKeep, Export: ExportArchive, Launch: LaunchRefused,
		Refusal: "the profile needs an external program, which Crown does not start"},
	{ID: "chain", Saved: SavedLocal, Export: ExportArchive, Launch: LaunchChecked},
}

// Aliases inside the registry: the protocol version or the client variant stays in the record, the type is one.
var aliases = map[string]string{
	"hysteria2":      "hysteria",
	"openvpn-client": "openvpn",
	"ikev2-client":   "ikev2",
}

// Schemes that the target build refuses although Qt reads them (warp:// may need a registration).
var refusedSchemes = map[string]string{
	"warp": "the link needs a WARP registration; ask the provider for a complete profile",
}

// Types returns the rows of the matrix, in the order of the Qt registry. The slice is a copy.
func Types() []Type {
	out := make([]Type, len(registry))
	copy(out, registry)
	return out
}

// Canonical returns the registry ID for a Qt ID or one of its aliases; ok is false for an unknown ID.
func Canonical(id string) (string, bool) {
	if target, isAlias := aliases[id]; isAlias {
		id = target
	}
	_, ok := lookup(id)
	return id, ok
}

// Lookup returns the row of a Qt ID or of one of its aliases.
func Lookup(id string) (Type, bool) {
	canonical, ok := Canonical(id)
	if !ok {
		return Type{}, false
	}
	return lookup(canonical)
}

func lookup(id string) (Type, bool) {
	for _, row := range registry {
		if row.ID == id {
			return row, true
		}
	}
	return Type{}, false
}

// SchemeType returns the type a link scheme imports as. Schemes are case-insensitive. A refused scheme (warp) and an
// unknown one return an Error. vless gives vless and dnst gives dnstt: the engine choice and the transport refine them
// after the link is parsed.
func SchemeType(scheme string) (Type, error) {
	scheme = strings.ToLower(strings.TrimSpace(scheme))
	if reason, refused := refusedSchemes[scheme]; refused {
		return Type{}, refuse(CodeRefused, "scheme", "%s", reason)
	}
	for _, row := range registry {
		for _, s := range row.Schemes {
			if s == scheme {
				return row, nil
			}
		}
	}
	return Type{}, refuse(CodeUnknownType, "scheme", "no type imports %q links", scheme)
}

// CanLaunch says whether this package builds a plan for the type. It never returns another type in its place.
func CanLaunch(id string) error {
	row, ok := Lookup(id)
	if !ok {
		return refuse(CodeUnknownType, "type", "unknown type %q", id)
	}
	switch row.Launch {
	case LaunchGo:
		return nil
	case LaunchRefused:
		return refuse(CodeRefused, "type", "%s: %s", row.ID, row.Refusal)
	default:
		return refuse(CodeNotPorted, "type", "%s is not built by the Go generator yet", row.ID)
	}
}

// CanCheck says whether this package builds a checked plan for the type (Checked): CanLaunch, and the types whose
// generator is ported while their launch is not approved yet (LaunchChecked).
func CanCheck(id string) error {
	if row, ok := Lookup(id); ok && row.Launch == LaunchChecked {
		return nil
	}
	return CanLaunch(id)
}
