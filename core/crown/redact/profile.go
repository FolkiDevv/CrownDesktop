package redact

import (
	"encoding/json"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// What New is given, taken out of the profiles: their server names, secret values and ports, and the labels of the
// named servers (RepairReportExport.redactor of FolkiDevv/Crown).

var (
	// secretKey: the keys whose values the line patterns clean (LogRedactor's secret, server and Wi-Fi keys, and the
	// camelCase ones).
	secretKey = regexp.MustCompile(`(?i)^(?:[\w\-]*(?:password|passwd|pass|secret|token|key|uuid|auth|psk|short_id)[\w\-]*|server|server_name|sni|host|address|path|service[_\-]?names?|(?:wifi_)?b?ssid|short[_\-]?ids?|server[_\-]?names?|verify[_\-]?peer[_\-]?cert[_\-]?by[_\-]?names?|seed|mldsa65[_\-]?verify)$`)

	// notCredential: the keys IsSecretKey takes for their "key", "auth" or "pass" that hold a setting, not a
	// credential: the OpenVPN `key_direction` (0/1), `rekey_after_time`, `auth_retry`, `*_disabled` switches, SSH
	// `host_key_algorithms`, the autoselector's `passive`, `bypass_domain`.
	notCredential = regexp.MustCompile(`(?i)^(?:[\w\-]*_(?:length|time|timeout|retry|direction|disabled|algorithms?|interval|count|mode)|passive|bypass[\w\-]*)$`)
)

// IsSecretKey tells whether the line patterns clean the value under key.
func IsSecretKey(key string) bool { return secretKey.MatchString(key) }

// IsCredentialKey tells whether the value under key is a credential of the profile (a password, a uuid, a key, a psk,
// a short id…).
func IsCredentialKey(key string) bool { return IsSecretKey(key) && !notCredential.MatchString(key) }

// serverKeys are the keys of a profile whose values name a server: its address, the TLS name, the transport's host;
// the DNS tunnels (Dnstt, MasterDns) keep their server under "domain".
var serverKeys = map[string]bool{
	"server": true, "server_name": true, "servername": true, "sni": true, "host": true, "hostname": true,
	"address": true, "peer": true, "endpoint": true, "server_address": true, "serveraddress": true, "remote": true,
	"remote_address": true, "ip": true, "verifypeercertbyname": true, "verify_peer_cert_by_name": true,
	"domain": true, "domains": true,
}

// placeholders are the values a profile writes under an address key where there is no address. Only these, and bare
// numbers (ports), are skipped there; the server's own address is kept whatever it is called.
var placeholders = map[string]bool{
	"none": true, "auto": true, "direct": true, "block": true, "any": true, "true": true, "false": true,
	"null": true, "default": true,
}

func isPlaceholder(name string) bool { return placeholders[name] || allRunes(name, unicode.IsDigit) }

// notServers are the sections of a sing-box or Xray full config that name no server of the profile.
var notServers = []string{"dns", "route", "routing", "inbounds", "log", "experimental", "ntp"}

// embedded parses a JSON document kept as a string value (a Custom profile's `config`); nil for any other string. Of
// a full core config the sections that hold no server of the profile are left out (DNS servers, route rules, inbounds,
// log, experimental); everything else is walked: `outbounds`, `endpoints` (WireGuard, Tailscale)…
func embedded(value string) any {
	s := strings.TrimSpace(value)
	switch {
	case strings.HasPrefix(s, "{"):
		config := parseObject(s)
		if config == nil {
			return nil
		}
		if config.has("outbounds") || config.has("endpoints") {
			for _, k := range notServers {
				config.remove(k)
			}
		}
		return config
	case strings.HasPrefix(s, "["):
		if v, err := parseJSON(s); err == nil {
			if list, ok := v.([]any); ok {
				return list
			}
		}
	}
	return nil
}

// walk calls visit with every key and value of the objects in node, depth first, also inside embedded documents.
func walk(node any, visit func(key string, value any)) {
	switch n := node.(type) {
	case *object:
		for _, k := range n.keys {
			v := n.values[k]
			visit(k, v)
			walk(v, visit)
		}
	case []any:
		for _, e := range n {
			walk(e, visit)
		}
	case string:
		if e := embedded(n); e != nil {
			walk(e, visit)
		}
	}
}

type orderedSet struct {
	list []string
	seen map[string]bool
}

func (s *orderedSet) add(v string) {
	if s.seen == nil {
		s.seen = map[string]bool{}
	}
	if !s.seen[v] {
		s.seen[v] = true
		s.list = append(s.list, v)
	}
}

// ServerNames returns the server names of one profile as the app stores it (outboundJSON): every string under a
// server key at any depth (also "host:port" lists and arrays), plus server itself, whatever it is called. Under the
// keys only a "no address" word or a bare number is skipped: it stands for no address.
func ServerNames(server, outboundJSON string) []string {
	var out orderedSet
	if name := nameOf(server); name != "" {
		out.add(name)
	}
	root := parseObject(outboundJSON)
	if root == nil {
		return out.list
	}
	var addValue func(value any)
	addValue = func(value any) {
		switch v := value.(type) {
		case string:
			for _, part := range strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' }) {
				if name := Normalize(part); name != "" {
					out.add(name)
				} else if name := SingleLabel(part); name != "" && !isPlaceholder(name) {
					out.add(name)
				}
			}
		case []any:
			for _, e := range v {
				addValue(e)
			}
		}
	}
	walk(root, func(key string, value any) {
		if serverKeys[strings.ToLower(key)] {
			addValue(value)
		}
	})
	return out.list
}

// SecretValues returns the secret values of one profile (outboundJSON) that are masked wherever they stand in the text.
// A value is a secret by the field it is the credential of, not by a key that merely contains "key", "auth" or "pass":
//   - a string or number under a credential key (IsCredentialKey: password, uuid, private_key, psk, short_id…; not a
//     setting such as `key_direction` or `rekey_timeout`), also in arrays and in a Custom `config`;
//   - an Xray user `id`: any nonblank string (Xray takes any string of up to 30 bytes, the UUID form with or without
//     dashes); never a number `id`: profile, group and history ids.
//
// Every length counts, a password "12345" or "7" too: it comes from a credential field, so it is a real one, and the
// redactor masks it only as a whole number or token. Not credentials by their field: the server names (they get
// labels from ServerNames) and paths (a transport path, a key file), kept only from minAnywhere characters ("/ws" is a
// word of the config).
func SecretValues(outboundJSON string) []string {
	var out orderedSet
	root := parseObject(outboundJSON)
	if root == nil {
		return nil
	}
	keep := func(raw string, path bool) {
		value := strings.TrimSpace(raw)
		if value == "" || path && utf16Len(value) < minAnywhere {
			return
		}
		out.add(value)
	}
	var addValue func(value any, path bool)
	addValue = func(value any, path bool) {
		switch v := value.(type) {
		case string:
			keep(v, path)
		case json.Number:
			if !path {
				keep(numberString(v), false)
			}
		case []any:
			for _, e := range v {
				addValue(e, path)
			}
		}
	}
	walk(root, func(key string, value any) {
		lower := strings.ToLower(key)
		switch {
		case serverKeys[lower]:
		case lower == "id":
			if s, ok := value.(string); ok && strings.TrimSpace(s) != "" {
				addValue(value, false)
			}
		case IsCredentialKey(key):
			addValue(value, strings.HasSuffix(lower, "path"))
		}
	})
	return out.list
}

// numberString writes a JSON number as org.json reads and prints it: an integer as it is, a fraction as a double.
func numberString(n json.Number) string {
	if _, err := strconv.ParseInt(n.String(), 10, 64); err == nil {
		return n.String()
	}
	if f, err := n.Float64(); err == nil {
		if f == math.Trunc(f) && math.Abs(f) < 1e7 {
			return strconv.FormatFloat(f, 'f', 1, 64)
		}
		return strconv.FormatFloat(f, 'g', -1, 64)
	}
	return n.String()
}

// commonPorts are ports too common to say anything about a server (masking them would hide half the log's numbers).
var commonPorts = map[int]bool{
	1080: true, 2052: true, 2053: true, 2082: true, 2083: true, 2086: true, 2087: true, 2095: true, 2096: true,
	3128: true, 8080: true, 8443: true, 8880: true,
}

// PortSecret returns a server's port as a secret value (the Пакет журнала): an uncommon one says which server it is
// even beside a label. Well-known ports (≤ 1024, the common ones) and invalid ones: "".
func PortSecret(port int) string {
	if port < 1025 || port > 65535 || commonPorts[port] {
		return ""
	}
	return strconv.Itoa(port)
}

var (
	portKeys = map[string]bool{
		"port": true, "server_port": true, "serverport": true, "ports": true, "server_ports": true,
		"port_range": true, "port_ranges": true, "hop_ports": true,
	}
	digitRun = regexp.MustCompile(`\d{1,5}`)
)

// ServerPorts returns every port of one profile (outboundJSON, with a Custom `config` inside it): the numbers under a
// port key at any depth, also in "20000:30000" or "443,8443" strings and arrays, and the port after the host in a
// server value. For the Пакет журнала (PortSecret).
func ServerPorts(outboundJSON string) []int {
	var out []int
	seen := map[int]bool{}
	add := func(p int) {
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	root := parseObject(outboundJSON)
	if root == nil {
		return nil
	}
	var addValue func(value any)
	addValue = func(value any) {
		switch v := value.(type) {
		case json.Number:
			if f, err := v.Float64(); err == nil {
				add(int(f))
			}
		case string:
			for _, m := range digitRun.FindAllString(v, -1) {
				p, _ := strconv.Atoi(m)
				add(p)
			}
		case []any:
			for _, e := range v {
				addValue(e)
			}
		}
	}
	walk(root, func(key string, value any) {
		lower := strings.ToLower(key)
		if portKeys[lower] {
			addValue(value)
		}
		// "server": "host:51234", "[v6]:51234", "a:1,b:2": the port after the host. The Kotlin pattern
		// `[\w.\-\]]:(\d{1,5})(?![\d:])` is a run of digits of at most five not followed by a colon.
		if s, ok := value.(string); ok && serverKeys[lower] {
			last := 0
			for i := 1; i < len(s); i++ {
				if c := s[i-1]; s[i] != ':' || i-1 < last || !(isJavaWordByte(c) || c == '.' || c == '-' || c == ']') {
					continue
				}
				e := i + 1
				for e < len(s) && isASCIIDigit(s[e]) {
					e++
				}
				if n := e - i - 1; n < 1 || n > 5 || byteAt(s, e) == ':' {
					continue
				}
				p, _ := strconv.Atoi(s[i+1 : e])
				add(p)
				last = e
			}
		}
	})
	return out
}

// namedMax is the longest display name in a NamedLabel.
const namedMax = 48

var (
	spaces     = regexp.MustCompile(`\s+`)
	separators = regexp.MustCompile(`[.:\s\[\]]+`)
)

// NamedLabel returns `<server:Имя>` for an own server known by names (its address, its SNI, its transport host) shown
// as display, or "" (then it is numbered): letters, digits, spaces and `_-()#+` only — no dot or colon, so no address
// or domain can be spelled in it, and no `<>` to end the label early — and never a name that holds any of the
// server's names. The check runs on the whole cleaned name, before it is cut to namedMax characters, with every run of
// separators as one space on both sides ("2001:db8::1" in a name is "2001 db8 1").
func NamedLabel(display string, names ...string) string {
	cleaned := []rune(display)
	for i, r := range cleaned {
		if !isLetterOrDigit(r) && !strings.ContainsRune("_-()#+", r) {
			cleaned[i] = ' '
		}
	}
	full := strings.TrimSpace(spaces.ReplaceAllString(string(cleaned), " "))
	clean := full
	if runes := []rune(full); len(runes) > namedMax {
		clean = string(runes[:namedMax])
	}
	clean = strings.TrimSpace(clean)
	if clean == "" {
		return ""
	}
	lower := " " + strings.ToLower(full) + " "
	for _, name := range names {
		for _, form := range Forms(name) {
			spaced := strings.TrimSpace(separators.ReplaceAllString(form, " "))
			if utf16Len(spaced) >= 3 && strings.Contains(lower, spaced) {
				return ""
			}
		}
	}
	return "<server:" + clean + ">"
}

// otherNameMin is the shortest name of another profile that is replaced (OtherName), not counting spaces.
const otherNameMin = 3

// configWords are the words the app and the core write themselves (outbound tags, rule actions, inbound types): a
// profile named so would take them out of every config and log line, and the word says nothing about the profile.
var configWords = map[string]bool{
	"proxy": true, "direct": true, "block": true, "bypass": true, "dns": true, "dns-out": true, "dns-direct": true,
	"dns-remote": true, "dns-local": true, "dns-block": true, "global": true, "rule": true, "route": true,
	"reject": true, "default": true, "auto": true, "any": true, "tun": true, "mixed": true, "socks": true,
	"http": true, "https": true,
}

// OtherName returns the display name of a profile that is not an own server as it is matched in the text: trimmed,
// exact (case as written), as a whole token: not inside a word ("Proxy" does not touch "Proxyless" or "proxy"). ""
// below otherNameMin characters ("DE", "A1" would take ordinary text, and they hold no address) and for the config
// words.
func OtherName(display string) string {
	name := strings.TrimSpace(display)
	count := 0
	for _, r := range name {
		if !unicode.IsSpace(r) {
			count++
		}
	}
	if count < otherNameMin || configWords[strings.ToLower(name)] {
		return ""
	}
	return name
}
