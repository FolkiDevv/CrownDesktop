package launchplan

import (
	"strings"
)

// Transport is the V2Ray transport of Trojan, VMess and VLESS (include/configs/common/transport.h). The zero value
// is plain TCP. A field the chosen type does not have is refused, never dropped.
type Transport struct {
	// Type is "", "ws", "http", "grpc", "httpupgrade" or "quic".
	Type                string
	Host                string
	Path                string
	Headers             map[string]string
	ServiceName         string
	MaxEarlyData        uint32
	EarlyDataHeaderName string
}

type transportOptions struct {
	Type                string            `json:"type"`
	Host                string            `json:"host,omitempty"`
	Path                string            `json:"path,omitempty"`
	Headers             map[string]string `json:"headers,omitempty"`
	ServiceName         string            `json:"service_name,omitempty"`
	MaxEarlyData        uint32            `json:"max_early_data,omitempty"`
	EarlyDataHeaderName string            `json:"early_data_header_name,omitempty"`
}

// The fields each transport type has in the core (option/v2ray_transport.go).
var transportFields = map[string][]string{
	"ws":          {"path", "headers", "max_early_data", "early_data_header_name"},
	"http":        {"host", "path", "headers"},
	"httpupgrade": {"host", "path", "headers"},
	"grpc":        {"service_name"},
	"quic":        {},
}

func (t Transport) set() map[string]bool {
	return map[string]bool{
		"host": t.Host != "", "path": t.Path != "", "headers": len(t.Headers) > 0, "service_name": t.ServiceName != "",
		"max_early_data": t.MaxEarlyData != 0, "early_data_header_name": t.EarlyDataHeaderName != "",
	}
}

// build checks the transport; tls is the TLS already built for it. It returns nil for plain TCP.
func (t Transport) build(tls *tlsOptions) (*transportOptions, error) {
	kind := strings.ToLower(strings.TrimSpace(t.Type))
	if kind == "tcp" {
		kind = ""
	}
	set := t.set()
	if kind == "" {
		for field, on := range set {
			if on {
				return nil, refuse(CodeConflict, "transport."+field, "plain TCP has no %s", field)
			}
		}
		return nil, nil
	}
	fields, known := transportFields[kind]
	if !known {
		return nil, refuse(CodeOption, "transport.type", "unknown transport %q; use ws, http, httpupgrade, grpc or quic", t.Type)
	}
	for field, on := range set {
		if on && !strings.Contains(" "+strings.Join(fields, " ")+" ", " "+field+" ") {
			return nil, refuse(CodeConflict, "transport."+field, "the %s transport has no %s", kind, field)
		}
	}
	if t.Host != "" {
		if err := checkHost(t.Host); err != nil {
			return nil, refuse(CodeOption, "transport.host", "not a host name")
		}
	}
	if err := checkPath("transport.path", t.Path); err != nil {
		return nil, err
	}
	if err := checkHeaders("transport.headers", t.Headers); err != nil {
		return nil, err
	}
	if t.ServiceName != "" && (len(t.ServiceName) > 256 || strings.ContainsFunc(t.ServiceName, isSpaceOrControl)) {
		return nil, refuse(CodeOption, "transport.service_name", "not a gRPC service name")
	}
	if t.EarlyDataHeaderName != "" && strings.ContainsFunc(t.EarlyDataHeaderName, func(c rune) bool { return !isTokenChar(c) }) {
		return nil, refuse(CodeOption, "transport.early_data_header_name", "not a header name")
	}
	if kind == "quic" && (tls == nil || tls.Reality != nil) {
		return nil, refuse(CodeConflict, "transport.type", "the QUIC transport needs TLS without REALITY")
	}
	out := &transportOptions{Type: kind, Host: t.Host, Path: t.Path, Headers: cloneHeaders(t.Headers),
		ServiceName: t.ServiceName, MaxEarlyData: t.MaxEarlyData, EarlyDataHeaderName: t.EarlyDataHeaderName}
	// TransportForTls of Qt: WebSocket over TLS sends the server name as Host unless a Host header is given. REALITY's
	// server name is the camouflage target and never the Host.
	if kind == "ws" && tls != nil && tls.Reality == nil && tls.ServerName != "" && !hasHeader(out.Headers, "Host") {
		if out.Headers == nil {
			out.Headers = map[string]string{}
		}
		out.Headers["Host"] = tls.ServerName
	}
	return out, nil
}

func hasHeader(headers map[string]string, name string) bool {
	for key := range headers {
		if strings.EqualFold(key, name) {
			return true
		}
	}
	return false
}

// Multiplex is sing-mux (include/configs/common/multiplex.h). A nil *Multiplex is off.
type Multiplex struct {
	// Protocol is "smux", "yamux" or "h2mux"; empty is the core's default h2mux.
	Protocol       string
	MaxConnections int
	MinStreams     int
	MaxStreams     int
	Padding        bool
}

type multiplexOptions struct {
	Enabled        bool   `json:"enabled"`
	Protocol       string `json:"protocol,omitempty"`
	MaxConnections int    `json:"max_connections,omitempty"`
	MinStreams     int    `json:"min_streams,omitempty"`
	MaxStreams     int    `json:"max_streams,omitempty"`
	Padding        bool   `json:"padding,omitempty"`
}

func (m *Multiplex) build() (*multiplexOptions, error) {
	if m == nil {
		return nil, nil
	}
	protocol := strings.ToLower(strings.TrimSpace(m.Protocol))
	if err := oneOf("multiplex.protocol", protocol, "", "smux", "yamux", "h2mux"); err != nil {
		return nil, err
	}
	if m.MaxConnections < 0 || m.MinStreams < 0 || m.MaxStreams < 0 {
		return nil, refuse(CodeOption, "multiplex", "a negative limit")
	}
	if m.MaxStreams > 0 && (m.MaxConnections > 0 || m.MinStreams > 0) {
		return nil, refuse(CodeConflict, "multiplex.max_streams", "max_streams excludes max_connections and min_streams")
	}
	return &multiplexOptions{Enabled: true, Protocol: protocol, MaxConnections: m.MaxConnections,
		MinStreams: m.MinStreams, MaxStreams: m.MaxStreams, Padding: m.Padding}, nil
}

// Stream is what Trojan, VMess and VLESS share: the network, TLS (nil is none), transport and multiplex.
type Stream struct {
	Network   string
	TLS       *TLS
	Transport Transport
	Multiplex *Multiplex
}

type streamOptions struct {
	tls       *tlsOptions
	transport *transportOptions
	multiplex *multiplexOptions
}

func (s Stream) build() (streamOptions, error) {
	if err := checkNetwork(s.Network); err != nil {
		return streamOptions{}, err
	}
	carrier := tlsTCP
	if strings.EqualFold(strings.TrimSpace(s.Transport.Type), "quic") {
		carrier = tlsQUICTransport
		if s.TLS == nil {
			return streamOptions{}, refuse(CodeConflict, "transport.type", "the QUIC transport needs TLS without REALITY")
		}
	}
	tls, err := s.TLS.build(carrier)
	if err != nil {
		return streamOptions{}, err
	}
	transport, err := s.Transport.build(tls)
	if err != nil {
		return streamOptions{}, err
	}
	multiplex, err := s.Multiplex.build()
	if err != nil {
		return streamOptions{}, err
	}
	return streamOptions{tls, transport, multiplex}, nil
}

// TrojanServer is a Trojan profile (include/configs/outbounds/trojan.h). Trojan without TLS is allowed, as the core
// allows it, for a server behind a TLS-terminating front.
type TrojanServer struct {
	Host     string
	Port     uint16
	Password string
	Stream
}

type trojanOutbound struct {
	Type       string            `json:"type"`
	Tag        string            `json:"tag"`
	Server     string            `json:"server"`
	ServerPort uint16            `json:"server_port"`
	Password   string            `json:"password"`
	Network    string            `json:"network,omitempty"`
	TLS        *tlsOptions       `json:"tls,omitempty"`
	Transport  *transportOptions `json:"transport,omitempty"`
	Multiplex  *multiplexOptions `json:"multiplex,omitempty"`
}

// TypeID is the registry row of the server.
func (TrojanServer) TypeID() string { return "trojan" }

func (s TrojanServer) build(localPort uint16) (any, error) {
	host, err := checkEndpoint(s.Host, s.Port, localPort)
	if err != nil {
		return nil, err
	}
	if err := checkSecret(CodePassword, "password", s.Password, true); err != nil {
		return nil, err
	}
	st, err := s.Stream.build()
	if err != nil {
		return nil, err
	}
	return trojanOutbound{Type: "trojan", Tag: tagProxy, Server: host, ServerPort: s.Port, Password: s.Password,
		Network: s.Network, TLS: st.tls, Transport: st.transport, Multiplex: st.multiplex}, nil
}

// VMessServer is a VMess profile (include/configs/outbounds/vmess.h).
type VMessServer struct {
	Host string
	Port uint16
	UUID string
	// Security is the cipher; empty and "auto" let the core choose.
	Security            string
	AlterID             int
	GlobalPadding       bool
	AuthenticatedLength bool
	// PacketEncoding is "", "packetaddr" or "xudp".
	PacketEncoding string
	Stream
}

type vmessOutbound struct {
	Type                string            `json:"type"`
	Tag                 string            `json:"tag"`
	Server              string            `json:"server"`
	ServerPort          uint16            `json:"server_port"`
	UUID                string            `json:"uuid"`
	Security            string            `json:"security,omitempty"`
	AlterID             int               `json:"alter_id,omitempty"`
	GlobalPadding       bool              `json:"global_padding,omitempty"`
	AuthenticatedLength bool              `json:"authenticated_length,omitempty"`
	PacketEncoding      string            `json:"packet_encoding"`
	Network             string            `json:"network,omitempty"`
	TLS                 *tlsOptions       `json:"tls,omitempty"`
	Transport           *transportOptions `json:"transport,omitempty"`
	Multiplex           *multiplexOptions `json:"multiplex,omitempty"`
}

// TypeID is the registry row of the server.
func (VMessServer) TypeID() string { return "vmess" }

func (s VMessServer) build(localPort uint16) (any, error) {
	host, err := checkEndpoint(s.Host, s.Port, localPort)
	if err != nil {
		return nil, err
	}
	if err := checkUUID("uuid", s.UUID); err != nil {
		return nil, err
	}
	security := strings.ToLower(strings.TrimSpace(s.Security))
	if err := oneOf("security", security, "", "auto", "none", "zero", "aes-128-gcm", "chacha20-poly1305", "aes-128-ctr"); err != nil {
		return nil, err
	}
	if security == "auto" {
		security = ""
	}
	if s.AlterID < 0 || s.AlterID > 65535 {
		return nil, refuse(CodeOption, "alter_id", "out of range")
	}
	if err := oneOf("packet_encoding", s.PacketEncoding, "", "packetaddr", "xudp"); err != nil {
		return nil, err
	}
	st, err := s.Stream.build()
	if err != nil {
		return nil, err
	}
	return vmessOutbound{Type: "vmess", Tag: tagProxy, Server: host, ServerPort: s.Port, UUID: s.UUID,
		Security: security, AlterID: s.AlterID, GlobalPadding: s.GlobalPadding, AuthenticatedLength: s.AuthenticatedLength,
		PacketEncoding: s.PacketEncoding, Network: s.Network, TLS: st.tls, Transport: st.transport,
		Multiplex: st.multiplex}, nil
}

// VLESSServer is a VLESS profile of the sing-box engine (include/configs/outbounds/vless.h). The Xray engine
// (xrayvless) is another row.
type VLESSServer struct {
	Host string
	Port uint16
	UUID string
	// Flow is "" or "xtls-rprx-vision".
	Flow           string
	PacketEncoding string
	Stream
}

type vlessOutbound struct {
	Type           string            `json:"type"`
	Tag            string            `json:"tag"`
	Server         string            `json:"server"`
	ServerPort     uint16            `json:"server_port"`
	UUID           string            `json:"uuid"`
	Flow           string            `json:"flow,omitempty"`
	PacketEncoding string            `json:"packet_encoding"`
	Network        string            `json:"network,omitempty"`
	TLS            *tlsOptions       `json:"tls,omitempty"`
	Transport      *transportOptions `json:"transport,omitempty"`
	Multiplex      *multiplexOptions `json:"multiplex,omitempty"`
}

// TypeID is the registry row of the server.
func (VLESSServer) TypeID() string { return "vless" }

func (s VLESSServer) build(localPort uint16) (any, error) {
	host, err := checkEndpoint(s.Host, s.Port, localPort)
	if err != nil {
		return nil, err
	}
	if err := checkUUID("uuid", s.UUID); err != nil {
		return nil, err
	}
	if err := oneOf("flow", s.Flow, "", "xtls-rprx-vision"); err != nil {
		return nil, err
	}
	if err := oneOf("packet_encoding", s.PacketEncoding, "", "packetaddr", "xudp"); err != nil {
		return nil, err
	}
	if s.Flow != "" {
		// Vision splices the TLS stream itself: it needs TLS on plain TCP and no multiplexing.
		switch {
		case s.TLS == nil:
			return nil, refuse(CodeConflict, "flow", "Vision needs TLS")
		case strings.TrimSpace(s.Transport.Type) != "" && !strings.EqualFold(strings.TrimSpace(s.Transport.Type), "tcp"):
			return nil, refuse(CodeConflict, "flow", "Vision runs on plain TCP only")
		case s.Multiplex != nil:
			return nil, refuse(CodeConflict, "flow", "Vision cannot be multiplexed")
		}
	}
	st, err := s.Stream.build()
	if err != nil {
		return nil, err
	}
	return vlessOutbound{Type: "vless", Tag: tagProxy, Server: host, ServerPort: s.Port, UUID: s.UUID, Flow: s.Flow,
		PacketEncoding: s.PacketEncoding, Network: s.Network, TLS: st.tls, Transport: st.transport,
		Multiplex: st.multiplex}, nil
}
