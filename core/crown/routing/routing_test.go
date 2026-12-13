package routing

import (
	"strconv"
	"strings"
	"testing"
)

// minimal is a valid list with one group, a service by rule set and one by process name.
const minimal = `{
  "version": 3,
  "groups": [{"id": "games", "title": "Популярные игры", "subtitle": "по имени процесса"}],
  "services": [
    {"id": "steam", "title": "Steam", "default": "direct",
     "rules": [{"ruleSets": [{"source": "metacubex", "name": "steam"}]}]},
    {"id": "cs2", "group": "games", "title": "Counter-Strike 2", "default": "direct",
     "rules": [{"processes": {"windows": ["cs2.exe"], "linux": ["cs2"]}}]},
    {"id": "twitch", "title": "Twitch", "subtitle": "Видео напрямую", "default": "direct",
     "rules": [
       {"ruleSets": [{"source": "roscomvpn", "name": "twitch-ads"}], "direction": "vpn"},
       {"ruleSets": [{"source": "roscomvpn", "name": "twitch"}]}
     ]}
  ]
}`

func mustParse(t *testing.T, text string) List {
	t.Helper()
	list, err := Parse([]byte(text))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return list
}

func TestParse(t *testing.T) {
	list := mustParse(t, minimal)
	if list.Version != 3 || len(list.Groups) != 1 || len(list.Services) != 3 {
		t.Fatalf("got version %d, %d groups, %d services", list.Version, len(list.Groups), len(list.Services))
	}
	if g := list.Groups[0]; g.ID != "games" || g.Title != "Популярные игры" || g.Subtitle != "по имени процесса" {
		t.Errorf("group: %+v", g)
	}
	steam := list.Services[0]
	if steam.ID != "steam" || steam.Group != "" || steam.Default != Direct || len(steam.Rules) != 1 {
		t.Fatalf("steam: %+v", steam)
	}
	set := steam.Rules[0].RuleSets[0]
	if set.ListName() != "geosite-steam" ||
		set.URL() != "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/steam.srs" {
		t.Errorf("steam rule set: %q %q", set.ListName(), set.URL())
	}
	cs2 := list.Services[1]
	if cs2.Group != "games" || strings.Join(cs2.Rules[0].Processes.For(Windows), ",") != "cs2.exe" ||
		strings.Join(cs2.Rules[0].Processes.For(Linux), ",") != "cs2" || cs2.Rules[0].Processes.For(MacOS) != nil {
		t.Errorf("cs2: %+v", cs2)
	}
	twitch := list.Services[2]
	ads, video := twitch.Rules[0], twitch.Rules[1]
	if ads.RuleSets[0].ListName() != "" ||
		ads.RuleSets[0].URL() != "https://raw.githubusercontent.com/hydraponique/roscomvpn-geosite/release/sing-box/twitch-ads.srs" {
		t.Errorf("twitch-ads: %q %q", ads.RuleSets[0].ListName(), ads.RuleSets[0].URL())
	}
	// twitch-ads always goes through the VPN and stands first; twitch follows the switch.
	if ads.DirectionFor(Direct) != VPN || ads.DirectionFor(VPN) != VPN {
		t.Errorf("twitch-ads must stay on the VPN")
	}
	if video.DirectionFor(Direct) != Direct || video.DirectionFor(VPN) != VPN {
		t.Errorf("twitch must follow the switch")
	}
}

func TestParseKeepsOnceAndTrims(t *testing.T) {
	list := mustParse(t, `{"version": 1, "services": [{"id": "a", "title": "  A  ", "default": "vpn",
	  "rules": [{"ruleSets": [{"source": "metacubex", "name": "x"}, {"source": "metacubex", "name": "x"}]},
	             {"processes": {"windows": ["a.exe", "a.exe"]}}]}]}`)
	service := list.Services[0]
	if service.Title != "A" || len(service.Rules[0].RuleSets) != 1 || len(service.Rules[1].Processes.Windows) != 1 {
		t.Errorf("got %+v", service)
	}
	if len(list.Groups) != 0 {
		t.Errorf("groups: %+v", list.Groups)
	}
}

// replace makes a variant of minimal: the one occurrence of old becomes new.
func replace(t *testing.T, old, new string) string {
	t.Helper()
	if strings.Count(minimal, old) != 1 {
		t.Fatalf("%q is not in minimal exactly once", old)
	}
	return strings.Replace(minimal, old, new, 1)
}

func TestParseRefusesDamaged(t *testing.T) {
	for name, text := range map[string]string{
		"empty":         ``,
		"cut":           minimal[:len(minimal)/2],
		"not object":    `[1, 2]`,
		"two values":    minimal + ` {}`,
		"stray brace":   minimal + ` }`,
		"stray bracket": minimal + ` ]`,
		"html":          `<html>404</html>`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Parse([]byte(text)); err == nil {
				t.Errorf("accepted")
			}
		})
	}
}

func TestParseRefusesInvalid(t *testing.T) {
	cases := map[string]string{
		"no version":              replace(t, `"version": 3,`, ``),
		"version zero":            replace(t, `"version": 3`, `"version": 0`),
		"version fraction":        replace(t, `"version": 3`, `"version": 3.5`),
		"version string":          replace(t, `"version": 3`, `"version": "3"`),
		"version too big":         replace(t, `"version": 3`, `"version": 4294967296`),
		"unknown root key":        replace(t, `"version": 3,`, `"version": 3, "dns": {},`),
		"no services":             `{"version": 1, "services": []}`,
		"services missing":        `{"version": 1}`,
		"repeated service":        replace(t, `"id": "cs2"`, `"id": "steam"`),
		"bad service id":          replace(t, `"id": "cs2"`, `"id": "CS 2"`),
		"unknown group":           replace(t, `"group": "games"`, `"group": "other"`),
		"repeated group":          replace(t, `"groups": [{"id": "games", "title": "Популярные игры", "subtitle": "по имени процесса"}]`, `"groups": [{"id": "games", "title": "a"}, {"id": "games", "title": "b"}]`),
		"group without title":     replace(t, `"title": "Популярные игры", `, ``),
		"service without title":   replace(t, `"title": "Steam", `, ``),
		"blank title":             replace(t, `"title": "Steam"`, `"title": "   "`),
		"long title":              replace(t, `"title": "Steam"`, `"title": "`+strings.Repeat("я", MaxTitleLength+1)+`"`),
		"control in title":        replace(t, `"title": "Steam"`, `"title": "St\neam"`),
		"format char in title":    replace(t, `"title": "Steam"`, `"title": "St\u202eeam"`),
		"rule sets and processes": replace(t, `{"processes": {"windows": ["cs2.exe"], "linux": ["cs2"]}}`, `{"ruleSets": [{"source": "metacubex", "name": "steam"}], "processes": {"windows": ["cs2.exe"]}}`),
		"no default":              replace(t, `"title": "Steam", "default": "direct",`, `"title": "Steam",`),
		"bad default":             replace(t, `"title": "Steam", "default": "direct"`, `"title": "Steam", "default": "block"`),
		"bad fixed direction":     replace(t, `"direction": "vpn"`, `"direction": "reject"`),
		"no rules":                replace(t, `"rules": [{"ruleSets": [{"source": "metacubex", "name": "steam"}]}]`, `"rules": []`),
		"empty rule":              replace(t, `"rules": [{"ruleSets": [{"source": "metacubex", "name": "steam"}]}]`, `"rules": [{}]`),
		"empty rule sets":         replace(t, `[{"source": "metacubex", "name": "steam"}]`, `[]`),
		"empty processes":         replace(t, `{"windows": ["cs2.exe"], "linux": ["cs2"]}`, `{}`),
		// What the list may add: only rules to direct or VPN by rule sets of allowed sources and process names.
		"source not allowed":   replace(t, `"source": "metacubex"`, `"source": "example"`),
		"rule set by url":      replace(t, `"name": "steam"`, `"name": "https://example.org/x.srs"`),
		"rule set path":        replace(t, `"name": "steam"`, `"name": "../geoip/ru"`),
		"rule set query":       replace(t, `"name": "steam"`, `"name": "steam?x=1"`),
		"rule set url key":     replace(t, `{"source": "metacubex", "name": "steam"}`, `{"source": "metacubex", "name": "steam", "url": "https://example.org/x.srs"}`),
		"outbound in rule":     replace(t, `"direction": "vpn"`, `"direction": "vpn", "outbound": "my-server"`),
		"domain in rule":       replace(t, `{"ruleSets": [{"source": "metacubex", "name": "steam"}]}`, `{"ruleSets": [{"source": "metacubex", "name": "steam"}], "domain": ["example.org"]}`),
		"ip in rule":           replace(t, `{"ruleSets": [{"source": "metacubex", "name": "steam"}]}`, `{"ip_cidr": ["0.0.0.0/0"]}`),
		"process path":         replace(t, `"cs2.exe"`, `"C:\\Games\\cs2.exe"`),
		"process slash":        replace(t, `["cs2"]`, `["/usr/bin/cs2"]`),
		"process not exe":      replace(t, `"cs2.exe"`, `"cs2"`),
		"shared host javaw":    replace(t, `"cs2.exe"`, `"javaw.exe"`),
		"shared host launcher": replace(t, `"cs2.exe"`, `"Launcher.exe"`),
		"shared host wine":     replace(t, `["cs2"]`, `["wine64-preloader"]`),
		"process unknown os":   replace(t, `"linux": ["cs2"]`, `"android": ["cs2"]`),
		"process not string":   replace(t, `["cs2"]`, `[2]`),
		"process blank":        replace(t, `["cs2"]`, `[" cs2"]`),
	}
	for name, text := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Parse([]byte(text)); err == nil {
				t.Errorf("accepted:\n%s", text)
			}
		})
	}
}

func TestParseRefusesOverLimits(t *testing.T) {
	var services []string
	for i := 0; i <= MaxServices; i++ {
		services = append(services, `{"id": "s`+strconv.Itoa(i)+`", "title": "S", "default": "vpn", "rules": [{"ruleSets": [{"source": "metacubex", "name": "x"}]}]}`)
	}
	if _, err := Parse([]byte(`{"version": 1, "services": [` + strings.Join(services, ",") + `]}`)); err == nil {
		t.Errorf("accepted %d services", len(services))
	}
	if _, err := Parse([]byte(`{"version": 1, "services": [` + strings.Join(services[:MaxServices], ",") + `]}`)); err != nil {
		t.Errorf("refused %d services: %v", MaxServices, err)
	}
	var rules []string
	for i := 0; i <= MaxRulesPerService; i++ {
		rules = append(rules, `{"ruleSets": [{"source": "metacubex", "name": "x`+strconv.Itoa(i)+`"}]}`)
	}
	if _, err := Parse([]byte(`{"version": 1, "services": [{"id": "a", "title": "A", "default": "vpn", "rules": [` + strings.Join(rules, ",") + `]}]}`)); err == nil {
		t.Errorf("accepted %d rules", len(rules))
	}
}

func TestErrorsClipNetworkText(t *testing.T) {
	long := strings.Repeat("x", 10000)
	_, err := Parse([]byte(replace(t, `"source": "metacubex"`, `"source": "`+long+`"`)))
	if err == nil || len(err.Error()) > 300 {
		t.Errorf("error: %v", err)
	}
}

func TestIsProcessName(t *testing.T) {
	for _, tc := range []struct {
		name    string
		windows bool
		want    bool
	}{
		{"cs2.exe", true, true},
		{"VALORANT-Win64-Shipping.exe", true, true},
		{"CS2.EXE", true, true},
		{"cs2", false, true},
		{"Dota 2", false, true},
		{"cs2", true, false},
		{"", false, false},
		{".", false, false},
		{"..", false, false},
		{"a/b", false, false},
		{`a\b.exe`, true, false},
		{"c:x.exe", true, false},
		{"a\x00b", false, false},
		{"python3.12", false, false},
		{"java", false, false},
		{"svchost.exe", true, false},
		{"launcher.exe", true, false},
		{"wineserver", false, false},
		{"mDNSResponder", false, false},
		{"systemd-resolved", false, false},
		{"vmmem.exe", true, false},
		{"wslhost.exe", true, false},
		{"qemu-system-x86_64", false, false},
		{"chrome.exe", true, false},
		{"Google Chrome Helper", false, false},
		{"Google Chrome Helper (Renderer)", false, false},
		{"Microsoft Edge", false, false},
		{"Brave Browser", false, false},
		{"chromium-browser", false, false},
		{"firefox-bin", false, false},
		{"Update.exe", true, false},
		{"ssh", false, false},
		{"sshd-session", false, false},
		{"putty.exe", true, false},
		{"cloudflared", false, false},
		{"qemu-x86_64", false, false},
		{"RuntimeBroker.exe", true, false},
		{"r5apex.exe", true, true},
		{"aces.exe", true, true},
		{"QtWebEngineProcess.exe", true, false},
		{"ld-linux-x86-64.so.2", false, false},
		{"cs2\u200b.exe", true, false},
		{strings.Repeat("a", MaxProcessNameLength-4) + ".exe", true, true},
		{strings.Repeat("a", MaxProcessNameLength) + ".exe", true, false},
	} {
		if got := IsProcessName(tc.name, tc.windows); got != tc.want {
			t.Errorf("IsProcessName(%q, %v) = %v, want %v", tc.name, tc.windows, got, tc.want)
		}
	}
}

func TestForOS(t *testing.T) {
	list := mustParse(t, minimal)
	mac := list.ForOS(MacOS)
	// The game has no macOS name: it and its group disappear there; rule sets stay on every OS.
	if len(mac.Services) != 2 || mac.Services[0].ID != "steam" || mac.Services[1].ID != "twitch" || len(mac.Groups) != 0 {
		t.Errorf("macOS: %+v", mac)
	}
	linux := list.ForOS(Linux)
	if len(linux.Services) != 3 || len(linux.Groups) != 1 {
		t.Fatalf("linux: %+v", linux)
	}
	if p := linux.Services[1].Rules[0].Processes; strings.Join(p.Linux, ",") != "cs2" || p.Windows != nil {
		t.Errorf("linux processes: %+v", p)
	}
	if mac.Version != list.Version || linux.Services[2].Rules[0].Fixed != VPN {
		t.Errorf("version or fixed direction lost")
	}
	// ForOS leaves the list it was called on alone.
	linux.Services[0].Rules[0].RuleSets[0].Name = "changed"
	if list.Services[0].Rules[0].RuleSets[0].Name != "steam" {
		t.Errorf("ForOS shares rule sets with its list")
	}
}

func TestBundled(t *testing.T) {
	list := Bundled()
	if list.Version < 1 || len(list.Services) == 0 {
		t.Fatalf("bundled: %+v", list)
	}
	byID := map[string]Service{}
	for _, service := range list.Services {
		byID[service.ID] = service
	}
	// The draft of #161: games and launchers go direct; Discord, Telegram and AI through the VPN; Twitch direct with its
	// service addresses always through the VPN, above the rest of Twitch. Roblox is not in the list.
	for id, want := range map[string]Direction{"steam": Direct, "cs2": Direct, "discord": VPN, "telegram": VPN, "ai": VPN, "twitch": Direct} {
		if got := byID[id].Default; got != want {
			t.Errorf("%s: default %q, want %q", id, got, want)
		}
	}
	if _, ok := byID["roblox"]; ok {
		t.Errorf("roblox is in the list")
	}
	twitch := byID["twitch"]
	if len(twitch.Rules) != 2 || twitch.Rules[0].Fixed != VPN || twitch.Rules[0].RuleSets[0].Name != "twitch-ads" ||
		twitch.Rules[1].Fixed != "" || twitch.Rules[1].RuleSets[0].Source != "roscomvpn" {
		t.Errorf("twitch: %+v", twitch)
	}
	// The list names follow srslist.h: geosite-<name> points to .../geosite/<name>.srs of MetaCubeX. Whether a build's
	// srslist.h has a name is the client's to check; it falls back to the URL.
	for _, service := range list.Services {
		for _, rule := range service.Rules {
			for _, set := range rule.RuleSets {
				if set.Source == "metacubex" && (set.ListName() != "geosite-"+set.Name ||
					set.URL() != "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/"+set.Name+".srs") {
					t.Errorf("%s: %q %q", service.ID, set.ListName(), set.URL())
				}
			}
		}
	}
	// Bundled hands out copies.
	list.Services[0].Rules[0].RuleSets[0].Name = "changed"
	if Bundled().Services[0].Rules[0].RuleSets[0].Name == "changed" {
		t.Errorf("Bundled shares its lists")
	}
}

func TestBundledWorksOnEveryOS(t *testing.T) {
	for _, goos := range []string{Windows, Linux, MacOS} {
		if list := Bundled().ForOS(goos); len(list.Services) == 0 {
			t.Errorf("%s: no services", goos)
		}
	}
}

func TestChoose(t *testing.T) {
	bundled := List{Version: 2}
	if got := Choose(bundled, nil); got.Version != 2 {
		t.Errorf("no stored: %d", got.Version)
	}
	if got := Choose(bundled, &List{Version: 2}); got.Version != 2 || got.Services != nil {
		t.Errorf("same version must keep the bundled copy")
	}
	if got := Choose(bundled, &List{Version: 3}); got.Version != 3 {
		t.Errorf("newer stored: %d", got.Version)
	}
	if got := Choose(bundled, &List{Version: 1}); got.Version != 2 {
		t.Errorf("older stored: %d", got.Version)
	}
}
