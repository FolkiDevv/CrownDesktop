package subscription

import (
	"net"
	"strconv"
	"strings"
)

// Server is one Shadowsocks server of a subscription: what the first path (#300) needs to build a config and to keep
// the choice. It goes to disk as JSON as it is; Password is a secret, so String leaves it out.
type Server struct {
	Host     string `json:"host"`
	Port     uint16 `json:"port"`
	Method   string `json:"method"`
	Password string `json:"password"`
	Name     string `json:"name"`
	// Group is the subscription's name: its Profile-Title, or its host when it sends none.
	Group string `json:"group"`
}

// String is safe for logs: no password.
func (s Server) String() string {
	return "shadowsocks " + strconv.Quote(s.Name) + " " + s.Address() + " " + s.Method
}

// Address is host:port, with brackets around an IPv6 address.
func (s Server) Address() string {
	return net.JoinHostPort(s.Host, strconv.Itoa(int(s.Port)))
}

// shadowsocksMethods are the ciphers sing-box runs for a Shadowsocks outbound that Crown accepts: AEAD and 2022.
// Stream ciphers and "none" are refused: no integrity, or no encryption at all.
var shadowsocksMethods = map[string]bool{
	"aes-128-gcm":                   true,
	"aes-192-gcm":                   true,
	"aes-256-gcm":                   true,
	"chacha20-ietf-poly1305":        true,
	"xchacha20-ietf-poly1305":       true,
	"2022-blake3-aes-128-gcm":       true,
	"2022-blake3-aes-256-gcm":       true,
	"2022-blake3-chacha20-poly1305": true,
}

// SupportedMethod says whether Crown takes a Shadowsocks cipher.
func SupportedMethod(method string) bool { return shadowsocksMethods[strings.ToLower(method)] }

// IsPlaceholder says whether a server is one of a panel's placeholders: an address that goes nowhere, which panels send
// to show a message as a server name (expired, device limit). Same rule as Crown::Subscriptions::Notices::IsPlaceholder:
// localhost, an unspecified or loopback address, or port 0 or 1.
func IsPlaceholder(host string, port int) bool {
	address := strings.ToLower(strings.TrimSpace(host))
	address = strings.TrimSuffix(strings.TrimPrefix(address, "["), "]")
	if address == "" {
		return false
	}
	if address == "localhost" || strings.HasSuffix(address, ".localhost") {
		return true
	}
	if ip := net.ParseIP(address); ip != nil && (ip.IsUnspecified() || ip.IsLoopback()) {
		return true
	}
	return port >= 0 && port <= 1
}

// documentation networks (RFC 5737, RFC 3849) are never routed: a server there can never work.
var documentation = func() []*net.IPNet {
	var out []*net.IPNet
	for _, cidr := range []string{"192.0.2.0/24", "198.51.100.0/24", "203.0.113.0/24", "2001:db8::/32"} {
		_, n, _ := net.ParseCIDR(cidr)
		out = append(out, n)
	}
	return out
}()

// unroutable says whether host is an address of a documentation network.
func unroutable(host string) bool {
	ip := net.ParseIP(strings.TrimSuffix(strings.TrimPrefix(host, "["), "]"))
	if ip == nil {
		return false
	}
	for _, n := range documentation {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}
