package launchplan

import (
	"encoding/base64"
	"net/netip"
	"strconv"
	"strings"
)

// WireGuardServer is a WireGuard or AmneziaWG profile (include/configs/outbounds/wireguard.h) with one peer. The
// plan writes it as a sing-box endpoint in userspace: a system interface (system of Qt) is the platform adapter's
// part and is not built. Its row is LaunchChecked: Checked builds it, Plan and CanLaunch do not yet.
type WireGuardServer struct {
	// Host and Port are the peer's address.
	Host string
	Port uint16
	// PrivateKey, PeerPublicKey and PreSharedKey are 32-byte keys in standard base64, as wg(8) writes them.
	PrivateKey    string
	PeerPublicKey string
	PreSharedKey  string
	// Address are the interface's own prefixes, such as "10.0.0.2/32".
	Address []string
	MTU     uint32
	// Reserved are the three reserved bytes some servers (WARP) expect; empty is none.
	Reserved []uint8
	// PersistentKeepalive is the keepalive interval in seconds; 0 is off.
	PersistentKeepalive int
	Workers             int
	// Amnezia turns AmneziaWG obfuscation on; nil is plain WireGuard.
	Amnezia *AmneziaWG
}

// AmneziaWG are the obfuscation values of the AmneziaWG [Interface] section that links and subscriptions carry.
type AmneziaWG struct {
	Jc, Jmin, Jmax int
	S1, S2, S3, S4 int
	// H1 to H4 are header values: a number or a range "a-b".
	H1, H2, H3, H4 string
}

type wireGuardEndpoint struct {
	Type       string            `json:"type"`
	Tag        string            `json:"tag"`
	MTU        uint32            `json:"mtu,omitempty"`
	Address    []string          `json:"address"`
	PrivateKey string            `json:"private_key"`
	Peers      []wireGuardPeer   `json:"peers"`
	Workers    int               `json:"workers,omitempty"`
	AmneziaWG  *amneziaWGOptions `json:"amnezia_wg,omitempty"`
}

type wireGuardPeer struct {
	Address                     string   `json:"address"`
	Port                        uint16   `json:"port"`
	PublicKey                   string   `json:"public_key"`
	PreSharedKey                string   `json:"pre_shared_key,omitempty"`
	AllowedIPs                  []string `json:"allowed_ips"`
	PersistentKeepaliveInterval int      `json:"persistent_keepalive_interval,omitempty"`
	Reserved                    []uint8  `json:"reserved,omitempty"`
}

type amneziaWGOptions struct {
	Jc   int    `json:"jc,omitempty"`
	Jmin int    `json:"jmin,omitempty"`
	Jmax int    `json:"jmax,omitempty"`
	S1   int    `json:"s1,omitempty"`
	S2   int    `json:"s2,omitempty"`
	S3   int    `json:"s3,omitempty"`
	S4   int    `json:"s4,omitempty"`
	H1   string `json:"h1,omitempty"`
	H2   string `json:"h2,omitempty"`
	H3   string `json:"h3,omitempty"`
	H4   string `json:"h4,omitempty"`
}

// TypeID is the registry row of the server.
func (WireGuardServer) TypeID() string { return "wireguard" }

// isEndpoint says whether the server goes to the endpoints of the plan rather than to its outbounds.
func isEndpoint(server Server) bool {
	_, ok := server.(WireGuardServer)
	return ok
}

// build is wireguard::Build with Peer::Build: every route goes through the peer (allowed_ips 0.0.0.0/0, ::/0).
func (s WireGuardServer) build(localPort uint16) (any, error) {
	host, err := checkEndpoint(s.Host, s.Port, localPort)
	if err != nil {
		return nil, err
	}
	if err := checkWireGuardKey("private_key", s.PrivateKey, true); err != nil {
		return nil, err
	}
	if err := checkWireGuardKey("peer.public_key", s.PeerPublicKey, true); err != nil {
		return nil, err
	}
	if err := checkWireGuardKey("peer.pre_shared_key", s.PreSharedKey, false); err != nil {
		return nil, err
	}
	if len(s.Address) == 0 {
		return nil, refuse(CodeOption, "address", "required")
	}
	addresses := make([]string, 0, len(s.Address))
	for i, item := range s.Address {
		prefix, err := netip.ParsePrefix(strings.TrimSpace(item))
		if err != nil {
			return nil, refuse(CodeOption, "address", "item %d is not an address prefix", i+1)
		}
		addresses = append(addresses, prefix.String())
	}
	if s.MTU != 0 && (s.MTU < 576 || s.MTU > 65535) {
		return nil, refuse(CodeOption, "mtu", "outside 576 to 65535")
	}
	if len(s.Reserved) != 0 && len(s.Reserved) != 3 {
		return nil, refuse(CodeOption, "peer.reserved", "three bytes or none")
	}
	if s.PersistentKeepalive < 0 || s.PersistentKeepalive > 65535 {
		return nil, refuse(CodeOption, "peer.persistent_keepalive_interval", "outside 0 to 65535 seconds")
	}
	if s.Workers < 0 {
		return nil, refuse(CodeOption, "workers", "a negative number of workers")
	}
	amnezia, err := s.Amnezia.build()
	if err != nil {
		return nil, err
	}
	return wireGuardEndpoint{Type: "wireguard", Tag: tagProxy, MTU: s.MTU, Address: addresses, PrivateKey: s.PrivateKey,
		Peers: []wireGuardPeer{{Address: host, Port: s.Port, PublicKey: s.PeerPublicKey, PreSharedKey: s.PreSharedKey,
			AllowedIPs: []string{"0.0.0.0/0", "::/0"}, PersistentKeepaliveInterval: s.PersistentKeepalive,
			Reserved: append([]uint8(nil), s.Reserved...)}},
		Workers: s.Workers, AmneziaWG: amnezia}, nil
}

// checkWireGuardKey checks the form of a key only: 32 bytes in standard base64. The key itself is passed on as is.
func checkWireGuardKey(field, key string, required bool) error {
	if key == "" {
		if required {
			return refuse(CodePassword, field, "required")
		}
		return nil
	}
	if decoded, err := base64.StdEncoding.Strict().DecodeString(key); err != nil || len(decoded) != 32 {
		return refuse(CodePassword, field, "not a 32-byte key in base64")
	}
	return nil
}

// build checks the AmneziaWG values; nil stays plain WireGuard. Ranges follow the AmneziaWG documentation: Jc up to
// 128, Jmin not above Jmax, Jmax and the paddings up to 1280 bytes.
func (a *AmneziaWG) build() (*amneziaWGOptions, error) {
	if a == nil {
		return nil, nil
	}
	if a.Jc < 0 || a.Jc > 128 {
		return nil, refuse(CodeOption, "amnezia_wg.jc", "outside 0 to 128")
	}
	sizes := []struct {
		field string
		value int
	}{{"jmin", a.Jmin}, {"jmax", a.Jmax}, {"s1", a.S1}, {"s2", a.S2}, {"s3", a.S3}, {"s4", a.S4}}
	for _, size := range sizes {
		if size.value < 0 || size.value > 1280 {
			return nil, refuse(CodeOption, "amnezia_wg."+size.field, "outside 0 to 1280")
		}
	}
	if a.Jmin > a.Jmax {
		return nil, refuse(CodeConflict, "amnezia_wg.jmin", "above jmax")
	}
	if a.Jc > 0 && a.Jmax == 0 {
		return nil, refuse(CodeConflict, "amnezia_wg.jmax", "junk packets without a size")
	}
	headers := []string{a.H1, a.H2, a.H3, a.H4}
	for i, header := range headers {
		if !amneziaHeader(header) {
			return nil, refuse(CodeOption, "amnezia_wg.h"+strconv.Itoa(i+1), "not a number or a range a-b")
		}
	}
	return &amneziaWGOptions{Jc: a.Jc, Jmin: a.Jmin, Jmax: a.Jmax, S1: a.S1, S2: a.S2, S3: a.S3, S4: a.S4,
		H1: a.H1, H2: a.H2, H3: a.H3, H4: a.H4}, nil
}

// amneziaHeader accepts an empty header, a 32-bit number or a range "a-b" of them with a <= b.
func amneziaHeader(value string) bool {
	if value == "" {
		return true
	}
	from, to, isRange := strings.Cut(value, "-")
	if !isRange {
		to = from
	}
	a, errA := strconv.ParseUint(from, 10, 32)
	b, errB := strconv.ParseUint(to, 10, 32)
	return errA == nil && errB == nil && a <= b
}
