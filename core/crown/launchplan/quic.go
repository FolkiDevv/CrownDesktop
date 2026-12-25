package launchplan

import (
	"strconv"
	"strings"
	"time"
)

// Hysteria2Server is a Hysteria 2 profile (include/configs/outbounds/hysteria.h, protocol version 2) without realm
// and Gecko obfuscation. Hysteria 1 is a variant of the same row and is not built here. TLS is required.
type Hysteria2Server struct {
	Host string
	Port uint16
	// ServerPorts are port ranges for hopping, "1000:2000" or "1000-2000"; HopInterval is a duration such as "30s".
	ServerPorts []string
	HopInterval string
	UpMbps      int
	DownMbps    int
	// ObfsPassword turns on salamander obfuscation.
	ObfsPassword string
	Password     string
	Network      string
	TLS          *TLS
}

type hysteria2Outbound struct {
	Type        string       `json:"type"`
	Tag         string       `json:"tag"`
	Server      string       `json:"server"`
	ServerPort  uint16       `json:"server_port"`
	ServerPorts []string     `json:"server_ports,omitempty"`
	HopInterval string       `json:"hop_interval,omitempty"`
	UpMbps      int          `json:"up_mbps,omitempty"`
	DownMbps    int          `json:"down_mbps,omitempty"`
	Obfs        *obfsOptions `json:"obfs,omitempty"`
	Password    string       `json:"password,omitempty"`
	Network     string       `json:"network,omitempty"`
	TLS         *tlsOptions  `json:"tls"`
}

type obfsOptions struct {
	Type     string `json:"type"`
	Password string `json:"password"`
}

// TypeID is the registry row of the server.
func (Hysteria2Server) TypeID() string { return "hysteria" }

func (s Hysteria2Server) build(localPort uint16) (any, error) {
	host, err := checkEndpoint(s.Host, s.Port, localPort)
	if err != nil {
		return nil, err
	}
	ports := make([]string, 0, len(s.ServerPorts))
	for _, item := range s.ServerPorts {
		portRange, ok := portRange(item)
		if !ok {
			return nil, refuse(CodeOption, "server_ports", "%q is not a port range", item)
		}
		ports = append(ports, portRange)
	}
	if s.HopInterval != "" {
		if len(ports) == 0 {
			return nil, refuse(CodeConflict, "hop_interval", "a hop interval without server_ports")
		}
		if d, err := time.ParseDuration(s.HopInterval); err != nil || d < 5*time.Second {
			return nil, refuse(CodeOption, "hop_interval", "not a duration of 5s or more")
		}
	}
	if s.UpMbps < 0 || s.DownMbps < 0 {
		return nil, refuse(CodeOption, "up_mbps", "a negative bandwidth")
	}
	if err := checkSecret(CodePassword, "password", s.Password, false); err != nil {
		return nil, err
	}
	if err := checkSecret(CodePassword, "obfs.password", s.ObfsPassword, false); err != nil {
		return nil, err
	}
	if err := checkNetwork(s.Network); err != nil {
		return nil, err
	}
	tls, err := s.TLS.build(tlsQUIC)
	if err != nil {
		return nil, err
	}
	out := hysteria2Outbound{Type: "hysteria2", Tag: tagProxy, Server: host, ServerPort: s.Port, HopInterval: s.HopInterval,
		UpMbps: s.UpMbps, DownMbps: s.DownMbps, Password: s.Password, Network: s.Network, TLS: tls}
	if len(ports) > 0 {
		out.ServerPorts = ports
	}
	if s.ObfsPassword != "" {
		out.Obfs = &obfsOptions{Type: "salamander", Password: s.ObfsPassword}
	}
	return out, nil
}

// portRange is portsToPorts of Qt: "a-b" and "a:b" become "a:b", a single port "a:a".
func portRange(item string) (string, bool) {
	item = strings.ReplaceAll(strings.TrimSpace(item), "-", ":")
	from, to, isRange := strings.Cut(item, ":")
	if !isRange {
		to = from
	}
	a, errA := strconv.ParseUint(from, 10, 16)
	b, errB := strconv.ParseUint(to, 10, 16)
	if errA != nil || errB != nil || a == 0 || a > b {
		return "", false
	}
	return from + ":" + to, true
}

// TUICServer is a TUIC v5 profile (include/configs/outbounds/tuic.h). TLS is required.
type TUICServer struct {
	Host     string
	Port     uint16
	UUID     string
	Password string
	// CongestionControl is "", "cubic", "new_reno" or "bbr"; UDPRelayMode "", "native" or "quic".
	CongestionControl string
	UDPRelayMode      string
	UDPOverStream     bool
	ZeroRTTHandshake  bool
	Heartbeat         string
	Network           string
	TLS               *TLS
}

type tuicOutbound struct {
	Type              string      `json:"type"`
	Tag               string      `json:"tag"`
	Server            string      `json:"server"`
	ServerPort        uint16      `json:"server_port"`
	UUID              string      `json:"uuid"`
	Password          string      `json:"password,omitempty"`
	CongestionControl string      `json:"congestion_control,omitempty"`
	UDPRelayMode      string      `json:"udp_relay_mode,omitempty"`
	UDPOverStream     bool        `json:"udp_over_stream,omitempty"`
	ZeroRTTHandshake  bool        `json:"zero_rtt_handshake,omitempty"`
	Heartbeat         string      `json:"heartbeat,omitempty"`
	Network           string      `json:"network,omitempty"`
	TLS               *tlsOptions `json:"tls"`
}

// TypeID is the registry row of the server.
func (TUICServer) TypeID() string { return "tuic" }

func (s TUICServer) build(localPort uint16) (any, error) {
	host, err := checkEndpoint(s.Host, s.Port, localPort)
	if err != nil {
		return nil, err
	}
	if err := checkUUID("uuid", s.UUID); err != nil {
		return nil, err
	}
	if err := checkSecret(CodePassword, "password", s.Password, false); err != nil {
		return nil, err
	}
	congestion := strings.ToLower(strings.TrimSpace(s.CongestionControl))
	if err := oneOf("congestion_control", congestion, "", "cubic", "new_reno", "bbr"); err != nil {
		return nil, err
	}
	relay := strings.ToLower(strings.TrimSpace(s.UDPRelayMode))
	if err := oneOf("udp_relay_mode", relay, "", "native", "quic"); err != nil {
		return nil, err
	}
	if s.UDPOverStream && relay != "" {
		return nil, refuse(CodeConflict, "udp_relay_mode", "UDP over stream replaces the relay mode")
	}
	if s.Heartbeat != "" {
		if d, err := time.ParseDuration(s.Heartbeat); err != nil || d <= 0 {
			return nil, refuse(CodeOption, "heartbeat", "not a positive duration")
		}
	}
	if err := checkNetwork(s.Network); err != nil {
		return nil, err
	}
	tls, err := s.TLS.build(tlsQUIC)
	if err != nil {
		return nil, err
	}
	return tuicOutbound{Type: "tuic", Tag: tagProxy, Server: host, ServerPort: s.Port, UUID: s.UUID, Password: s.Password,
		CongestionControl: congestion, UDPRelayMode: relay, UDPOverStream: s.UDPOverStream,
		ZeroRTTHandshake: s.ZeroRTTHandshake, Heartbeat: s.Heartbeat, Network: s.Network, TLS: tls}, nil
}
