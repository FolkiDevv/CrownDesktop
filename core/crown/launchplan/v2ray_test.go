package launchplan

import (
	"testing"

	"github.com/sagernet/sing-box/option"
)

const testUUID = "b831381d-6324-4d53-ad4f-8cda48b30811"

func TestTrojanPlans(t *testing.T) {
	for _, server := range []TrojanServer{
		{Host: "trojan.example.net", Port: 443, Password: "pw", Stream: Stream{TLS: &TLS{ServerName: "trojan.example.net"}}},
		{Host: "192.0.2.3", Port: 443, Password: "pw", Stream: Stream{TLS: &TLS{ServerName: "cdn.example.net"},
			Transport: Transport{Type: "ws", Path: "/ws", MaxEarlyData: 2048, EarlyDataHeaderName: "Sec-WebSocket-Protocol"}}},
		{Host: "192.0.2.3", Port: 443, Password: "pw", Stream: Stream{TLS: &TLS{}, Transport: Transport{Type: "grpc", ServiceName: "TunService"},
			Multiplex: &Multiplex{Protocol: "smux", MaxConnections: 4, MinStreams: 4, Padding: true}}},
		{Host: "192.0.2.3", Port: 80, Password: "pw", Stream: Stream{Network: "tcp"}},
	} {
		out := checkedPlan(t, server)
		trojan := out.Options.(*option.TrojanOutboundOptions)
		if out.Type != "trojan" || trojan.Password != "pw" || (server.TLS != nil) != (trojan.TLS != nil) {
			t.Errorf("%+v: outbound %+v", server, trojan)
		}
		if server.Multiplex != nil && (trojan.Multiplex == nil || !trojan.Multiplex.Enabled || trojan.Multiplex.Protocol != "smux") {
			t.Errorf("multiplex lost: %+v", trojan.Multiplex)
		}
	}
	// TransportForTls: WebSocket over TLS sends the server name as Host.
	out := checkedPlan(t, TrojanServer{Host: "192.0.2.3", Port: 443, Password: "pw",
		Stream: Stream{TLS: &TLS{ServerName: "cdn.example.net"}, Transport: Transport{Type: "ws"}}})
	ws := out.Options.(*option.TrojanOutboundOptions).Transport.WebsocketOptions
	if host := ws.Headers["Host"]; len(host) != 1 || host[0] != "cdn.example.net" {
		t.Errorf("ws Host = %v, want the server name", host)
	}
}

func TestVMessPlans(t *testing.T) {
	for _, server := range []VMessServer{
		{Host: "192.0.2.4", Port: 10086, UUID: testUUID},
		{Host: "vmess.example.net", Port: 443, UUID: testUUID, Security: "Auto", PacketEncoding: "xudp", GlobalPadding: true,
			AuthenticatedLength: true, Stream: Stream{TLS: &TLS{ServerName: "vmess.example.net"},
				Transport: Transport{Type: "http", Host: "vmess.example.net", Path: "/h2"}}},
		{Host: "192.0.2.4", Port: 443, UUID: testUUID, Security: "chacha20-poly1305", AlterID: 0,
			Stream: Stream{TLS: &TLS{ALPN: []string{"h3"}}, Transport: Transport{Type: "quic"}}},
		{Host: "192.0.2.4", Port: 80, UUID: testUUID, Security: "none", Stream: Stream{Transport: Transport{Type: "httpupgrade", Host: "a.example.net", Path: "/up"}}},
	} {
		out := checkedPlan(t, server)
		vmess := out.Options.(*option.VMessOutboundOptions)
		if out.Type != "vmess" || vmess.UUID != testUUID || vmess.Transport == nil && server.Transport.Type != "" {
			t.Errorf("%+v: outbound %+v", server, vmess)
		}
		if server.Security == "Auto" && vmess.Security != "" {
			t.Errorf("auto security is written as %q; Qt leaves it out", vmess.Security)
		}
	}
}

func TestVLESSPlans(t *testing.T) {
	for _, server := range []VLESSServer{
		{Host: "192.0.2.5", Port: 443, UUID: testUUID, Flow: "xtls-rprx-vision",
			Stream: Stream{TLS: &TLS{ServerName: "www.example.com", Reality: &Reality{PublicKey: realityKey, ShortID: "0123abcd"}}}},
		{Host: "192.0.2.5", Port: 443, UUID: testUUID, PacketEncoding: "xudp",
			Stream: Stream{TLS: &TLS{ServerName: "vless.example.net", Fingerprint: "chrome"}, Transport: Transport{Type: "ws", Path: "/v", Headers: map[string]string{"host": "h.example.net"}}}},
		{Host: "192.0.2.5", Port: 80, UUID: testUUID, Stream: Stream{Multiplex: &Multiplex{MaxStreams: 8}}},
	} {
		out := checkedPlan(t, server)
		vless := out.Options.(*option.VLESSOutboundOptions)
		if out.Type != "vless" || vless.UUID != testUUID || vless.Flow != server.Flow {
			t.Errorf("%+v: outbound %+v", server, vless)
		}
		if server.TLS != nil && server.TLS.Reality != nil {
			tls := vless.TLS
			if tls.Reality == nil || !tls.Reality.Enabled || tls.Reality.PublicKey != realityKey || tls.UTLS == nil || tls.UTLS.Fingerprint != "chrome" {
				t.Errorf("REALITY = %+v, uTLS = %+v; want the key and chrome, as Qt adds", tls.Reality, tls.UTLS)
			}
		}
		if ws := vless.Transport; ws != nil && ws.Type == "ws" {
			if _, own := ws.WebsocketOptions.Headers["Host"]; own || len(ws.WebsocketOptions.Headers["host"]) != 1 {
				t.Errorf("a given host header was replaced: %v", ws.WebsocketOptions.Headers)
			}
		}
	}
}

func TestV2RayRefusals(t *testing.T) {
	tls := &TLS{ServerName: "a.example.net"}
	reality := &TLS{Reality: &Reality{PublicKey: realityKey}}
	checkRefusals(t, []refusal{
		{"trojan no password", TrojanServer{Host: "192.0.2.3", Port: 443, Stream: Stream{TLS: tls}}, CodePassword, "password"},
		{"unknown transport", TrojanServer{Host: "192.0.2.3", Port: 443, Password: "p", Stream: Stream{Transport: Transport{Type: "kcp"}}}, CodeOption, "transport.type"},
		{"grpc path", TrojanServer{Host: "192.0.2.3", Port: 443, Password: "p", Stream: Stream{Transport: Transport{Type: "grpc", Path: "/x"}}}, CodeConflict, "transport.path"},
		{"tcp path", TrojanServer{Host: "192.0.2.3", Port: 443, Password: "p", Stream: Stream{Transport: Transport{Path: "/x"}}}, CodeConflict, "transport.path"},
		{"ws host field", TrojanServer{Host: "192.0.2.3", Port: 443, Password: "p", Stream: Stream{Transport: Transport{Type: "ws", Host: "a.example.net"}}}, CodeConflict, "transport.host"},
		{"quic without tls", TrojanServer{Host: "192.0.2.3", Port: 443, Password: "p", Stream: Stream{Transport: Transport{Type: "quic"}}}, CodeConflict, "transport.type"},
		{"quic reality", VLESSServer{Host: "192.0.2.5", Port: 443, UUID: testUUID, Stream: Stream{TLS: reality, Transport: Transport{Type: "quic"}}}, CodeConflict, "tls.reality"},
		{"mux protocol", TrojanServer{Host: "192.0.2.3", Port: 443, Password: "p", Stream: Stream{Multiplex: &Multiplex{Protocol: "mplex"}}}, CodeOption, "multiplex.protocol"},
		{"mux limits", TrojanServer{Host: "192.0.2.3", Port: 443, Password: "p", Stream: Stream{Multiplex: &Multiplex{MaxStreams: 4, MaxConnections: 2}}}, CodeConflict, "multiplex.max_streams"},
		{"network", TrojanServer{Host: "192.0.2.3", Port: 443, Password: "p", Stream: Stream{Network: "sctp"}}, CodeOption, "network"},
		{"vmess no uuid", VMessServer{Host: "192.0.2.4", Port: 443}, CodeUser, "uuid"},
		{"vmess bad uuid", VMessServer{Host: "192.0.2.4", Port: 443, UUID: "my-password"}, CodeUser, "uuid"},
		{"vmess cipher", VMessServer{Host: "192.0.2.4", Port: 443, UUID: testUUID, Security: "rc4"}, CodeOption, "security"},
		{"vmess packet encoding", VMessServer{Host: "192.0.2.4", Port: 443, UUID: testUUID, PacketEncoding: "raw"}, CodeOption, "packet_encoding"},
		{"vless flow", VLESSServer{Host: "192.0.2.5", Port: 443, UUID: testUUID, Flow: "xtls-rprx-direct", Stream: Stream{TLS: tls}}, CodeOption, "flow"},
		{"vision without tls", VLESSServer{Host: "192.0.2.5", Port: 443, UUID: testUUID, Flow: "xtls-rprx-vision"}, CodeConflict, "flow"},
		{"vision over ws", VLESSServer{Host: "192.0.2.5", Port: 443, UUID: testUUID, Flow: "xtls-rprx-vision", Stream: Stream{TLS: tls, Transport: Transport{Type: "ws"}}}, CodeConflict, "flow"},
		{"vision with mux", VLESSServer{Host: "192.0.2.5", Port: 443, UUID: testUUID, Flow: "xtls-rprx-vision", Stream: Stream{TLS: tls, Multiplex: &Multiplex{}}}, CodeConflict, "flow"},
		{"own listener", VLESSServer{Host: "localhost", Port: localPort, UUID: testUUID}, CodeLoop, "server"},
	})
}
