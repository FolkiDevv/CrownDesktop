package remote

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Reasons of remote_change_result.
const (
	ReasonBadSignature     = "bad_signature"
	ReasonInvalidValue     = "invalid_value"
	ReasonIdentityMismatch = "identity_mismatch"
	ReasonReplay           = "replay"
	ReasonExpired          = "expired"
	ReasonNotRemote        = "not_remote"
)

// Actions, in the one order they may come in and run in.
const (
	ActionUpdateSubscription = "update_subscription"
	ActionReconnect          = "reconnect"
	ActionSelectServer       = "select_server"
	ActionRunRepair          = "run_repair"
	ActionSendLog            = "send_log"
)

// ExpToleranceMs is how long after exp a change is still accepted by the wall clock.
const ExpToleranceMs = 24 * 60 * 60 * 1000

// The value rules of contract/vectors/value-rules.json (rules_version 1).
var (
	SettingsKeys = []string{"traffic_mode", "remote_dns", "direct_dns", "mtu", "vpn_ipv6", "split_tunnel", "sub_auto_update"}
	SplitKeys    = []string{"enabled", "bypass", "packages"}
	ActionKeys   = []string{"action", "server"}
	ServerKeys   = []string{"name", "auto"}
	TrafficModes = []string{"auto", "smart", "whitelist", "apps"}
	DNSBuiltin   = []string{"local", "localhost", "dhcp://auto"}
	DNSSchemes   = []string{"https", "tls", "udp"}
	// DNSPathSchemes are the schemes a DNS address may have a path with.
	DNSPathSchemes = []string{"https"}
	Actions        = []string{ActionUpdateSubscription, ActionReconnect, ActionSelectServer, ActionRunRepair, ActionSendLog}
)

const (
	DNSMaxLength     = 512
	MTUMin           = 1280
	MTUMax           = 9000
	SubAutoUpdateMin = 30
	SubAutoUpdateMax = 10080
	PackagesMax      = 500
	PackageMaxLength = 256
	ServerNameMax    = 200
)

// Server is select_server's target: an own server by its exact name, or the Автовыбор сервера (Auto).
type Server struct {
	Name string
	Auto bool
}

// Action is one action of a change.
type Action struct {
	Action string
	// Server is set for select_server only.
	Server *Server
}

// Split is settings.split_tunnel: only the fields the operator changed (nil: not in the change).
type Split struct {
	Enabled  *bool
	Bypass   *bool
	Packages []string
	// HasPackages tells an empty list (clears the list) from no packages field.
	HasPackages bool
}

// Settings is settings: only the fields the operator changed (nil: not in the change).
type Settings struct {
	TrafficMode   *string
	RemoteDNS     *string
	DirectDNS     *string
	MTU           *int
	VPNIPv6       *bool
	Split         *Split
	SubAutoUpdate *int
}

// Keys are the settings keys present, in the order of SettingsKeys.
func (s Settings) Keys() []string {
	var keys []string
	if s.TrafficMode != nil {
		keys = append(keys, "traffic_mode")
	}
	if s.RemoteDNS != nil {
		keys = append(keys, "remote_dns")
	}
	if s.DirectDNS != nil {
		keys = append(keys, "direct_dns")
	}
	if s.MTU != nil {
		keys = append(keys, "mtu")
	}
	if s.VPNIPv6 != nil {
		keys = append(keys, "vpn_ipv6")
	}
	if s.Split != nil {
		keys = append(keys, "split_tunnel")
	}
	if s.SubAutoUpdate != nil {
		keys = append(keys, "sub_auto_update")
	}
	return keys
}

// Empty is true when no setting is in the change.
func (s Settings) Empty() bool { return len(s.Keys()) == 0 }

// Change is a verified, parsed and checked Удалённое изменение.
type Change struct {
	ID       string
	N        int64
	Sub      string
	HWID     string
	Iat      int64
	Exp      int64
	Kid      string
	Settings Settings
	Actions  []Action
}

// Has tells whether the change has action.
func (c *Change) Has(action string) bool {
	return slices.ContainsFunc(c.Actions, func(a Action) bool { return a.Action == action })
}

// Pair is an identity pair of an own subscription: sub = sha256("crown-telemetry:"+shortUuid) in hex, and its HWID.
type Pair struct {
	Sub  string
	HWID string
}

// CheckState is what the client knows when it checks a change (README "Client check").
type CheckState struct {
	Keys []Key
	// Pairs are the current pairs of the device's own subscriptions.
	Pairs []Pair
	// LastN is the highest n accepted for a HWID (0 when nothing is stored for it).
	LastN func(hwid string) int64
	// Known tells whether the id is in the history (accepted before).
	Known func(id string) bool
	// NowMs is the wall clock, ms.
	NowMs int64
	// OwnServers are the names of the servers of the own subscriptions.
	OwnServers map[string]bool
	// AnyServerName: the checker does not know the own servers (the desktop core, #100), so a select_server name is
	// taken by its form alone; the client that applies the change looks the name up among its own servers and answers
	// unavailable when there is none.
	AnyServerName bool
}

// Verdict of Check. A rejection carries what the unsigned or parsed parts could give: ID ("" when none) and N (0
// when none).
type Verdict struct {
	Change *Change
	Reason string
	Kid    string
	ID     string
	N      int64
}

// Accepted is true when the change passed every check.
func (v Verdict) Accepted() bool { return v.Change != nil }

var uuidPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// Check is the client check of an Удалённое изменение, in the order of the contract (signature → parse → pair →
// n/known id → exp → values). The first failure gives the reason.
func Check(signed SignedChange, state CheckState) Verdict {
	// 1. Signature over the decoded bytes, before anything is parsed.
	// The kid of the wrapper is not signed: only the characters of the contract's pattern leave the package.
	kid := sanitizeKid(signed.Kid)
	data := VerifiedPayload(signed, state.Keys)
	if data == nil {
		id, n := Peek(signed.Payload)
		return Verdict{Reason: ReasonBadSignature, Kid: kid, ID: id, N: n}
	}
	// 2. Parse those same bytes.
	payload, ok := parseObject(data)
	if !ok {
		return Verdict{Reason: ReasonInvalidValue, Kid: kid}
	}
	id, idString := payload.get("id").(string)
	idOk := idString && uuidPattern.MatchString(id)
	n, nOk := integer(payload.get("n"))
	sub, subOk := payload.get("sub").(string)
	hwid, hwidOk := payload.get("hwid").(string)
	iat, iatOk := integer(payload.get("iat"))
	exp, expOk := integer(payload.get("exp"))
	_, authorOk := payload.get("author_tag").(string)
	if !idOk || !nOk || n < 1 || !subOk || !hwidOk || !iatOk || !expOk || !authorOk {
		v := Verdict{Reason: ReasonInvalidValue, Kid: kid}
		if idOk {
			v.ID = id
		}
		if nOk && n >= 1 {
			v.N = n
		}
		return v
	}
	reject := func(reason string) Verdict { return Verdict{Reason: reason, Kid: kid, ID: id, N: n} }
	// 3. Bound to one of the device's current own pairs.
	if !slices.Contains(state.Pairs, Pair{Sub: sub, HWID: hwid}) {
		return reject(ReasonIdentityMismatch)
	}
	// 4. Above last_n of the HWID (across all its pairs) and not accepted before. Without the state to tell, a replay.
	if state.LastN == nil || state.Known == nil || n <= state.LastN(hwid) || state.Known(id) {
		return reject(ReasonReplay)
	}
	// 5. exp + 24 h ≥ now.
	if exp < state.NowMs-ExpToleranceMs {
		return reject(ReasonExpired)
	}
	// 6. Value rules, keys first.
	own := state.OwnServers
	if state.AnyServerName {
		own = serverNamesOf(payload)
	}
	settings, actions, reason := values(payload, own)
	if reason != "" {
		return reject(reason)
	}
	return Verdict{
		Change: &Change{ID: id, N: n, Sub: sub, HWID: hwid, Iat: iat, Exp: exp, Kid: kid, Settings: settings, Actions: actions},
		Kid:    kid,
		ID:     id,
		N:      n,
	}
}

// Peek gives the id and n of a payload whose signature failed, for the one bad_signature result per change: read from
// the unverified bytes only when the id has the strict UUID form and n is an integer ≥ 1; never used for anything
// else.
func Peek(payload string) (string, int64) {
	if len(payload) > MaxWrapperField {
		return "", 0
	}
	data, ok := decodeStandard(payload)
	if !ok {
		return "", 0
	}
	o, ok := parseObject(data)
	if !ok {
		return "", 0
	}
	id, _ := o.get("id").(string)
	if !uuidPattern.MatchString(id) {
		id = ""
	}
	n, ok := integer(o.get("n"))
	if !ok || n < 1 {
		n = 0
	}
	return id, n
}

func outside(keys []string, allowed []string) bool {
	for _, key := range keys {
		if !slices.Contains(allowed, key) {
			return true
		}
	}
	return false
}

func values(payload *object, own map[string]bool) (Settings, []Action, string) {
	rawSettings, hasSettings := payload.get("settings"), payload.has("settings")
	rawActions, hasActions := payload.get("actions"), payload.has("actions")
	// Keys of every object present first: any key or action name outside the closed lists is not_remote.
	if settings, ok := rawSettings.(*object); ok {
		if outside(settings.keys, SettingsKeys) {
			return Settings{}, nil, ReasonNotRemote
		}
		if split, ok := settings.get("split_tunnel").(*object); ok && outside(split.keys, SplitKeys) {
			return Settings{}, nil, ReasonNotRemote
		}
	}
	if actions, ok := rawActions.([]any); ok {
		for _, raw := range actions {
			item, ok := raw.(*object)
			if !ok {
				continue
			}
			if outside(item.keys, ActionKeys) {
				return Settings{}, nil, ReasonNotRemote
			}
			if name, ok := item.get("action").(string); ok && !slices.Contains(Actions, name) {
				return Settings{}, nil, ReasonNotRemote
			}
			if server, ok := item.get("server").(*object); ok && outside(server.keys, ServerKeys) {
				return Settings{}, nil, ReasonNotRemote
			}
		}
	}
	if !hasSettings && !hasActions {
		return Settings{}, nil, ReasonInvalidValue
	}
	var settings Settings
	if hasSettings {
		var ok bool
		if settings, ok = parseSettings(rawSettings); !ok {
			return Settings{}, nil, ReasonInvalidValue
		}
	}
	var actions []Action
	if hasActions {
		var ok bool
		if actions, ok = parseActions(rawActions, own); !ok {
			return Settings{}, nil, ReasonInvalidValue
		}
	}
	return settings, actions, ""
}

// DesktopSettings rechecks a stored plan's settings object before use.
// It only decodes values. Authentication and replay checks belong to the
// sender, which also removes the phone-only parts in PlanFor.
func DesktopSettings(raw []byte) (Settings, bool) {
	if len(raw) > MaxWrapperField {
		return Settings{}, false
	}
	object, ok := parseObject(raw)
	if !ok {
		return Settings{}, false
	}
	s, ok := parseSettings(object)
	if !ok || s.Split != nil || s.TrafficMode != nil && *s.TrafficMode == ModeApps {
		return Settings{}, false
	}
	return s, true
}

func parseSettings(value any) (Settings, bool) {
	o, ok := value.(*object)
	if !ok || len(o.keys) == 0 {
		return Settings{}, false
	}
	var s Settings
	for _, key := range o.keys {
		v := o.get(key)
		switch key {
		case "traffic_mode":
			mode, ok := v.(string)
			if !ok || !slices.Contains(TrafficModes, mode) {
				return Settings{}, false
			}
			s.TrafficMode = &mode
		case "remote_dns", "direct_dns":
			dns, ok := v.(string)
			if !ok || !DNSValid(dns) {
				return Settings{}, false
			}
			if key == "remote_dns" {
				s.RemoteDNS = &dns
			} else {
				s.DirectDNS = &dns
			}
		case "mtu":
			mtu, ok := integer(v)
			if !ok || mtu < MTUMin || mtu > MTUMax {
				return Settings{}, false
			}
			m := int(mtu)
			s.MTU = &m
		case "vpn_ipv6":
			b, ok := v.(bool)
			if !ok {
				return Settings{}, false
			}
			s.VPNIPv6 = &b
		case "sub_auto_update":
			minutes, ok := integer(v)
			if !ok {
				return Settings{}, false
			}
			abs := minutes
			if abs < 0 {
				abs = -abs
			}
			if abs < SubAutoUpdateMin || abs > SubAutoUpdateMax {
				return Settings{}, false
			}
			m := int(minutes)
			s.SubAutoUpdate = &m
		case "split_tunnel":
			split, ok := parseSplit(v)
			if !ok {
				return Settings{}, false
			}
			s.Split = split
		default:
			return Settings{}, false
		}
	}
	return s, true
}

func parseSplit(value any) (*Split, bool) {
	o, ok := value.(*object)
	if !ok || len(o.keys) == 0 {
		return nil, false
	}
	split := &Split{}
	for _, key := range o.keys {
		v := o.get(key)
		switch key {
		case "enabled", "bypass":
			b, ok := v.(bool)
			if !ok {
				return nil, false
			}
			if key == "enabled" {
				split.Enabled = &b
			} else {
				split.Bypass = &b
			}
		case "packages":
			list, ok := v.([]any)
			if !ok || len(list) > PackagesMax {
				return nil, false
			}
			packages := make([]string, 0, len(list))
			for _, item := range list {
				p, ok := item.(string)
				if !ok || !PackageValid(p) || slices.Contains(packages, p) {
					return nil, false
				}
				packages = append(packages, p)
			}
			split.Packages = packages
			split.HasPackages = true
		default:
			return nil, false
		}
	}
	return split, true
}

func parseActions(value any, own map[string]bool) ([]Action, bool) {
	list, ok := value.([]any)
	if !ok || len(list) == 0 {
		return nil, false
	}
	result := make([]Action, 0, len(list))
	lastIndex := -1
	for _, raw := range list {
		item, ok := raw.(*object)
		if !ok {
			return nil, false
		}
		name, ok := item.get("action").(string)
		if !ok {
			return nil, false
		}
		index := slices.Index(Actions, name)
		// Each at most once, in the order of the list.
		if index <= lastIndex {
			return nil, false
		}
		lastIndex = index
		hasServer := item.has("server")
		if (name == ActionSelectServer) != hasServer {
			return nil, false
		}
		action := Action{Action: name}
		if hasServer {
			server, ok := parseServer(item.get("server"), own)
			if !ok {
				return nil, false
			}
			action.Server = server
		}
		result = append(result, action)
	}
	return result, true
}

// serverNamesOf are the string names of the select_server actions of payload, for CheckState.AnyServerName: every
// other rule of the name (its length, no control characters) still applies.
func serverNamesOf(payload *object) map[string]bool {
	names := map[string]bool{}
	list, _ := payload.get("actions").([]any)
	for _, raw := range list {
		item, _ := raw.(*object)
		if item == nil {
			continue
		}
		if server, _ := item.get("server").(*object); server != nil {
			if name, ok := server.get("name").(string); ok {
				names[name] = true
			}
		}
	}
	return names
}

func parseServer(value any, own map[string]bool) (*Server, bool) {
	o, ok := value.(*object)
	if !ok || len(o.keys) != 1 {
		return nil, false
	}
	if o.has("auto") {
		if auto, ok := o.get("auto").(bool); ok && auto {
			return &Server{Auto: true}, true
		}
		return nil, false
	}
	name, ok := o.get("name").(string)
	if !ok || !ServerNameValid(name, own) {
		return nil, false
	}
	return &Server{Name: name}, true
}

// ServerNameValid: 1 to 200 code points, no control characters, and the exact name of an own server.
func ServerNameValid(name string, own map[string]bool) bool {
	points := utf8.RuneCountInString(name)
	if points < 1 || points > ServerNameMax {
		return false
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return false
		}
	}
	return own[name]
}

// PackageValid: an Android package name, two or more segments [A-Za-z][A-Za-z0-9_]*, at most 256 characters. The
// desktop applies no packages; the rule stays for the check of the contract.
func PackageValid(name string) bool {
	if name == "" || len(name) > PackageMaxLength {
		return false
	}
	segments := strings.Split(name, ".")
	if len(segments) < 2 {
		return false
	}
	for _, s := range segments {
		if s == "" || !asciiLetter(s[0]) {
			return false
		}
		for i := 0; i < len(s); i++ {
			c := s[i]
			if !asciiLetter(c) && !asciiDigit(c) && c != '_' {
				return false
			}
		}
	}
	return true
}

func asciiLetter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

func asciiDigit(c byte) bool { return c >= '0' && c <= '9' }

const pathChars = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-._~!$&'()*+,;=:@%/"

// DNSValid (README "Value rules", DNS): a built-in value or scheme://authority[path].
func DNSValid(value string) bool {
	if len(value) > DNSMaxLength {
		return false
	}
	if slices.Contains(DNSBuiltin, value) {
		return true
	}
	for i := 0; i < len(value); i++ {
		if value[i] < 0x21 || value[i] > 0x7E {
			return false
		}
	}
	sep := strings.Index(value, "://")
	if sep <= 0 {
		return false
	}
	scheme := value[:sep]
	if !slices.Contains(DNSSchemes, scheme) {
		return false
	}
	rest := value[sep+3:]
	authority, path := rest, ""
	if slash := strings.IndexByte(rest, '/'); slash >= 0 {
		authority, path = rest[:slash], rest[slash:]
	}
	if path != "" {
		if !slices.Contains(DNSPathSchemes, scheme) {
			return false
		}
		for i := 0; i < len(path); i++ {
			if strings.IndexByte(pathChars, path[i]) < 0 {
				return false
			}
		}
	}
	if authority == "" || strings.Contains(authority, "@") {
		return false
	}
	if strings.HasPrefix(authority, "[") {
		end := strings.IndexByte(authority, ']')
		if end < 0 || !ipv6Valid(authority[1:end]) {
			return false
		}
		after := authority[end+1:]
		if after == "" {
			return true
		}
		if !strings.HasPrefix(after, ":") {
			return false
		}
		return portValid(after[1:])
	}
	host, port, hasPort := authority, "", false
	if colon := strings.IndexByte(authority, ':'); colon >= 0 {
		host, port, hasPort = authority[:colon], authority[colon+1:], true
	}
	if hasPort && !portValid(port) {
		return false
	}
	if strings.Trim(host, "0123456789.") == "" {
		return ipv4Valid(host)
	}
	return hostnameValid(host)
}

func portValid(port string) bool {
	if port == "" || len(port) > 5 || port[0] == '0' {
		return false
	}
	value := 0
	for i := 0; i < len(port); i++ {
		if !asciiDigit(port[i]) {
			return false
		}
		value = value*10 + int(port[i]-'0')
	}
	return value >= 1 && value <= 65535
}

func ipv4Valid(host string) bool {
	parts := strings.Split(host, ".")
	if len(parts) != 4 {
		return false
	}
	for _, p := range parts {
		if p == "" || len(p) > 3 || (p != "0" && p[0] == '0') {
			return false
		}
		value := 0
		for i := 0; i < len(p); i++ {
			if !asciiDigit(p[i]) {
				return false
			}
			value = value*10 + int(p[i]-'0')
		}
		if value > 255 {
			return false
		}
	}
	return true
}

func hostnameValid(host string) bool {
	if host == "" || len(host) > 253 {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			if !asciiLetter(c) && !asciiDigit(c) && c != '-' {
				return false
			}
		}
	}
	return true
}

// ipv6Valid is the RFC 4291 §2.2 text form (with an embedded IPv4 tail), no zone.
func ipv6Valid(text string) bool {
	if text == "" || strings.Contains(text, "%") {
		return false
	}
	doubles := strings.Split(text, "::")
	if len(doubles) > 2 {
		return false
	}
	groups := func(part string) []string {
		if part == "" {
			return nil
		}
		return strings.Split(part, ":")
	}
	head := groups(doubles[0])
	var tail []string
	if len(doubles) == 2 {
		tail = groups(doubles[1])
	}
	all := append(slices.Clone(head), tail...)
	count := 0
	for i, group := range all {
		last := i == len(all)-1
		// An IPv4 tail ends the address: never before a trailing ::.
		if last && strings.Contains(group, ".") && (len(doubles) == 1 || len(tail) > 0) {
			if !ipv4Valid(group) {
				return false
			}
			count += 2
			continue
		}
		if group == "" || len(group) > 4 {
			return false
		}
		for j := 0; j < len(group); j++ {
			c := group[j]
			if !asciiDigit(c) && !(c >= 'a' && c <= 'f') && !(c >= 'A' && c <= 'F') {
				return false
			}
		}
		count++
	}
	if len(doubles) == 2 {
		return count <= 7
	}
	return count == 8
}
