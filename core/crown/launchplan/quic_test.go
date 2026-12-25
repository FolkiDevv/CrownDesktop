package launchplan

import (
	"testing"

	"github.com/sagernet/sing-box/option"
)

func TestHysteria2Plans(t *testing.T) {
	for _, server := range []Hysteria2Server{
		{Host: "192.0.2.6", Port: 443, Password: "pw", TLS: &TLS{ServerName: "hy.example.net", ALPN: []string{"h3"}}},
		{Host: "hy.example.net", Port: 443, Password: "pw", ServerPorts: []string{"20000-30000", "443"}, HopInterval: "30s",
			UpMbps: 50, DownMbps: 200, ObfsPassword: "salt", TLS: &TLS{Insecure: true}},
	} {
		out := checkedPlan(t, server)
		hy := out.Options.(*option.Hysteria2OutboundOptions)
		if out.Type != "hysteria2" || hy.Password != "pw" || hy.TLS == nil || !hy.TLS.Enabled {
			t.Errorf("%+v: outbound %+v", server, hy)
		}
		if server.ObfsPassword != "" && (hy.Obfs == nil || hy.Obfs.Type != "salamander" || hy.Obfs.Password != "salt") {
			t.Errorf("obfs = %+v", hy.Obfs)
		}
		if len(server.ServerPorts) > 0 && (len(hy.ServerPorts) != 2 || hy.ServerPorts[0] != "20000:30000" || hy.ServerPorts[1] != "443:443") {
			t.Errorf("server_ports = %v, want Qt's a:b form", hy.ServerPorts)
		}
	}
}

func TestTUICPlans(t *testing.T) {
	for _, server := range []TUICServer{
		{Host: "192.0.2.7", Port: 443, UUID: testUUID, Password: "pw", TLS: &TLS{ServerName: "tuic.example.net", ALPN: []string{"h3"}}},
		{Host: "192.0.2.7", Port: 443, UUID: testUUID, CongestionControl: "BBR", UDPOverStream: true, ZeroRTTHandshake: true,
			Heartbeat: "10s", TLS: &TLS{}},
		{Host: "192.0.2.7", Port: 443, UUID: testUUID, UDPRelayMode: "quic", TLS: &TLS{}},
	} {
		out := checkedPlan(t, server)
		tuic := out.Options.(*option.TUICOutboundOptions)
		if out.Type != "tuic" || tuic.UUID != testUUID || tuic.TLS == nil || !tuic.TLS.Enabled {
			t.Errorf("%+v: outbound %+v", server, tuic)
		}
	}
}

func TestQUICRefusals(t *testing.T) {
	tls := &TLS{}
	checkRefusals(t, []refusal{
		{"hysteria without tls", Hysteria2Server{Host: "192.0.2.6", Port: 443}, CodeConflict, "tls"},
		{"hysteria reality", Hysteria2Server{Host: "192.0.2.6", Port: 443, TLS: &TLS{Reality: &Reality{PublicKey: realityKey}}}, CodeConflict, "tls.reality"},
		{"hysteria utls", Hysteria2Server{Host: "192.0.2.6", Port: 443, TLS: &TLS{Fingerprint: "chrome"}}, CodeConflict, "tls.utls.fingerprint"},
		{"port range", Hysteria2Server{Host: "192.0.2.6", Port: 443, ServerPorts: []string{"3000-2000"}, TLS: tls}, CodeOption, "server_ports"},
		{"hop without ports", Hysteria2Server{Host: "192.0.2.6", Port: 443, HopInterval: "30s", TLS: tls}, CodeConflict, "hop_interval"},
		{"hop too short", Hysteria2Server{Host: "192.0.2.6", Port: 443, ServerPorts: []string{"443"}, HopInterval: "1s", TLS: tls}, CodeOption, "hop_interval"},
		{"tuic without tls", TUICServer{Host: "192.0.2.7", Port: 443, UUID: testUUID}, CodeConflict, "tls"},
		{"tuic uuid", TUICServer{Host: "192.0.2.7", Port: 443, UUID: "x", TLS: tls}, CodeUser, "uuid"},
		{"tuic congestion", TUICServer{Host: "192.0.2.7", Port: 443, UUID: testUUID, CongestionControl: "reno", TLS: tls}, CodeOption, "congestion_control"},
		{"tuic relay and stream", TUICServer{Host: "192.0.2.7", Port: 443, UUID: testUUID, UDPRelayMode: "native", UDPOverStream: true, TLS: tls}, CodeConflict, "udp_relay_mode"},
		{"tuic heartbeat", TUICServer{Host: "192.0.2.7", Port: 443, UUID: testUUID, Heartbeat: "soon", TLS: tls}, CodeOption, "heartbeat"},
	})
}
