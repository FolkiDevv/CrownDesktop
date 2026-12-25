package launchplan

import (
	"slices"
	"strings"
)

// SOCKSServer is a SOCKS profile (include/configs/outbounds/socks.h) without the gateway: the gateway server is the
// address of the active network, which only the platform adapter knows.
type SOCKSServer struct {
	Host string
	Port uint16
	// Version is "5" (or empty), "4" or "4a".
	Version  string
	Username string
	Password string
	// Network limits the outbound to tcp or udp; empty is both.
	Network string
	// UDPOverTCP is uot of the Qt profile; UoTVersion 0 is the core's default, otherwise 1 or 2.
	UDPOverTCP bool
	UoTVersion int
}

type socksOutbound struct {
	Type       string `json:"type"`
	Tag        string `json:"tag"`
	Server     string `json:"server"`
	ServerPort uint16 `json:"server_port"`
	Username   string `json:"username,omitempty"`
	Password   string `json:"password,omitempty"`
	Version    string `json:"version,omitempty"`
	UDPOverTCP any    `json:"udp_over_tcp,omitempty"`
	Network    string `json:"network,omitempty"`
}

type uotOptions struct {
	Enabled bool `json:"enabled"`
	Version int  `json:"version"`
}

// TypeID is the registry row of the server.
func (SOCKSServer) TypeID() string { return "socks" }

// build is socks::Build with the checks of socks::Validate. Where Qt only warns that a password is not sent (SOCKS4,
// no user name), the plan refuses: a credential the user gave never silently disappears.
func (s SOCKSServer) build(localPort uint16) (any, error) {
	host, err := checkEndpoint(s.Host, s.Port, localPort)
	if err != nil {
		return nil, err
	}
	version := strings.ToLower(strings.TrimSpace(s.Version))
	if err := oneOf("version", version, "", "5", "4", "4a"); err != nil {
		return nil, err
	}
	if version == "5" {
		version = ""
	}
	if err := checkSecret(CodeUser, "username", s.Username, false); err != nil {
		return nil, err
	}
	if err := checkSecret(CodePassword, "password", s.Password, false); err != nil {
		return nil, err
	}
	if s.Password != "" && version != "" {
		return nil, refuse(CodeConflict, "password", "SOCKS4 sends no password")
	}
	if s.Password != "" && s.Username == "" {
		return nil, refuse(CodeConflict, "password", "a password without a user name is not sent")
	}
	if err := checkNetwork(s.Network); err != nil {
		return nil, err
	}
	out := socksOutbound{Type: "socks", Tag: tagProxy, Server: host, ServerPort: s.Port,
		Username: s.Username, Password: s.Password, Version: version, Network: s.Network}
	switch {
	case s.UoTVersion < 0 || s.UoTVersion > 2:
		return nil, refuse(CodeOption, "udp_over_tcp.version", "unknown version %d; use 1 or 2", s.UoTVersion)
	case !s.UDPOverTCP && s.UoTVersion != 0:
		return nil, refuse(CodeConflict, "udp_over_tcp.version", "a version without UDP over TCP")
	case s.UDPOverTCP && s.Network == "tcp":
		return nil, refuse(CodeConflict, "udp_over_tcp", "UDP over TCP with network tcp carries no UDP")
	case s.UDPOverTCP && s.UoTVersion != 0:
		out.UDPOverTCP = uotOptions{Enabled: true, Version: s.UoTVersion}
	case s.UDPOverTCP:
		out.UDPOverTCP = true
	}
	return out, nil
}

// HTTPServer is an HTTP(S) proxy profile (include/configs/outbounds/http.h) over HTTP/1.1, the core's default.
type HTTPServer struct {
	Host     string
	Port     uint16
	Username string
	Password string
	// Path and Headers go with the CONNECT request.
	Path    string
	Headers map[string]string
	// TLS is https; nil is plain http.
	TLS *TLS
}

type httpOutbound struct {
	Type       string            `json:"type"`
	Tag        string            `json:"tag"`
	Server     string            `json:"server"`
	ServerPort uint16            `json:"server_port"`
	Username   string            `json:"username,omitempty"`
	Password   string            `json:"password,omitempty"`
	Path       string            `json:"path,omitempty"`
	Headers    map[string]string `json:"headers,omitempty"`
	TLS        *tlsOptions       `json:"tls,omitempty"`
}

// TypeID is the registry row of the server.
func (HTTPServer) TypeID() string { return "http" }

func (s HTTPServer) build(localPort uint16) (any, error) {
	host, err := checkEndpoint(s.Host, s.Port, localPort)
	if err != nil {
		return nil, err
	}
	if err := checkSecret(CodeUser, "username", s.Username, false); err != nil {
		return nil, err
	}
	if err := checkSecret(CodePassword, "password", s.Password, false); err != nil {
		return nil, err
	}
	if s.Password != "" && s.Username == "" {
		return nil, refuse(CodeConflict, "password", "a password without a user name is not sent")
	}
	if err := checkPath("path", s.Path); err != nil {
		return nil, err
	}
	if err := checkHeaders("headers", s.Headers); err != nil {
		return nil, err
	}
	tls, err := s.TLS.build(tlsTCP)
	if err != nil {
		return nil, err
	}
	return httpOutbound{Type: "http", Tag: tagProxy, Server: host, ServerPort: s.Port, Username: s.Username,
		Password: s.Password, Path: s.Path, Headers: cloneHeaders(s.Headers), TLS: tls}, nil
}

// checkPath accepts an empty path or one that starts with '/', without spaces or control characters.
func checkPath(field, path string) error {
	if path == "" {
		return nil
	}
	if len(path) > maxSecret || !strings.HasPrefix(path, "/") || strings.ContainsFunc(path, isSpaceOrControl) {
		return refuse(CodeOption, field, "not a request path")
	}
	return nil
}

// checkHeaders accepts HTTP token names and values without line breaks: a header from outside never splits the
// request.
func checkHeaders(field string, headers map[string]string) error {
	names := make([]string, 0, len(headers))
	for name := range headers {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		if name == "" || len(name) > 256 || strings.ContainsFunc(name, func(c rune) bool { return !isTokenChar(c) }) {
			return refuse(CodeOption, field, "%q is not a header name", name)
		}
		value := headers[name]
		if len(value) > maxSecret || strings.ContainsFunc(value, func(c rune) bool { return c < ' ' && c != '\t' || c == 0x7f }) {
			return refuse(CodeOption, field+"."+name, "not a header value")
		}
	}
	return nil
}

func cloneHeaders(headers map[string]string) map[string]string {
	if len(headers) == 0 {
		return nil
	}
	out := make(map[string]string, len(headers))
	for name, value := range headers {
		out[name] = value
	}
	return out
}

func isTokenChar(c rune) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("!#$%&'*+-.^_`|~", c)
}

func isSpaceOrControl(c rune) bool {
	return c <= ' ' || c == 0x7f
}
