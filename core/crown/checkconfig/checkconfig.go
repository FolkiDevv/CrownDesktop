// Package checkconfig holds the configuration of the network checks and the server keywords (config.json, Crown
// design.md D7): the probe addresses, the DNS servers of a whitelisted network, the keywords of the servers for
// whitelists and the trusted time hosts. The core embeds a copy; a newer copy is downloaded from the raw URL of
// this very file on the main branch, so the file keeps its path.
//
// The behavior follows SimpleConfig.kt of FolkiDevv/Crown (ADR 0003).
package checkconfig

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf16"
)

const (
	// MaxItems bounds every list: a longer list is not a plausible configuration.
	MaxItems = 64
	// MaxItemLength bounds every entry, in UTF-16 code units as in Kotlin: a longer one is not plausible either.
	MaxItemLength = 256
)

// Config is a parsed and validated configuration. Entries are trimmed and kept once, in file order.
type Config struct {
	// Version orders copies: a newer version wins over an older one.
	Version int
	// ProbesAllowed are HTTPS addresses that answer in a whitelisted network.
	ProbesAllowed []string
	// ProbesBlocked are HTTPS addresses that answer in an ordinary network but not in a whitelisted one.
	ProbesBlocked []string
	// WhitelistDNS are DNS servers that work in a whitelisted network, for the server addresses before the VPN is up.
	WhitelistDNS []string
	// WLKeywords mark a server for whitelists when its name holds one of them.
	WLKeywords []string
	// TimeHosts are trusted hosts whose HTTPS Date header tells whether the clock is right (Repair).
	TimeHosts []string
}

//go:embed config.json
var bundledJSON []byte

var bundled = sync.OnceValue(func() Config {
	config, err := Parse(bundledJSON)
	if err != nil {
		panic("checkconfig: the bundled config.json is invalid: " + err.Error())
	}
	return config
})

// Bundled returns the copy embedded in the core. Its tests keep it valid. The lists are the caller's own copies.
func Bundled() Config {
	config := bundled()
	for _, list := range []*[]string{
		&config.ProbesAllowed, &config.ProbesBlocked, &config.WhitelistDNS, &config.WLKeywords, &config.TimeHosts,
	} {
		*list = slices.Clone(*list)
	}
	return config
}

// Choose returns the configuration in effect: the stored (downloaded) copy only when it is newer than the bundled
// one, so a core update with newer bundled lists is not shadowed by an older download. stored is nil when there is
// no stored copy or it was refused.
func Choose(bundled Config, stored *Config) Config {
	if stored != nil && stored.Version > bundled.Version {
		return *stored
	}
	return bundled
}

// Parse parses and validates a configuration; it fails when the text is damaged or incomplete.
func Parse(data []byte) (Config, error) {
	return ParseWith(data, nil)
}

// ParseWith is Parse where each whitelistDns entry must also pass dnsAccepted, the client's own DNS address parser
// (on Android the route DNS parser). A nil dnsAccepted accepts every entry that passes IsDNSServer.
func ParseWith(data []byte, dnsAccepted func(string) bool) (Config, error) {
	// Like JSONTokener.nextValue, only the first JSON value counts.
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return Config{}, fmt.Errorf("not JSON: %w", err)
	}
	root, ok := value.(map[string]any)
	if !ok {
		return Config{}, fmt.Errorf("not a JSON object")
	}
	version, ok := positiveInt(root["version"])
	if !ok {
		return Config{}, fmt.Errorf("version must be a positive integer")
	}
	probes, ok := root["probes"].(map[string]any)
	if !ok {
		return Config{}, fmt.Errorf("probes is missing")
	}
	config := Config{Version: version}
	var err error
	if config.ProbesAllowed, err = list(probes, "probes.allowed", "allowed", IsProbeURL); err != nil {
		return Config{}, err
	}
	if config.ProbesBlocked, err = list(probes, "probes.blocked", "blocked", IsProbeURL); err != nil {
		return Config{}, err
	}
	dnsValid := func(s string) bool { return IsDNSServer(s) && (dnsAccepted == nil || dnsAccepted(s)) }
	if config.WhitelistDNS, err = list(root, "whitelistDns", "whitelistDns", dnsValid); err != nil {
		return Config{}, err
	}
	// A trimmed non-empty entry is never blank.
	if config.WLKeywords, err = list(root, "wlKeywords", "wlKeywords", func(string) bool { return true }); err != nil {
		return Config{}, err
	}
	if config.TimeHosts, err = list(root, "timeHosts", "timeHosts", IsHostName); err != nil {
		return Config{}, err
	}
	return config, nil
}

var integer = regexp.MustCompile(`^-?[0-9]+$`)

// positiveInt accepts what org.json reads as an Int of at least 1: an integer literal that fits 32 bits.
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

func list(obj map[string]any, label, key string, valid func(string) bool) ([]string, error) {
	array, ok := obj[key].([]any)
	if !ok {
		return nil, fmt.Errorf("%s must be an array", label)
	}
	if len(array) == 0 {
		return nil, fmt.Errorf("%s is empty", label)
	}
	if len(array) > MaxItems {
		return nil, fmt.Errorf("%s has more than %d entries", label, MaxItems)
	}
	out := make([]string, 0, len(array))
	for i, item := range array {
		s, ok := item.(string)
		if !ok {
			return nil, fmt.Errorf("%s[%d] must be a string", label, i)
		}
		value := strings.TrimFunc(s, isWhitespace)
		if length := utf16Length(value); length > MaxItemLength {
			// The text may come from the network: an overlong value is not repeated in the error.
			return nil, fmt.Errorf("%s[%d] is longer than %d: %d", label, i, MaxItemLength, length)
		}
		if value == "" || !valid(value) {
			return nil, fmt.Errorf("%s[%d] is not valid: %q", label, i, value)
		}
		if !slices.Contains(out, value) {
			out = append(out, value)
		}
	}
	return out, nil
}

// isWhitespace is Kotlin's Char.isWhitespace: Java's Character.isWhitespace or Character.isSpaceChar.
func isWhitespace(r rune) bool {
	return r >= '\t' && r <= '\r' || r >= 0x1C && r <= 0x1F || unicode.In(r, unicode.Zs, unicode.Zl, unicode.Zp)
}

func utf16Length(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

var host = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,62}[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]{0,62}[A-Za-z0-9])?)+$`)

// IsHostName reports whether value is a dotted DNS host name of ASCII labels (no single-label names).
func IsHostName(value string) bool {
	return host.MatchString(value)
}

// IsProbeURL reports whether value is https://host[/path]: the checks send nothing but a fixed address
// (traffic-modes "Приватность проверок"), so no query, fragment or user info.
func IsProbeURL(value string) bool {
	rest, ok := strings.CutPrefix(value, "https://")
	if !ok {
		return false
	}
	if strings.ContainsAny(rest, "?#@") || strings.ContainsFunc(rest, isWhitespace) {
		return false
	}
	h, _, _ := strings.Cut(rest, "/")
	return IsHostName(h)
}

var (
	plainDNSSchemes = []string{"udp", "tcp", "tls", "quic"}
	pathDNSSchemes  = []string{"https", "h3"}
	ipv4            = regexp.MustCompile(`^(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9]?[0-9])(\.(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9]?[0-9])){3}$`)
	ipv6            = regexp.MustCompile(`^[0-9A-Fa-f:.]+$`)
	port            = regexp.MustCompile(`^[1-9][0-9]{0,4}$`)
)

// IsDNSServer reports whether value is one network DNS server in the syntax of the Crown route DNS settings: an IP
// address or host name, or udp|tcp|tls|quic://host[:port], https|h3://host[:port][/path]. "local" and dhcp:// are
// no whitelisted server, and a list separator would make one entry several servers. It checks syntax only.
func IsDNSServer(value string) bool {
	if strings.ContainsFunc(value, func(r rune) bool { return isWhitespace(r) || r == ',' || r == ';' }) {
		return false
	}
	scheme, rest, found := strings.Cut(value, "://")
	if found {
		scheme = strings.ToLower(scheme)
	} else {
		scheme, rest = "udp", value
	}
	pathScheme := slices.Contains(pathDNSSchemes, scheme)
	if !pathScheme && !slices.Contains(plainDNSSchemes, scheme) {
		return false
	}
	if before, _, slash := strings.Cut(rest, "/"); slash {
		if !pathScheme {
			return false
		}
		rest = before
	}
	h := rest
	var p string
	hasPort := false
	switch {
	case strings.HasPrefix(rest, "["):
		closing := strings.IndexByte(rest, ']')
		if closing < 0 {
			return false
		}
		h = rest[1:closing]
		if tail := rest[closing+1:]; tail != "" {
			if !strings.HasPrefix(tail, ":") {
				return false
			}
			p, hasPort = tail[1:], true
		}
		if !strings.Contains(h, ":") || !ipv6.MatchString(h) {
			return false
		}
	case strings.Count(rest, ":") > 1:
		return ipv6.MatchString(rest)
	default:
		if before, after, colon := strings.Cut(rest, ":"); colon {
			h, p, hasPort = before, after, true
		}
		ipLike := h != "" && !strings.ContainsFunc(h, func(r rune) bool { return !unicode.IsDigit(r) && r != '.' })
		if ipLike && !ipv4.MatchString(h) || !ipLike && !IsHostName(h) {
			return false
		}
	}
	if !hasPort {
		return true
	}
	if !port.MatchString(p) {
		return false
	}
	n, _ := strconv.Atoi(p)
	return n >= 1 && n <= 65535
}
