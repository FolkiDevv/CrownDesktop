package telemetry

import (
	"encoding/json"
	"net/netip"
	"regexp"
	"sort"
	"strings"
)

// Label is what the Снимок настроек does with a settings key (SnapshotLabels.h).
type Label int

const (
	// Skip: never in the snapshot. The zero value, so a rule nobody wrote sends nothing.
	Skip Label = iota
	// Send: the effective value as it is.
	Send
	// MaskValue: only what Mask lets through.
	MaskValue
)

// Mask is how a MaskValue key is shown.
type Mask int

const (
	MaskNone Mask = iota
	// MaskSecret: {"set": bool}, never the value, its length or a hash.
	MaskSecret
	// MaskAddress: only the scheme and the host.
	MaskAddress
	// MaskDns: MaskAddress for each server of a comma-separated list, at most maxServers.
	MaskDns
	// MaskText: {"set": bool}.
	MaskText
	// MaskList: {"set": bool, "count": n}.
	MaskList
	// MaskJson: {"set": bool, "keys": [top-level keys]}.
	MaskJson
)

// Rule of one settings key.
type Rule struct {
	Label Label
	Mask  Mask
	// Builtin values of a masked key are constants of the code and go as they are.
	Builtin []string
	// Default of a crown.json key (nil: absent until set); a default goes as it is.
	Default any
}

const (
	maxServers  = 8
	maxJSONKeys = 32
	maxJSONSize = 64 * 1024
	// CrownPrefix marks a crown.json key in the snapshot's settings.
	CrownPrefix = "crown."
)

// localAddresses say nothing about the person.
var localAddresses = []string{"127.0.0.1", "0.0.0.0", "::1", "::", "localhost"}

// RuleOf gives the rule of a snapshot key ("crown.<key>" for crown.json); false for a key without a label.
func RuleOf(key string) (Rule, bool) {
	if name, ok := strings.CutPrefix(key, CrownPrefix); ok {
		r, found := crownRules[name]
		return r, found
	}
	r, found := throneRules[key]
	return r, found
}

// RemoteKey gives the setting of a Удалённое изменение that writes the stored key; false for any key out of reach.
func RemoteKey(key string) (string, bool) {
	name, ok := remoteKeys[key]
	return name, ok
}

// SnapshotSettings filters the settings for the Снимок настроек: throne holds Throne's keys, crown crown.json's.
// A key without a label is never sent, not even its name: it only counts in unlabeled. Skip keys go nowhere,
// MaskValue keys only as their mask lets through.
func SnapshotSettings(throne, crown map[string]any) (map[string]any, int) {
	out := map[string]any{}
	unlabeled := 0
	add := func(key string, value any) {
		rule, ok := RuleOf(key)
		if !ok {
			unlabeled++
			return
		}
		if rule.Label == Skip {
			return
		}
		out[key] = Shown(rule, value)
	}
	for key, value := range throne {
		add(key, value)
	}
	for key, value := range crown {
		add(CrownPrefix+key, value)
	}
	// A crown.json key with a default shows it while unset.
	for name, rule := range crownRules {
		if _, set := crown[name]; !set && rule.Label != Skip && rule.Default != nil {
			out[CrownPrefix+name] = rule.Default
		}
	}
	return out, unlabeled
}

// Shown is the value of a labelled key in the snapshot (SettingsSnapshot::Shown).
func Shown(rule Rule, value any) any {
	if rule.Label == Send {
		return sent(value)
	}
	if rule.Label != MaskValue || rule.Mask == MaskSecret || rule.Mask == MaskNone || rule.Mask == MaskText {
		if text, ok := value.(string); ok && rule.Mask == MaskText && contains(rule.Builtin, text) {
			return text
		}
		return map[string]any{"set": isSet(value)}
	}
	if rule.Default != nil && value == rule.Default {
		return value
	}
	if text, ok := value.(string); ok && contains(rule.Builtin, text) {
		return text
	}
	text, _ := value.(string)
	switch rule.Mask {
	case MaskAddress:
		return address(text, false)
	case MaskDns:
		return address(text, true)
	case MaskList:
		return map[string]any{"set": isSet(value), "count": count(value)}
	case MaskJson:
		return ownJSON(text)
	}
	return map[string]any{"set": isSet(value)}
}

func contains(list []string, value string) bool {
	for _, v := range list {
		if v == value {
			return true
		}
	}
	return false
}

func isSet(value any) bool {
	switch v := value.(type) {
	case nil:
		return false
	case string:
		return strings.TrimSpace(v) != ""
	case []any:
		return len(v) > 0
	case map[string]any:
		return len(v) > 0
	case bool:
		return v
	}
	return true
}

func count(value any) int {
	switch v := value.(type) {
	case []any:
		return len(v)
	case string:
		n := 0
		for _, line := range strings.Split(v, "\n") {
			if strings.TrimSpace(line) != "" {
				n++
			}
		}
		return n
	}
	return 0
}

var (
	schemePattern  = regexp.MustCompile(`^[a-z][a-z0-9+.-]{0,15}$`)
	portPattern    = regexp.MustCompile(`^(:\d{1,5})?$`)
	dnsNamePattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$`)
	jsonKeyPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)
	// Private DNS services name the account in the host: only the service goes.
	accountSuffixes = []string{"dns.nextdns.io", "d.adguard-dns.com", "dns.controld.com", "cloudflare-gateway.com", "max.rethinkdns.com"}
	// Services that give each account its own IPv6 address: only the network goes.
	accountNets = []netip.Prefix{netip.MustParsePrefix("2a07:a8c0::/31"), netip.MustParsePrefix("2a06:98c1:54::/48")}
)

// addressParts gives the scheme and the host of an address, never the user, port, path or query (AddressParts).
func addressParts(raw string) (string, string, bool) {
	rest := strings.TrimSpace(raw)
	if rest == "" || strings.Contains(strings.ToLower(rest), "%40") {
		return "", "", false
	}
	for _, c := range rest {
		if c == '@' || c <= ' ' || c >= 0x7f {
			return "", "", false
		}
	}
	scheme := ""
	if mark := strings.Index(rest, "://"); mark >= 0 {
		scheme = strings.ToLower(rest[:mark])
		if !schemePattern.MatchString(scheme) {
			return "", "", false
		}
		rest = rest[mark+3:]
	}
	if end := strings.IndexAny(rest, "/?#\\"); end >= 0 {
		rest = rest[:end]
	}
	host := rest
	switch {
	case strings.HasPrefix(rest, "["):
		closing := strings.Index(rest, "]")
		if closing <= 0 || !portPattern.MatchString(rest[closing+1:]) {
			return "", "", false
		}
		host = rest[1:closing]
	case strings.Count(rest, ":") == 1:
		colon := strings.Index(rest, ":")
		if !portPattern.MatchString(rest[colon:]) {
			return "", "", false
		}
		host = rest[:colon]
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	plain := false
	if strings.Contains(host, ":") {
		if ip, err := netip.ParseAddr(host); err == nil && ip.Is6() && ip.Zone() == "" {
			plain = true
			for _, net := range accountNets {
				if net.Contains(ip) {
					host = net.Addr().String()
				}
			}
		}
	} else {
		plain = len(host) <= 253 && dnsNamePattern.MatchString(host)
		for _, suffix := range accountSuffixes {
			if strings.HasSuffix(host, "."+suffix) {
				host = suffix
			}
		}
	}
	if !plain {
		return "", "", false
	}
	return scheme, host, true
}

func addressObject(part string) map[string]any {
	scheme, host, ok := addressParts(part)
	if !ok {
		return map[string]any{"set": true}
	}
	out := map[string]any{"host": host}
	if scheme != "" {
		out["scheme"] = scheme
	}
	return out
}

func address(text string, list bool) any {
	var parts []string
	if list {
		for _, p := range strings.Split(text, ",") {
			if p = strings.TrimSpace(p); p != "" {
				parts = append(parts, p)
			}
		}
	} else if strings.TrimSpace(text) != "" {
		parts = []string{strings.TrimSpace(text)}
	}
	if len(parts) == 0 {
		return map[string]any{"set": false}
	}
	shown := make([]any, 0, min(len(parts), maxServers))
	for _, p := range parts[:min(len(parts), maxServers)] {
		shown = append(shown, addressObject(p))
	}
	if len(shown) == 1 {
		return shown[0]
	}
	return shown
}

func ownJSON(text string) map[string]any {
	out := map[string]any{"set": strings.TrimSpace(text) != ""}
	if strings.TrimSpace(text) == "" {
		return out
	}
	if len(text) > maxJSONSize {
		out["large"] = true
		return out
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal([]byte(text), &object); err != nil || object == nil {
		out["valid"] = false
		return out
	}
	var named []string
	other := 0
	for key := range object {
		if jsonKeyPattern.MatchString(key) {
			named = append(named, key)
		} else {
			other++
		}
	}
	sort.Strings(named)
	keys := []any{}
	for _, key := range named[:min(len(named), maxJSONKeys)] {
		keys = append(keys, key)
	}
	out["keys"] = keys
	if other > 0 {
		out["keys_other"] = other
	}
	return out
}

const (
	maxText = 64
	maxList = 32
	long    = "<long>"
)

// sent bounds a sent value (snapSent): settings meant to be sent are short enums, numbers and ids, so a longer text
// shows only {"set": true}, and a list at most maxList entries.
func sent(value any) any {
	switch v := value.(type) {
	case string:
		if len([]rune(v)) <= maxText {
			return v
		}
		return map[string]any{"set": true}
	case []any:
		out := make([]any, 0, min(len(v), maxList))
		for _, item := range v[:min(len(v), maxList)] {
			if text, ok := item.(string); ok && len([]rune(text)) > maxText {
				item = long
			}
			out = append(out, item)
		}
		return out
	case map[string]any:
		return map[string]any{"set": len(v) > 0}
	}
	return value
}
