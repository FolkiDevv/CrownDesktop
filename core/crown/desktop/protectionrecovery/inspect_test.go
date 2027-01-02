package protectionrecovery

import (
	"strings"
	"testing"
)

func TestInspection(t *testing.T) {
	const base = `[{"ifname":"lo","ifindex":1,"addr_info":[]}`
	const link = `,{"ifname":"throne-tun","ifindex":3,"flags":["UP"],"mtu":1500,"linkinfo":{"info_kind":"tun"},"addr_info":[{"local":"172.19.0.1","prefixlen":24}]}]`
	const route = `[{"dst":"1.0.0.0/8","table":2022,"dev":"throne-tun"}]`
	const redirect = `{"nftables":[{"table":{"name":"sing-box","family":"inet","handle":7}},{"chain":{"name":"output","table":"sing-box","family":"inet","handle":1}},{"rule":{"chain":"output","family":"inet","table":"sing-box","handle":2,"expr":[{"redirect":{"port":2345}}]}}]}`
	fixtures := map[string]string{
		"addr": base + link, "-4": route, "-6": "[]",
		"dns":           "Global: 192.0.2.3\nLink 3 (throne-tun): 172.19.0.2\n",
		"domain":        "Global:\nLink 3 (throne-tun): ~.\n",
		"default-route": "Global:\nLink 3 (throne-tun): yes\n",
		"nft":           redirect,
	}
	read := func(name string, args ...string) ([]byte, error) {
		key := args[0]
		if name == ipTool {
			key = args[2]
		}
		if name == nftTool {
			key = "nft"
		}
		return []byte(fixtures[key]), nil
	}
	inspect := func() (snapshot, error) { return inspectTools(read, Plan{MTU: 1500}, 0, [8]digest{}, digest{1}) }
	s, err := inspect()
	if err != nil || !s.DNS || s.Link != 3 || s.Routes == (digest{}) || s.Redirect.Handle != 7 {
		t.Fatalf("incomplete readback: %v", err)
	}
	for key, replacement := range map[string]string{
		"addr":   strings.Replace(base+link, "1500", "9000", 1),
		"dns":    strings.Replace(fixtures["dns"], "172.19.0.2", "172.19.0.1", 1),
		"domain": strings.Replace(fixtures["domain"], "Link 3", "Link 4", 1),
		"-4":     strings.Replace(route, "throne-tun", "other", 1),
		"-6":     "null",
		"nft":    strings.Replace(redirect, `"handle":7`, `"handle":7,"handle":8`, 1),
	} {
		prev := fixtures[key]
		fixtures[key] = replacement
		if _, err := inspect(); err == nil {
			t.Errorf("%s accepted", key)
		}
		fixtures[key] = prev
	}
	fixtures["nft"] = strings.Replace(redirect, `"handle":7`, `"handle":8`, 1)
	changed, err := inspect()
	if err != nil || changed.Redirect.Shape != s.Redirect.Shape || changed.Redirect.Exact == s.Redirect.Exact {
		t.Fatal("handle replacement")
	}
	fixtures["nft"] = `{"nftables":[]}`
	fixtures["addr"] = base + "]"
	fixtures["-4"] = "[]"
	for _, key := range []string{"dns", "domain", "default-route"} {
		first, _, _ := strings.Cut(fixtures[key], "\n")
		fixtures[key] = first + "\n"
	}
	clean, err := inspect()
	if err != nil || clean != (snapshot{Foreign: s.Foreign}) {
		t.Fatal("baseline does not match")
	}
}

func TestForeignFirewall(t *testing.T) {
	for _, raw := range []string{
		`{"nftables":[{"table":{"name":"throne-guard-21","family":"inet","handle":12}}]}`,
		`{"nftables":[{"table":{"name":"sing-box_probe","family":"inet","handle":12}}]}`,
		`{"nftables":[{"table":{"name":"sing-box","family":"ip","handle":12}}]}`,
		`{"nftables":[{"chain":{"table":"sing-box","family":"inet","handle":12}}]}`,
		`{"nftables":[],"nftables":[]}`, `{}`, `null`,
	} {
		if _, err := firewall([]byte(raw), 22, &snapshot{}); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
}
