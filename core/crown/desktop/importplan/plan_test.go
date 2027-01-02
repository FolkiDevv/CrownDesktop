package importplan

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"strings"
	"testing"

	"ThroneCore/crown/desktop/catalog"
	"ThroneCore/crown/subscription"
)

const (
	socks  = "socks5://user:synthetic@proxy.example.test:1080#Node"
	native = `{"type":"socks","tag":"Local","server":"one.example.test","server_port":1080,"version":"5"}`
	target = "https://panel.example.test/path?token=a+b%2Fc&z=2"
)

func encoded(text string) string { return base64.RawURLEncoding.EncodeToString([]byte(text)) }

func TestLocalSources(t *testing.T) {
	for _, source := range []subscription.Source{subscription.SourceText, subscription.SourceFile, subscription.SourceQR, subscription.SourceDrop} {
		for i, raw := range []string{
			target, "crown://addsub/" + target + "#Group", "throne://addsub/" + encoded(target+"#Group"),
			"clash://install-config?url=" + target, "hiddify://import/" + target + "#Group",
			"other://subscription?url=https%3A%2F%2Fpanel.example.test%2Fpath%3Ftoken%3Da%2Bb%252Fc%26z%3D2",
			"happ://add/" + target, "streisand://import/" + target,
		} {
			p := Classify("\ufeff"+raw+"\r\n", source)
			if p.Kind != subscription.PlanSubscription || p.Source != source || p.URL != target ||
				p.Host != "panel.example.test" || len(p.Entries) != 0 || p.Reason != "" {
				t.Errorf("source %d subscription %d: kind %d reason %q", source, i, p.Kind, p.Reason)
			}
		}

		for i, raw := range []string{
			socks, "http://user:synthetic@proxy.example.test:8080", native, "vpn://" + encoded(native),
			"crown://add/" + encoded(native), "throne://add/" + encoded(native), "json://socks#" + encoded(native),
			encoded(native), encoded(socks), "# metadata\r\n" + socks,
			`{"outbounds":[{"type":"direct"},` + native + `]}`,
			`{"version":1,"servers":[{"remarks":"DE","server":"a.example.test","server_port":443,"method":"aes-128-gcm","password":"synthetic"}]}`,
			"proxies:\n - {name: Test, type: socks5, server: a.example.test, port: 1080}",
			`{"proxies":[{"type":"socks5","name":"Test","server":"a.example.test","port":1080}]}`,
		} {
			p := Classify("\ufeff"+raw+"\r\n", source)
			if p.Kind != subscription.PlanServers || p.Source != source || p.URL != "" || p.Host != "" ||
				len(p.Entries) != 1 || Unavailable(p) != 0 {
				t.Errorf("source %d server %d: kind %d reason %q count %d unavailable %d", source, i, p.Kind, p.Reason, len(p.Entries), Unavailable(p))
			}
		}
	}
}

func TestRefusalsAreAtomicAndRedacted(t *testing.T) {
	for i, raw := range []string{
		"SHOW", "TRAY", "QUIT", "file:///private", "data://import/" + target, "happ://crypt5/private",
		"happ://add?name=private#&url=" + target, "file://add/" + target, "happ://import/ftp://private",
		"crown://exec/private", "warp://private", "throne://addsub/" + encoded("file:///private"),
		"throne://route/private", "crown://remoteroute/private", "throne://route@add/private",
		"unknown://private", "ss://private", "socks://", "socks://private:90000", "json://socks#***",
		"crown://add/" + encoded(`{"type":"extracore","path":"private"}`),
		"throne://add/" + encoded(`{"outbounds":[`+native+`]}`), "json://#" + encoded(`{"type":"chain"}`),
		`{"type":"custom","command":"private"}`, `{"type":"direct"}`, `{"type":"socks","type":"direct"}`,
		`{"type":"socks"}`, `{"type":"wireguard"}`, `{"type":"wireguard","peers":[]}`,
		"client\nremote vpn.example.test 1194\nup private", "<AnyConnectProfile/>",
		socks + "\n" + target, target + "\r\n" + target, socks + "\ncrown://addsub/" + target,
		socks + "\nthrone://route/private", encoded(socks + "\nwarp://private"), "vpn://" + encoded(target),
		"vpn://" + encoded("crown://addsub/"+target), "vpn://" + encoded("vpn://"+encoded(socks)),
		socks + "\x00private", "\xff" + socks, strings.Repeat(" ", subscription.MaxTextBytes) + socks,
	} {
		p := Classify(raw, subscription.SourceText)
		if p.Kind != subscription.PlanRejected && p.Kind != subscription.PlanRoute && p.Kind != subscription.PlanNotRecognized ||
			p.Host != "" || p.URL != "" || p.Name != "" || len(p.Entries) != 0 || strings.Contains(p.Reason, "private") {
			t.Errorf("case %d: kind %d, refused plan retained data or was accepted", i, p.Kind)
		}
		var queue subscription.Queue
		if id, err := queue.Push(p); id != 0 || err != nil || queue.Len() != 0 {
			t.Errorf("case %d: refusal reached confirmation", i)
		}
	}
}

func TestExternalActivation(t *testing.T) {
	raw := "crown://addsub/" + target
	if p := Classify(raw, subscription.SourceLink); p.Kind != subscription.PlanSubscription || p.URL != target {
		t.Fatal("external subscription refused")
	}
	for i, s := range []string{socks, target, raw + "\r", raw + "\n" + socks, raw + "\x00", raw + strings.Repeat("x", 4096),
		"crown://add/" + encoded(native), "throne://addsub/" + encoded(target), "crown://addsub@other/" + target} {
		p := Classify(s, subscription.SourceLink)
		if p.Kind != subscription.PlanRejected {
			t.Errorf("case %d: unsupported activation entered queue", i)
		}
	}
	if Classify(socks, 999).Kind != subscription.PlanRejected {
		t.Fatal("unknown source")
	}
}

func wgConfig() string {
	return "# synthetic\r\n[Interface]\r\nPrivateKey = " + key(1) + "\r\nAddress=10.4.0.2\r\nAddress=fd01::2/128\r\n" +
		"Jc=4\r\nJmax=200\r\nH1=100-200\r\n[Peer]\r\nPublicKey=" + key(2) + "\r\n" +
		"Endpoint = [2001:db8::1]:51820\r\nAllowedIPs=0.0.0.0/0, ::/0\r\nPersistentKeepalive=25\r\nReserved=1,2,3"
}

func key(b byte) string { return base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{b}, 32)) }

func compressed(t *testing.T, s string, n int) string {
	t.Helper()
	var data bytes.Buffer
	if err := binary.Write(&data, binary.BigEndian, uint32(n)); err != nil {
		t.Fatal(err)
	}
	z := zlib.NewWriter(&data)
	if _, err := z.Write([]byte(s)); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return "vpn://" + encoded(data.String())
}

func TestWireGuardStorageOnly(t *testing.T) {
	ini := wgConfig()
	link := "wg://wg.example.test:51820?private_key=" + key(1) + "&peer_pk=" + key(2) + "&local_address=10.4.0.2%2F32"
	for i, raw := range []string{ini, encoded(ini), "vpn://" + encoded(ini), compressed(t, ini, len(ini)), link, strings.Replace(link, "wg:", "amneziawg:", 1)} {
		p := Classify(raw, subscription.SourceFile)
		if len(p.Entries) != 1 || Unavailable(p) != 1 || p.Kind != subscription.PlanServers {
			t.Fatalf("case %d: kind %d reason %q", i, p.Kind, p.Reason)
		}
		e := p.Entries[0]
		if e.Check().Available() || e.Launchable() || e.Reason != subscription.ReasonCheckedOnly {
			t.Fatal("checked-only WireGuard became runnable")
		}
		if kind, projection, ok := catalog.ImportedOutbound(e); ok || kind != "unavailable" || strings.Contains(projection, key(1)) {
			t.Fatal("unsafe storage projection")
		}
		if i < 4 && vpnText(strings.TrimPrefix(e.Raw, "vpn://")) != ini {
			t.Fatal("INI not preserved")
		}
	}
	for i, raw := range []string{strings.Replace(ini, key(1), "private", 1), strings.Replace(ini, key(2), "", 1),
		ini + "\nPostUp=private", ini + "\n[Peer]", ini + "\nEndpoint=bad", strings.Replace(ini, "51820", "65536", 1),
		strings.Replace(ini, "Jc=4", "Jc=999", 1), "wg://bad", link + "&pk=" + key(3),
		compressed(t, ini, len(ini)-1), compressed(t, ini, subscription.MaxTextBytes+1)} {
		if p := Classify(raw, subscription.SourceDrop); p.Kind != subscription.PlanRejected {
			t.Errorf("invalid WG %d accepted", i)
		}
	}
}

func TestConfirmedLocalAdditionRetainsSelection(t *testing.T) {
	ctx := t.Context()
	store := new(subscription.MemoryStore)
	u := subscription.Updater{Store: store}
	group, ids, err := u.AddServers(ctx, Classify(socks, subscription.SourceText))
	if err != nil || len(ids) != 1 || u.Select(ctx, group, ids[0]) != nil {
		t.Fatal("synthetic setup")
	}
	var q subscription.Queue
	before, _ := store.Load(ctx)
	first, _ := q.Push(Classify(target, subscription.SourceQR))
	second, _ := q.Push(Classify(wgConfig(), subscription.SourceFile))
	q.Resolve(first) // decline the subscription
	after, _ := store.Load(ctx)
	a, _ := json.Marshal(before)
	b, _ := json.Marshal(after)
	if !bytes.Equal(a, b) || q.Len() != 1 {
		t.Fatal("cancel changed state")
	}
	plan, ok := q.Resolve(second)
	if !ok {
		t.Fatal("missing second plan")
	}
	if _, ok := q.Resolve(second); ok {
		t.Fatal("double confirmation")
	}
	for _, p := range []subscription.Plan{plan, plan, Classify(strings.Replace(wgConfig(), key(2), key(3), 1), subscription.SourceDrop)} {
		if _, _, err := u.AddServers(ctx, p); err != nil {
			t.Fatal("storage failure")
		}
	}
	state, _ := store.Load(ctx)
	if g := state.Group(group); g == nil || len(g.Records) != 3 || g.Selected != ids[0] || g.Records[1].Check().Available() {
		t.Fatal("selection, duplicate or disabled row changed")
	}
}

func TestWireGuardDocuments(t *testing.T) {
	endpoint := `{"type":"wireguard","tag":"WG","private_key":"` + key(1) + `","address":["10.0.0.1/32"],"peers":[{"address":"peer.example.test","port":51820,"public_key":"` + key(2) + `","reserved":[1,2,3]}]}`
	clash := "proxies:\n - { name: WG, type: wireguard, server: peer.example.test, port: 51820, private-key: '" + key(1) + "', public-key: '" + key(2) + "', ip: 10.1.0.2 }"
	for i, raw := range []string{clash, endpoint, "crown://add/" + encoded(endpoint), `{"outbounds":[` + native + `],"endpoints":[` + endpoint + `]}`} {
		p := Classify(raw, subscription.SourceDrop)
		if p.Kind != subscription.PlanServers || Unavailable(p) != 1 || i == 3 && len(p.Entries) != 2 {
			t.Errorf("document %d kind %d reason %q", i, p.Kind, p.Reason)
		}
		if Classify(strings.Replace(raw, key(1), "private", 1), subscription.SourceQR).Kind == subscription.PlanServers && i != 2 {
			t.Error("invalid key accepted")
		}
	}
}

func TestVPNContainer(t *testing.T) {
	ini := wgConfig()
	for _, config := range []any{ini, map[string]any{"config": ini, "mtu": 1390}, func() string {
		b, _ := json.Marshal(map[string]string{"config": ini, "mtu": "1390"})
		return string(b)
	}()} {
		b, err := json.Marshal(map[string]any{"containers": []any{map[string]any{
			"container": "amnezia-awg", "awg": map[string]any{"last_config": config},
		}}})
		if err != nil {
			t.Fatal("marshal")
		}
		p := Classify(compressed(t, string(b), len(b)), subscription.SourceQR)
		if len(p.Entries) != 1 || Unavailable(p) != 1 {
			t.Fatalf("container rejected: %q", p.Reason)
		}
		got := vpnText(strings.TrimPrefix(p.Entries[0].Raw, "vpn://"))
		if config != ini && !strings.Contains(got, "MTU = 1390") {
			t.Fatal("missing exported MTU")
		}
	}
}

func TestMixedList(t *testing.T) {
	raw := "ss://YWVzLTEyOC1nY206cGFzcw@one.example.test:4888#DE\r\n" + socks + "\nssh://user@other.example.test:22#Other"
	p := Classify(raw, subscription.SourceText)
	if p.Kind != subscription.PlanServers || len(p.Entries) != 3 || Unavailable(p) != 1 {
		t.Fatal("lost available or storage-only records")
	}
	for _, entry := range p.Entries[:2] {
		if !entry.Check().Available() {
			t.Fatal("available record disabled")
		}
	}
}

func TestClashMarkerInLinks(t *testing.T) {
	const base = "socks5://user:synthetic@proxy.example.test:1080"
	const literal = base + "#proxies:EU"
	const escaped = base + "#proxies%3AEU"
	const other = "socks4a://other.example.test:1081#West"
	for _, source := range []subscription.Source{subscription.SourceText, subscription.SourceQR, subscription.SourceFile, subscription.SourceDrop} {
		for i, tc := range []struct {
			raw  string
			want []string
		}{
			{literal, []string{literal}},
			{escaped, []string{escaped}},
			{literal + "\n" + other, []string{literal, other}},
			{other + "\r\n# metadata\r\n" + literal, []string{other, literal}},
		} {
			p := Classify(tc.raw, source)
			if p.Kind != subscription.PlanServers || p.Source != source || p.URL != "" ||
				len(p.Entries) != len(tc.want) || Unavailable(p) != 0 {
				t.Errorf("source %d case %d: unexpected preview kind %d count %d", source, i, p.Kind, len(p.Entries))
				continue
			}
			for j, e := range p.Entries {
				if e.Raw != tc.want[j] || !e.Check().Available() || tc.want[j] != other && e.Name != "proxies:EU" {
					t.Errorf("source %d case %d: changed row %d", source, i, j)
				}
			}
		}
	}
	if Classify(literal, subscription.SourceLink).Kind != subscription.PlanRejected {
		t.Fatal("local link accepted as external activation")
	}
}

func TestClashDocumentWithLinks(t *testing.T) {
	const header = "proxy-providers:\n  example:\n    url: https://provider.example.test/list\n"
	const yaml = "proxies:\n  - {name: West, type: socks5, server: west.example.test, port: 1081}"
	p := Classify(header+yaml, subscription.SourceFile)
	if p.Kind != subscription.PlanServers || p.URL != "" || len(p.Entries) != 1 || p.Entries[0].Scheme != "clash" || Unavailable(p) != 0 {
		t.Fatal("did not preserve the whole Clash document")
	}
	for i, raw := range []string{
		"proxies: [", "proxies: EU", "proxies: [\n" + socks, socks + "\n" + yaml, yaml + "\n" + socks,
		"proxies:\n  - " + socks, header + "proxies: [\n" + socks, "proxies: [" + socks,
		"# proxies:\n" + socks,
	} {
		p := Classify(raw, subscription.SourceText)
		if p.Kind != subscription.PlanRejected || p.Reason != subscription.ReasonFormat || len(p.Entries) != 0 || p.URL != "" {
			t.Errorf("case %d: malformed or mixed document escaped rejection", i)
		}
	}
}
