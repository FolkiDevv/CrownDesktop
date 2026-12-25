package launchplan

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/pem"
	"strings"
	"testing"

	"ThroneCore/internal/boxmain"

	"github.com/sagernet/sing-box/option"
	"golang.org/x/crypto/ssh"
)

// checkedOnly builds the plan through Checked, runs it through boxmain.Check and the core's parser, and checks what
// holds for every plan: the loopback listener alone, the route's final proxy, no rules, no direct outbound.
func checkedOnly(t *testing.T, server Server) option.Options {
	t.Helper()
	plan, err := Checked(server, Settings{LocalPort: localPort})
	if err != nil {
		t.Fatalf("%s was refused: %v", server.TypeID(), err)
	}
	checkConfig(t, plan)
	again, err := Checked(server, Settings{LocalPort: localPort})
	if err != nil || string(again) != string(plan) {
		t.Fatalf("the same input gave another plan")
	}
	options := parse(t, plan)
	if options.Route == nil || options.Route.Final != tagProxy || len(options.Route.Rules) != 0 {
		t.Fatalf("route = %+v, want final %s and no rules", options.Route, tagProxy)
	}
	if len(options.Inbounds) != 1 || options.Inbounds[0].Type != "mixed" {
		t.Fatalf("the plan has listeners beyond the mixed one")
	}
	for _, out := range options.Outbounds {
		if out.Type == "direct" || out.Type == "block" {
			t.Fatalf("the plan has a %s outbound", out.Type)
		}
	}
	return options
}

func checkCheckedRefusals(t *testing.T, cases []refusal) {
	t.Helper()
	for _, c := range cases {
		plan, err := Checked(c.server, Settings{LocalPort: localPort})
		if plan != nil {
			t.Errorf("%s: a refused plan still returned %d bytes", c.name, len(plan))
		}
		refused, ok := err.(*Error)
		if !ok {
			t.Errorf("%s: err = %v, want an Error %s", c.name, err, c.code)
			continue
		}
		if refused.Code != c.code || c.field != "" && refused.Field != c.field {
			t.Errorf("%s: %s (%s), want %s (%s): %s", c.name, refused.Code, refused.Field, c.code, c.field, refused.Message)
		}
	}
}

// The new families are built and checked, but neither the launch nor the transfer of records is widened: CanLaunch
// and Plan refuse them as before, which keeps storage.DefaultSupport where it was.
func TestCheckedFamiliesStayOutOfTheLaunch(t *testing.T) {
	for _, id := range []string{"anytls", "ssh", "wireguard", "chain"} {
		if got := codeOf(CanLaunch(id)); got != CodeNotPorted {
			t.Errorf("CanLaunch(%s) = %q, want %q", id, got, CodeNotPorted)
		}
		if err := CanCheck(id); err != nil {
			t.Errorf("CanCheck(%s) = %v", id, err)
		}
	}
	for _, server := range []Server{anyTLSServer(), sshServer(t), wireGuardServer(), chainOf(socksHop(), anyTLSServer())} {
		if plan, err := Plan(server, Settings{LocalPort: localPort}); plan != nil || codeOf(err) != CodeNotPorted {
			t.Errorf("Plan(%s) = %d bytes, %v; want %s", server.TypeID(), len(plan), err, CodeNotPorted)
		}
	}
	// CanCheck refuses exactly what CanLaunch refuses for every other row.
	for _, row := range Types() {
		if row.Launch == LaunchChecked {
			continue
		}
		if got, want := codeOf(CanCheck(row.ID)), codeOf(CanLaunch(row.ID)); got != want {
			t.Errorf("%s: CanCheck %q, CanLaunch %q", row.ID, got, want)
		}
	}
	if got := codeOf(CanCheck("vpnservice")); got != CodeUnknownType {
		t.Errorf("unknown type: %q", got)
	}
}

// For a launched type Checked is Plan, byte for byte.
func TestCheckedIsPlanForLaunchedTypes(t *testing.T) {
	for _, server := range []Server{
		ShadowsocksServer{Host: standHost, Port: standPort, Method: standMethod, Password: standPassword},
		socksHop(),
	} {
		for _, stats := range []bool{false, true} {
			settings := Settings{LocalPort: localPort, Stats: stats}
			plan, errPlan := Plan(server, settings)
			checked, errChecked := Checked(server, settings)
			if errPlan != nil || errChecked != nil || string(plan) != string(checked) {
				t.Errorf("%s: Plan and Checked differ: %v, %v", server.TypeID(), errPlan, errChecked)
			}
		}
	}
}

func anyTLSServer() AnyTLSServer {
	return AnyTLSServer{Host: "anytls.example.net", Port: 443, Password: "pw", IdleSessionCheckInterval: "30s",
		IdleSessionTimeout: "30s", MinIdleSession: 2, TLS: &TLS{ServerName: "anytls.example.net"}}
}

func TestAnyTLSPlans(t *testing.T) {
	options := checkedOnly(t, anyTLSServer())
	if len(options.Outbounds) != 1 || options.Outbounds[0].Type != "anytls" {
		t.Fatalf("outbounds = %+v", options.Outbounds)
	}
	anytls := options.Outbounds[0].Options.(*option.AnyTLSOutboundOptions)
	if anytls.Password != "pw" || anytls.MinIdleSession != 2 || anytls.TLS == nil || !anytls.TLS.Enabled ||
		anytls.TCPFastOpen {
		t.Errorf("outbound %+v", anytls)
	}
	reality := anyTLSServer()
	reality.TLS = &TLS{ServerName: "www.example.com",
		Reality: &Reality{PublicKey: "jNXHt1yRo0vDuchQlIP6Z0ZvjT3KtzVI-T4E7RoLJS0", ShortID: "0123"}}
	checkedOnly(t, reality)

	noTLS, noPassword, badInterval, negative := anyTLSServer(), anyTLSServer(), anyTLSServer(), anyTLSServer()
	noTLS.TLS = nil
	noPassword.Password = ""
	badInterval.IdleSessionTimeout = "soon"
	negative.MinIdleSession = -1
	checkCheckedRefusals(t, []refusal{
		{"no TLS", noTLS, CodeConflict, "tls"},
		{"no password", noPassword, CodePassword, "password"},
		{"bad duration", badInterval, CodeOption, "idle_session_timeout"},
		{"negative sessions", negative, CodeOption, "min_idle_session"},
		{"loop", AnyTLSServer{Host: "127.0.0.1", Port: localPort, Password: "pw", TLS: &TLS{}}, CodeLoop, ""},
	})
}

// sshKey is a fresh Ed25519 key in OpenSSH PEM, so boxmain.Check can parse it; no key is kept in the repository.
func sshKey(t *testing.T) string {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(private, "")
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(block))
}

// sshHostKey is a fresh server key in authorized_keys form.
func sshHostKey(t *testing.T) string {
	t.Helper()
	public, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
}

func sshServer(t *testing.T) SSHServer {
	return SSHServer{Host: "ssh.example.net", Port: 22, User: "crown", PrivateKey: sshKey(t),
		HostKeys:          []string{" " + sshHostKey(t) + " ", ""},
		HostKeyAlgorithms: []string{"ssh-ed25519"}, ClientVersion: "SSH-2.0-OpenSSH_9.6"}
}

func TestSSHPlans(t *testing.T) {
	server := sshServer(t)
	options := checkedOnly(t, server)
	out := options.Outbounds[0].Options.(*option.SSHOutboundOptions)
	if options.Outbounds[0].Type != "ssh" || out.User != "crown" || len(out.PrivateKey) == 0 ||
		len(out.HostKey) != 1 || strings.HasPrefix(out.HostKey[0], " ") || out.PrivateKeyPath != "" {
		t.Errorf("outbound %+v", out)
	}
	checkedOnly(t, SSHServer{Host: "192.0.2.22", Port: 2222, User: "root", Password: "pw"})

	keyPath, orphanPassphrase, noCredential, twoLines, badVersion := server, server, server, server, server
	keyPath.PrivateKey = "C:/Users/someone/.ssh/id_ed25519"
	orphanPassphrase.PrivateKey, orphanPassphrase.Password, orphanPassphrase.PrivateKeyPassphrase = "", "pw", "secret"
	noCredential.PrivateKey = ""
	twoLines.HostKeys = []string{"ssh-ed25519 AAAA\nssh-rsa BBBB"}
	badVersion.ClientVersion = "OpenSSH"
	checkCheckedRefusals(t, []refusal{
		{"key file path", keyPath, CodeOption, "private_key"},
		{"passphrase without a key", orphanPassphrase, CodeConflict, "private_key_passphrase"},
		{"no credential", noCredential, CodePassword, "password"},
		{"host key on two lines", twoLines, CodeOption, "host_key"},
		{"client version", badVersion, CodeOption, "client_version"},
		{"user with a space", SSHServer{Host: "192.0.2.22", Port: 22, User: "a b", Password: "pw"}, CodeUser, "user"},
	})
}

// testWGKey is a well-formed key for the tests: 32 bytes in standard base64, not a key of any server.
func testWGKey(seed byte) string {
	key := make([]byte, 32)
	for i := range key {
		key[i] = seed + byte(i)
	}
	return base64.StdEncoding.EncodeToString(key)
}

func wireGuardServer() WireGuardServer {
	return WireGuardServer{Host: "wg.example.net", Port: 51820, PrivateKey: testWGKey(1), PeerPublicKey: testWGKey(2),
		PreSharedKey: testWGKey(3), Address: []string{"10.7.0.2/32", " fd00::2/128"}, MTU: 1408,
		Reserved: []uint8{1, 2, 3}, PersistentKeepalive: 25}
}

func TestWireGuardPlans(t *testing.T) {
	options := checkedOnly(t, wireGuardServer())
	if len(options.Outbounds) != 0 || len(options.Endpoints) != 1 || options.Endpoints[0].Tag != tagProxy {
		t.Fatalf("outbounds %+v, endpoints %+v; want the endpoint alone, tagged proxy", options.Outbounds, options.Endpoints)
	}
	wg := options.Endpoints[0].Options.(*option.WireGuardEndpointOptions)
	if wg.System || len(wg.Peers) != 1 || wg.Peers[0].Address != "wg.example.net" || len(wg.Peers[0].AllowedIPs) != 2 ||
		len(wg.Address) != 2 || wg.AmneziaWG != nil {
		t.Errorf("endpoint %+v", wg)
	}
	awg := wireGuardServer()
	awg.Amnezia = &AmneziaWG{Jc: 4, Jmin: 40, Jmax: 70, S1: 15, S2: 20, H1: "1", H2: "2", H3: "100-200", H4: "4"}
	options = checkedOnly(t, awg)
	if a := options.Endpoints[0].Options.(*option.WireGuardEndpointOptions).AmneziaWG; a == nil || a.Jc != 4 || a.H3 != "100-200" {
		t.Errorf("AmneziaWG lost: %+v", a)
	}

	shortKey, noAddress, badPrefix, reserved, jmin, header := wireGuardServer(), wireGuardServer(), wireGuardServer(),
		wireGuardServer(), wireGuardServer(), wireGuardServer()
	shortKey.PeerPublicKey = base64.StdEncoding.EncodeToString([]byte("short"))
	noAddress.Address = nil
	badPrefix.Address = []string{"10.7.0.2"}
	reserved.Reserved = []uint8{1}
	jmin.Amnezia = &AmneziaWG{Jc: 3, Jmin: 80, Jmax: 40}
	header.Amnezia = &AmneziaWG{H1: "9-1"}
	checkCheckedRefusals(t, []refusal{
		{"short key", shortKey, CodePassword, "peer.public_key"},
		{"no private key", WireGuardServer{Host: "192.0.2.5", Port: 51820, PeerPublicKey: testWGKey(2), Address: []string{"10.0.0.2/32"}}, CodePassword, "private_key"},
		{"no address", noAddress, CodeOption, "address"},
		{"address without a prefix length", badPrefix, CodeOption, "address"},
		{"reserved", reserved, CodeOption, "peer.reserved"},
		{"jmin above jmax", jmin, CodeConflict, "amnezia_wg.jmin"},
		{"header range", header, CodeOption, "amnezia_wg.h1"},
	})
}

func socksHop() SOCKSServer { return SOCKSServer{Host: "192.0.2.12", Port: 1081} }

// chainOf makes chain 100 of the given hops, in the order of the chain editor, as profiles 1, 2 and so on.
func chainOf(hops ...Server) ChainServer {
	chain := ChainServer{ID: 100, Profiles: map[int]Server{}}
	for i, hop := range hops {
		chain.Hops = append(chain.Hops, i+1)
		chain.Profiles[i+1] = hop
	}
	return chain
}

// A chain is built as Qt builds it: the exit is proxy, every hop detours into the one before it in the editor, and
// the first hop of the editor dials the network.
func TestChainPlans(t *testing.T) {
	options := checkedOnly(t, chainOf(socksHop(), wireGuardServer(), anyTLSServer()))
	tags := map[string]string{}
	for _, out := range options.Outbounds {
		tags[out.Tag] = out.Type + " > " + dialerDetour(out.Options)
	}
	for _, endpoint := range options.Endpoints {
		tags[endpoint.Tag] = endpoint.Type + " > " + endpoint.Options.(*option.WireGuardEndpointOptions).Detour
	}
	want := map[string]string{"proxy": "anytls > config-1", "config-1": "wireguard > config-2", "config-2": "socks > "}
	if len(tags) != len(want) {
		t.Fatalf("hops = %v, want %v", tags, want)
	}
	for tag, hop := range want {
		if tags[tag] != hop {
			t.Errorf("%s = %q, want %q", tag, tags[tag], hop)
		}
	}
	// One hop is a chain of one: the hop itself, tagged proxy, without a detour.
	single := checkedOnly(t, chainOf(socksHop()))
	if len(single.Outbounds) != 1 || single.Outbounds[0].Tag != tagProxy || dialerDetour(single.Outbounds[0].Options) != "" {
		t.Errorf("a chain of one: %+v", single.Outbounds)
	}
}

func dialerDetour(options any) string {
	if dialer, ok := options.(interface{ TakeDialerOptions() option.DialerOptions }); ok {
		return dialer.TakeDialerOptions().Detour
	}
	return "?"
}

func TestChainRefusals(t *testing.T) {
	missing := chainOf(socksHop())
	missing.Hops = append(missing.Hops, 7)
	self := chainOf(socksHop())
	self.Hops = append(self.Hops, 100)
	// 100 -> 2 -> 3 -> 100
	loop := chainOf(socksHop(), ChainServer{Hops: []int{3}}, ChainServer{Hops: []int{100}})
	nested := chainOf(socksHop(), ChainServer{Hops: []int{1}})
	nilHop := chainOf(socksHop())
	nilHop.Profiles[1] = nil
	badHop := chainOf(socksHop(), SOCKSServer{Host: "192.0.2.12", Port: 1081, Version: "6"})
	checkCheckedRefusals(t, []refusal{
		{"no hops", ChainServer{ID: 1}, CodeDependency, "hops"},
		{"missing dependency", missing, CodeDependency, "hops[1]"},
		{"nil dependency", nilHop, CodeDependency, "hops[0]"},
		{"chain is its own hop", self, CodeCycle, "hops"},
		{"cycle through dependencies", loop, CodeCycle, "hops"},
		{"chain in a chain", nested, CodeConflict, "hops[1]"},
		{"a hop's own refusal names the hop", badHop, CodeOption, "hops[1].version"},
	})
}

// The plan with a chain still writes a password with <, > and & as it is.
func TestRetagKeepsFieldsAndBytes(t *testing.T) {
	raw, err := retag(socksOutbound{Type: "socks", Tag: tagProxy, Server: "192.0.2.1", ServerPort: 1, Username: "u",
		Password: "<&>"}, "config-1", "config-2")
	if err != nil {
		t.Fatal(err)
	}
	want := `{"type":"socks","tag":"config-1","server":"192.0.2.1","server_port":1,"username":"u","password":"<&>","detour":"config-2"}`
	if string(raw) != want {
		t.Errorf("retag = %s\nwant    %s", raw, want)
	}
}

// Controls for the tests above: the same check refuses an endpoint with a broken key and a detour to no hop, so a
// passing plan says something.
func TestCheckConfigRefusesBrokenHops(t *testing.T) {
	endpoint := wireGuardEndpoint{Type: "wireguard", Tag: tagProxy, Address: []string{"10.7.0.2/32"}, PrivateKey: "bogus",
		Peers: []wireGuardPeer{{Address: "192.0.2.5", Port: 51820, PublicKey: testWGKey(2), AllowedIPs: []string{"0.0.0.0/0"}}}}
	plan, err := proxyOnlyConfig(nil, []any{endpoint}, localPort).marshal()
	if err != nil {
		t.Fatal(err)
	}
	if err := boxmain.Check(plan); err == nil {
		t.Error("CheckConfig took a WireGuard endpoint with a broken key")
	} else if strings.Contains(err.Error(), "not included in this build") {
		t.Logf("the WireGuard control needs with_wireguard: %v", err)
	}
	hop, err := retag(socksOutbound{Type: "socks", Tag: tagProxy, Server: "192.0.2.12", ServerPort: 1081}, tagProxy, "config-9")
	if err != nil {
		t.Fatal(err)
	}
	if plan, err = proxyOnlyConfig([]any{hop}, nil, localPort).marshal(); err != nil {
		t.Fatal(err)
	}
	if err := boxmain.Check(plan); err == nil {
		t.Error("CheckConfig took a detour to no hop")
	}
}
