package launchplan

import (
	"encoding/base64"
	"net/netip"
	"slices"
	"strings"
	"unicode"
)

// ShadowsocksMethods are the methods the Qt profile accepts (include/configs/outbounds/shadowsocks.h), in its order.
var ShadowsocksMethods = []string{
	"2022-blake3-aes-128-gcm", "2022-blake3-aes-256-gcm", "2022-blake3-chacha20-poly1305", "none",
	"aes-128-gcm", "aes-192-gcm", "aes-256-gcm", "chacha20-ietf-poly1305", "xchacha20-ietf-poly1305",
	"aes-128-ctr", "aes-192-ctr", "aes-256-ctr", "aes-128-cfb", "aes-192-cfb", "aes-256-cfb",
	"rc4-md5", "chacha20-ietf", "xchacha20",
}

// maxSecret bounds a password from outside: no method needs more, and a longer one is not a plausible profile.
const maxSecret = 4096

// ShadowsocksServer is a Shadowsocks profile without plugin, UDP over TCP and multiplex: the subset #300 needs.
type ShadowsocksServer struct {
	Host     string
	Port     uint16
	Method   string
	Password string
}

// NormalizeShadowsocksMethod is shadowsocksMethodName of the Qt parser: links and subscriptions often upper-case the
// method, and mihomo drops "-ietf", while the core matches names exactly.
func NormalizeShadowsocksMethod(method string) string {
	name := strings.ToLower(strings.TrimSpace(method))
	switch name {
	case "chacha20-poly1305":
		return "chacha20-ietf-poly1305"
	case "xchacha20-poly1305":
		return "xchacha20-ietf-poly1305"
	}
	return name
}

// checkShadowsocksPassword is Checks::ShadowsocksPassword: 2022 methods take ':'-separated base64 keys of the
// cipher's size (chacha20 one key only), every other method but none needs a password.
func checkShadowsocksPassword(method, password string) error {
	if len(password) > maxSecret {
		return refuse(CodePassword, "password", "longer than %d bytes", maxSecret)
	}
	if method == "none" {
		return nil
	}
	aes128 := method == "2022-blake3-aes-128-gcm"
	chacha := method == "2022-blake3-chacha20-poly1305"
	if !aes128 && !chacha && method != "2022-blake3-aes-256-gcm" {
		if password == "" {
			return refuse(CodePassword, "password", "required")
		}
		return nil
	}
	keys := strings.Split(password, ":")
	if chacha && len(keys) > 1 {
		return refuse(CodePassword, "password", "2022-blake3-chacha20-poly1305 takes a single key")
	}
	size := 32
	if aes128 {
		size = 16
	}
	for i, key := range keys {
		if !isBase64Key(key, size) {
			return refuse(CodePassword, "password", "key %d is not a %d-byte key in padded base64", i+1, size)
		}
	}
	return nil
}

// isBase64Key is Validation::Base64Key with the standard alphabet and padding, and no space anywhere (the core
// decodes the key as written; Go's decoder would skip line breaks).
func isBase64Key(key string, size int) bool {
	if strings.IndexFunc(key, unicode.IsSpace) >= 0 || len(key) != base64.StdEncoding.EncodedLen(size) {
		return false
	}
	decoded, err := base64.StdEncoding.Strict().DecodeString(key)
	return err == nil && len(decoded) == size
}

// checkHost accepts an IP address or a host name. It refuses an unspecified address, which is no server, and text
// that could not be a host name at all.
func checkHost(host string) error {
	if host == "" {
		return refuse(CodeHost, "server", "required")
	}
	if address, err := netip.ParseAddr(host); err == nil {
		if address.IsUnspecified() {
			return refuse(CodeHost, "server", "%s is no server", host)
		}
		if address.Zone() != "" {
			return refuse(CodeHost, "server", "an address with a zone is local to one interface")
		}
		return nil
	}
	name := strings.TrimSuffix(host, ".")
	if name == "" || len(name) > 253 {
		return refuse(CodeHost, "server", "not a host name")
	}
	for label := range strings.SplitSeq(name, ".") {
		if label == "" || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return refuse(CodeHost, "server", "not a host name")
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
				return refuse(CodeHost, "server", "not a host name; give an IDN in its xn-- form")
			}
		}
	}
	return nil
}

// isLocalListener says whether host:port is the plan's own listener on 127.0.0.1.
func isLocalListener(host string, port, localPort uint16) bool {
	if port != localPort {
		return false
	}
	if address, err := netip.ParseAddr(host); err == nil {
		return address.Unmap() == loopbackListener
	}
	return strings.EqualFold(strings.TrimSuffix(host, "."), "localhost")
}

// outbound checks the server and returns its outbound, in the field order of shadowsocks::Build.
func (s ShadowsocksServer) outbound(localPort uint16) (outbound, error) {
	host := strings.TrimSpace(s.Host)
	if err := checkHost(host); err != nil {
		return outbound{}, err
	}
	if s.Port == 0 {
		return outbound{}, refuse(CodePort, "server_port", "required")
	}
	if isLocalListener(host, s.Port, localPort) {
		return outbound{}, refuse(CodeLoop, "server", "the server is the plan's own listener")
	}
	method := NormalizeShadowsocksMethod(s.Method)
	if method == "" {
		return outbound{}, refuse(CodeMethod, "method", "required")
	}
	if !slices.Contains(ShadowsocksMethods, method) {
		return outbound{}, refuse(CodeMethod, "method", "unknown method %q", method)
	}
	if err := checkShadowsocksPassword(method, s.Password); err != nil {
		return outbound{}, err
	}
	return outbound{
		Type:       "shadowsocks",
		Tag:        tagProxy,
		Server:     host,
		ServerPort: s.Port,
		Method:     method,
		Password:   s.Password,
	}, nil
}

// Shadowsocks builds the «Только прокси» plan of one Shadowsocks server: a mixed listener on 127.0.0.1:localPort,
// the server as the only outbound and the route's final. The caller checks the result with CheckConfig and starts
// it; the caller also picks localPort.
func Shadowsocks(host string, port uint16, method, password string, localPort uint16) ([]byte, error) {
	server := ShadowsocksServer{Host: host, Port: port, Method: method, Password: password}
	return ProxyOnly(server, localPort)
}

// ProxyOnly builds the «Только прокси» plan of a server the Go generator can build.
func ProxyOnly(server ShadowsocksServer, localPort uint16) ([]byte, error) {
	if localPort == 0 {
		return nil, refuse(CodeLocalPort, "listen_port", "required")
	}
	if err := CanLaunch("shadowsocks"); err != nil {
		return nil, err
	}
	proxy, err := server.outbound(localPort)
	if err != nil {
		return nil, err
	}
	return proxyOnlyConfig(proxy, localPort).marshal()
}
