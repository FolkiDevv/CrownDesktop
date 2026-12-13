// Package routing holds the list of «Сервисы маршрутизации» (ADR 0007, ADR 0008): ready rules with a «Напрямую» /
// «Через VPN» switch and a default, each made of rule sets (geosite) or, for games, process names. The core embeds a
// copy (services.json); a newer copy is downloaded from the raw URL of this very file on the main branch, so the list
// can change without a release, as the check configuration does (core/crown/checkconfig).
//
// A list is data from the network that turns into routing rules without asking the user, so Parse lets it hold
// nothing but rules to «Напрямую» or «Через VPN» by rule sets of the sources in Sources and by plain process names.
// It names a rule set by source and name, never by address: the address is built here.
//
// The client builds the «Умный» profile from the list (FolkiDevv/CrownDesktop#163) and shows it in «Маршрутизация»
// (#164); it reads the list for its own OS through CrownGetRoutingServices (core/crown/api).
package routing

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// Direction is where the traffic of a rule goes.
type Direction string

const (
	// Direct is «Напрямую»: past the VPN.
	Direct Direction = "direct"
	// VPN is «Через VPN».
	VPN Direction = "vpn"
)

func (d Direction) valid() bool { return d == Direct || d == VPN }

// The operating systems a rule names process names for, as runtime.GOOS spells them.
const (
	Windows = "windows"
	Linux   = "linux"
	MacOS   = "darwin"
)

// Limits of a list: a bigger one is not a plausible list.
const (
	MaxGroups          = 16
	MaxServices        = 128
	MaxRulesPerService = 8
	MaxRuleSetsPerRule = 16
	MaxProcessesPerOS  = 32
	// MaxTitleLength and MaxSubtitleLength count characters.
	MaxTitleLength    = 64
	MaxSubtitleLength = 128
	// MaxProcessNameLength counts bytes, as file systems do.
	MaxProcessNameLength = 255
)

// Source is where a rule set comes from. Only the sources here are allowed, so a downloaded list cannot make the
// core fetch rules from anywhere else.
type Source struct {
	// URL is the address of the rule set name, %s standing for the name.
	URL string
	// ListPrefix makes the name of Throne's built-in rule-set list (srslist.h) that points to the same URL, such as
	// geosite-steam; empty when the source is not in that list.
	ListPrefix string
}

// Sources are the allowed sources by the key a list names them with (ADR 0007): MetaCubeX/meta-rules-dat, the main
// one, and hydraponique/roscomvpn-geosite for Twitch.
var Sources = map[string]Source{
	"metacubex": {
		URL:        "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/%s.srs",
		ListPrefix: "geosite-",
	},
	"metacubex-geoip": {
		URL:        "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geoip/%s.srs",
		ListPrefix: "geoip-",
	},
	"roscomvpn": {
		URL: "https://raw.githubusercontent.com/hydraponique/roscomvpn-geosite/release/sing-box/%s.srs",
	},
}

// RuleSet is one rule set of an allowed source.
type RuleSet struct {
	Source string
	Name   string
}

// URL is where the rule set downloads from.
func (r RuleSet) URL() string {
	return fmt.Sprintf(Sources[r.Source].URL, r.Name)
}

// ListName is the name the rule set would have in Throne's built-in list (srslist.h), such as geosite-steam, for the
// same URL; empty when its source is not in that list. The client's build may lack a name added to the source later,
// so the client uses it only when its list knows it (the rule-set mirror setting then applies) and URL otherwise.
func (r RuleSet) ListName() string {
	if prefix := Sources[r.Source].ListPrefix; prefix != "" {
		return prefix + r.Name
	}
	return ""
}

// Processes are the process names of a game on each OS, matched as sing-box's process_name: the file name of the
// executable. Empty on an OS where the game is not known by name.
type Processes struct {
	Windows []string
	Linux   []string
	MacOS   []string
}

// For returns the names for goos (runtime.GOOS), nil for an OS the list does not cover.
func (p Processes) For(goos string) []string {
	switch goos {
	case Windows:
		return p.Windows
	case Linux:
		return p.Linux
	case MacOS:
		return p.MacOS
	}
	return nil
}

func (p Processes) empty() bool { return len(p.Windows) == 0 && len(p.Linux) == 0 && len(p.MacOS) == 0 }

// Rule is one routing rule of a service: its traffic matches any of its rule sets, or any of its process names. A rule
// has one kind or the other, never both: sing-box would match a rule with both only where both match.
type Rule struct {
	RuleSets  []RuleSet
	Processes Processes
	// Fixed is the direction of a rule that does not follow the service's switch, such as Twitch's service addresses
	// that always go through the VPN; empty for one that follows it.
	Fixed Direction
}

// DirectionFor returns where the rule's traffic goes when the user's switch of its service is at chosen.
func (r Rule) DirectionFor(chosen Direction) Direction {
	if r.Fixed != "" {
		return r.Fixed
	}
	return chosen
}

// Group gathers services under one expandable row of «Маршрутизация», such as «Игры и лаунчеры».
type Group struct {
	ID       string
	Title    string
	Subtitle string
}

// Service is one row with a «Напрямую» / «Через VPN» switch.
type Service struct {
	// ID is stable across versions of the list: the client keeps the user's choice under it.
	ID string
	// Group is the ID of the group the service is listed in; empty for a service of its own.
	Group    string
	Title    string
	Subtitle string
	// Default is the switch's position until the user moves it.
	Default Direction
	// Rules go into the profile in this order, before the next service's.
	Rules []Rule
}

// List is a parsed and validated list. Services keep the file's order, which is the order of their rules.
type List struct {
	// Version orders copies: a newer version wins over an older one.
	Version  int
	Groups   []Group
	Services []Service
}

// ForOS returns the list as the client on goos (runtime.GOOS) sees it: each rule keeps only that OS's process names, a
// rule left with nothing to match is dropped, and so is a service left without rules and a group left without
// services.
func (l List) ForOS(goos string) List {
	out := List{Version: l.Version}
	used := map[string]bool{}
	for _, service := range l.Services {
		var rules []Rule
		for _, rule := range service.Rules {
			names := rule.Processes.For(goos)
			if len(rule.RuleSets) == 0 && len(names) == 0 {
				continue
			}
			kept := Rule{RuleSets: slices.Clone(rule.RuleSets), Fixed: rule.Fixed}
			switch goos {
			case Windows:
				kept.Processes.Windows = slices.Clone(names)
			case Linux:
				kept.Processes.Linux = slices.Clone(names)
			case MacOS:
				kept.Processes.MacOS = slices.Clone(names)
			}
			rules = append(rules, kept)
		}
		if len(rules) == 0 {
			continue
		}
		service.Rules = rules
		out.Services = append(out.Services, service)
		used[service.Group] = true
	}
	for _, group := range l.Groups {
		if used[group.ID] {
			out.Groups = append(out.Groups, group)
		}
	}
	return out
}

//go:embed services.json
var bundledJSON []byte

var bundled = sync.OnceValue(func() List {
	list, err := Parse(bundledJSON)
	if err != nil {
		panic("routing: the bundled services.json is invalid: " + err.Error())
	}
	return list
})

// Bundled returns the copy embedded in the core. Its tests keep it valid. The lists are the caller's own copies.
func Bundled() List {
	return clone(bundled())
}

// Choose returns the list in effect: the stored (downloaded) copy only when it is newer than the bundled one, so a
// core update with a newer bundled list is not shadowed by an older download. stored is nil when there is no stored
// copy or it was refused.
func Choose(bundled List, stored *List) List {
	if stored != nil && stored.Version > bundled.Version {
		return *stored
	}
	return bundled
}

// Parse parses and validates a list; it fails when the text is damaged, incomplete, over a limit, or holds anything
// but what the format allows. Unknown keys are refused too: a key this core does not know could narrow a rule, and
// dropping it would widen the rule. A new format therefore goes into a file of a new name, and older cores keep the
// copy they have.
func Parse(data []byte) (List, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return List{}, fmt.Errorf("not JSON: %w", err)
	}
	if _, err := decoder.Token(); err != io.EOF {
		return List{}, fmt.Errorf("text after the JSON value")
	}
	root, err := object(value, "list", "version", "groups", "services")
	if err != nil {
		return List{}, err
	}
	version, ok := positiveInt(root["version"])
	if !ok {
		return List{}, fmt.Errorf("version must be a positive integer")
	}
	list := List{Version: version}
	if list.Groups, err = parseGroups(root["groups"]); err != nil {
		return List{}, err
	}
	if list.Services, err = parseServices(root["services"], list.Groups); err != nil {
		return List{}, err
	}
	return list, nil
}

func parseGroups(value any) ([]Group, error) {
	if value == nil {
		return nil, nil
	}
	items, err := array(value, "groups", MaxGroups)
	if err != nil {
		return nil, err
	}
	groups := make([]Group, 0, len(items))
	for i, item := range items {
		label := fmt.Sprintf("groups[%d]", i)
		obj, err := object(item, label, "id", "title", "subtitle")
		if err != nil {
			return nil, err
		}
		var group Group
		if group.ID, err = identifier(obj["id"], label+".id"); err != nil {
			return nil, err
		}
		if slices.ContainsFunc(groups, func(g Group) bool { return g.ID == group.ID }) {
			return nil, fmt.Errorf("%s.id %q is repeated", label, group.ID)
		}
		if group.Title, err = text(obj["title"], label+".title", MaxTitleLength, true); err != nil {
			return nil, err
		}
		if group.Subtitle, err = text(obj["subtitle"], label+".subtitle", MaxSubtitleLength, false); err != nil {
			return nil, err
		}
		groups = append(groups, group)
	}
	return groups, nil
}

func parseServices(value any, groups []Group) ([]Service, error) {
	items, err := array(value, "services", MaxServices)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("services is empty")
	}
	services := make([]Service, 0, len(items))
	for i, item := range items {
		label := fmt.Sprintf("services[%d]", i)
		obj, err := object(item, label, "id", "group", "title", "subtitle", "default", "rules")
		if err != nil {
			return nil, err
		}
		var service Service
		if service.ID, err = identifier(obj["id"], label+".id"); err != nil {
			return nil, err
		}
		if slices.ContainsFunc(services, func(s Service) bool { return s.ID == service.ID }) {
			return nil, fmt.Errorf("%s.id %q is repeated", label, service.ID)
		}
		if obj["group"] != nil {
			if service.Group, err = identifier(obj["group"], label+".group"); err != nil {
				return nil, err
			}
			if !slices.ContainsFunc(groups, func(g Group) bool { return g.ID == service.Group }) {
				return nil, fmt.Errorf("%s.group %q is not a group of the list", label, service.Group)
			}
		}
		if service.Title, err = text(obj["title"], label+".title", MaxTitleLength, true); err != nil {
			return nil, err
		}
		if service.Subtitle, err = text(obj["subtitle"], label+".subtitle", MaxSubtitleLength, false); err != nil {
			return nil, err
		}
		if service.Default, err = direction(obj["default"], label+".default"); err != nil {
			return nil, err
		}
		if service.Rules, err = parseRules(obj["rules"], label+".rules"); err != nil {
			return nil, err
		}
		services = append(services, service)
	}
	return services, nil
}

func parseRules(value any, label string) ([]Rule, error) {
	items, err := array(value, label, MaxRulesPerService)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("%s is empty", label)
	}
	rules := make([]Rule, 0, len(items))
	for i, item := range items {
		ruleLabel := fmt.Sprintf("%s[%d]", label, i)
		obj, err := object(item, ruleLabel, "ruleSets", "processes", "direction")
		if err != nil {
			return nil, err
		}
		var rule Rule
		if obj["ruleSets"] != nil {
			if rule.RuleSets, err = parseRuleSets(obj["ruleSets"], ruleLabel+".ruleSets"); err != nil {
				return nil, err
			}
		}
		if obj["processes"] != nil {
			if rule.Processes, err = parseProcesses(obj["processes"], ruleLabel+".processes"); err != nil {
				return nil, err
			}
		}
		if (len(rule.RuleSets) == 0) == rule.Processes.empty() {
			return nil, fmt.Errorf("%s needs either ruleSets or processes", ruleLabel)
		}
		if obj["direction"] != nil {
			if rule.Fixed, err = direction(obj["direction"], ruleLabel+".direction"); err != nil {
				return nil, err
			}
		}
		rules = append(rules, rule)
	}
	return rules, nil
}

// ruleSetName is a file name of the sources: srslist.h holds nothing else, category-ai-!cn included.
var ruleSetName = regexp.MustCompile(`^[a-z0-9!@][a-z0-9!@_-]*(\.[a-z0-9!@_-]+)*$`)

func parseRuleSets(value any, label string) ([]RuleSet, error) {
	items, err := array(value, label, MaxRuleSetsPerRule)
	if err != nil {
		return nil, err
	}
	sets := make([]RuleSet, 0, len(items))
	for i, item := range items {
		setLabel := fmt.Sprintf("%s[%d]", label, i)
		obj, err := object(item, setLabel, "source", "name")
		if err != nil {
			return nil, err
		}
		source, ok := obj["source"].(string)
		if !ok {
			return nil, fmt.Errorf("%s.source must be a string", setLabel)
		}
		if _, allowed := Sources[source]; !allowed {
			return nil, fmt.Errorf("%s.source %q is not an allowed source", setLabel, clip(source))
		}
		name, ok := obj["name"].(string)
		if !ok {
			return nil, fmt.Errorf("%s.name must be a string", setLabel)
		}
		if len(name) > 64 || !ruleSetName.MatchString(name) {
			return nil, fmt.Errorf("%s.name %q is not a rule set name", setLabel, clip(name))
		}
		set := RuleSet{Source: source, Name: name}
		if !slices.Contains(sets, set) {
			sets = append(sets, set)
		}
	}
	if len(sets) == 0 {
		return nil, fmt.Errorf("%s is empty", label)
	}
	return sets, nil
}

func parseProcesses(value any, label string) (Processes, error) {
	obj, err := object(value, label, "windows", "linux", "macos")
	if err != nil {
		return Processes{}, err
	}
	var processes Processes
	for _, platform := range []struct {
		key    string
		target *[]string
	}{{"windows", &processes.Windows}, {"linux", &processes.Linux}, {"macos", &processes.MacOS}} {
		if obj[platform.key] == nil {
			continue
		}
		if *platform.target, err = processNames(obj[platform.key], label+"."+platform.key, platform.key == "windows"); err != nil {
			return Processes{}, err
		}
	}
	if processes.empty() {
		return Processes{}, fmt.Errorf("%s is empty", label)
	}
	return processes, nil
}

func processNames(value any, label string, windows bool) ([]string, error) {
	items, err := array(value, label, MaxProcessesPerOS)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(items))
	for i, item := range items {
		name, ok := item.(string)
		if !ok {
			return nil, fmt.Errorf("%s[%d] must be a string", label, i)
		}
		if !IsProcessName(name, windows) {
			return nil, fmt.Errorf("%s[%d] %q is not a process name of one program", label, i, clip(name))
		}
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names, nil
}

// sharedHost holds the names of programs whose traffic is not one program's: interpreters, shells and loaders that run
// many unrelated programs under one name, embedded browser hosts that many apps ship, virtual machine and WSL hosts
// that carry a whole guest's traffic, the system's DNS resolvers and hosts, tunnels, a shared updater and the
// browsers with their helpers ("Google Chrome Helper" carries all of Chrome's traffic). A rule by such a name would
// take all of it. It covers Configs::ProcessRules::IsSharedHost of the client, plus launcher, which several unrelated games
// ship (ADR 0007).
var sharedHost = regexp.MustCompile(`(?i)^(?:` +
	`python[0-9.]*w?|pythonw[0-9.]*|java|javaw|node|nodejs|bun|deno|ruby|perl|php|dotnet|pwsh|powershell|cmd|conhost|` +
	`bash|sh|zsh|fish|dash|ksh|busybox|env|osascript|ld-linux.*|ld\.so.*|` +
	`svchost|dllhost|rundll32|wscript|cscript|mshta|explorer|services|lsass|system|taskhostw|runtimebroker|backgroundtaskhost|` +
	`wmiprvse|msiexec|regsvr32|update|ssh|sshd|sshd-session|sshd-auth|autossh|plink|putty|tor|cloudflared|ngrok|` +
	`msedgewebview2|electron|nw|cefsharp\.browsersubprocess|qtwebengineprocess|steamwebhelper|` +
	`com\.apple\.webkit\.networking|nsurlsessiond|mdnsresponder|systemd-resolved|dnsmasq|networkmanager|` +
	`vmmem|vmmemwsl|vmwp|vmcompute|wsl|wslhost|wslrelay|wslservice|virtualboxvm|vboxheadless|vmware-vmx|` +
	`com\.docker\.backend|com\.docker\.vpnkit|vpnkit|qemu-.*|podman|gvproxy|slirp4netns|pasta|hyperkit|prl_vm_app|` +
	`com\.apple\.virtualization\..*|` +
	`(?:chrome|google chrome|msedge|microsoft edge|chromium|chromium-browser|firefox|firefox-bin|librewolf|waterfox|` +
	`opera|brave|brave browser|vivaldi|arc|yandex|browser|safari|iexplore)(?: .*)?|` +
	`launcher|wine|wine64|wine-preloader|wine64-preloader|wineserver)(?:\.exe)?$`)

// hidden reports a character that does not show as itself: a control (Cc) or format (Cf) character, such as a
// right-to-left override.
func hidden(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }

// IsProcessName reports whether name is the file name of one program, as sing-box's process_name compares it: no
// folder, no control or format characters, not a shared host, and on Windows an .exe.
func IsProcessName(name string, windows bool) bool {
	if name == "" || len(name) > MaxProcessNameLength || !utf8.ValidString(name) || name == "." || name == ".." {
		return false
	}
	if strings.ContainsAny(name, `/\:`) || strings.ContainsFunc(name, hidden) {
		return false
	}
	if strings.TrimSpace(name) != name {
		return false
	}
	if windows && !strings.HasSuffix(strings.ToLower(name), ".exe") {
		return false
	}
	return !sharedHost.MatchString(name)
}

var idPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

func identifier(value any, label string) (string, error) {
	id, ok := value.(string)
	if !ok {
		return "", fmt.Errorf("%s must be a string", label)
	}
	if !idPattern.MatchString(id) {
		return "", fmt.Errorf("%s %q is not an identifier", label, clip(id))
	}
	return id, nil
}

func direction(value any, label string) (Direction, error) {
	s, ok := value.(string)
	if !ok {
		return "", fmt.Errorf("%s must be a string", label)
	}
	if d := Direction(s); d.valid() {
		return d, nil
	}
	return "", fmt.Errorf("%s %q is neither %q nor %q", label, clip(s), Direct, VPN)
}

// text is a trimmed one-line string of at most max characters; empty only when not required.
func text(value any, label string, max int, required bool) (string, error) {
	if value == nil && !required {
		return "", nil
	}
	s, ok := value.(string)
	if !ok {
		return "", fmt.Errorf("%s must be a string", label)
	}
	s = strings.TrimSpace(s)
	if !utf8.ValidString(s) || strings.ContainsFunc(s, hidden) {
		return "", fmt.Errorf("%s holds control or format characters", label)
	}
	if n := utf8.RuneCountInString(s); n > max {
		return "", fmt.Errorf("%s is longer than %d: %d", label, max, n)
	}
	if s == "" && required {
		return "", fmt.Errorf("%s is empty", label)
	}
	return s, nil
}

// object is value as a JSON object that holds only the keys allowed.
func object(value any, label string, allowed ...string) (map[string]any, error) {
	obj, ok := value.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s must be an object", label)
	}
	for key := range obj {
		if !slices.Contains(allowed, key) {
			return nil, fmt.Errorf("%s has an unknown key %q", label, clip(key))
		}
	}
	return obj, nil
}

func array(value any, label string, max int) ([]any, error) {
	items, ok := value.([]any)
	if !ok {
		return nil, fmt.Errorf("%s must be an array", label)
	}
	if len(items) > max {
		return nil, fmt.Errorf("%s has more than %d entries", label, max)
	}
	return items, nil
}

var integer = regexp.MustCompile(`^[0-9]+$`)

// positiveInt accepts an integer literal of at least 1 that fits 32 bits.
func positiveInt(value any) (int, bool) {
	number, ok := value.(json.Number)
	if !ok || !integer.MatchString(string(number)) {
		return 0, false
	}
	n, err := strconv.ParseInt(string(number), 10, 32)
	if err != nil || n < 1 {
		return 0, false
	}
	return int(n), true
}

// clip shortens text from the network before an error repeats it.
func clip(s string) string {
	const max = 64
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

func clone(list List) List {
	list.Groups = slices.Clone(list.Groups)
	list.Services = slices.Clone(list.Services)
	for i := range list.Services {
		rules := slices.Clone(list.Services[i].Rules)
		for j := range rules {
			rules[j].RuleSets = slices.Clone(rules[j].RuleSets)
			rules[j].Processes = Processes{
				Windows: slices.Clone(rules[j].Processes.Windows),
				Linux:   slices.Clone(rules[j].Processes.Linux),
				MacOS:   slices.Clone(rules[j].Processes.MacOS),
			}
		}
		list.Services[i].Rules = rules
	}
	return list
}
