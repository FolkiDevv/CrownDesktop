package connection

import (
	"net/netip"
	"regexp"
	"strings"
)

// The one rule of telemetry for an address or a link the user or a provider wrote (a DNS server, a URL; Crown
// S/telemetry/TelemetryAddress.kt): it is reported by its scheme and host only, and only when that is unambiguous.
// Anything else is reported as merely set.
//
// Reportable only when:
//   - the raw text has no '@' (also not as %40), no whitespace, control or non-ASCII character;
//   - its host is a plain ASCII DNS name (punycode allowed, a trailing dot dropped, no '_') or an IP literal without a
//     zone id.
//
// So credentials in any position never get out, even where a URL parser would read a user name as the host
// (https://user:1234/a/b@host/q). The port, path, query and fragment are never reported.

var (
	addressScheme = regexp.MustCompile(`^[a-z][a-z0-9+.-]{0,15}$`)
	addressPort   = regexp.MustCompile(`^(:\d{1,5})?$`)
	// addressDNSName is a plain DNS name (also a dotted IPv4): ASCII labels of letters, digits and inner hyphens; its
	// length (1–253) is checked apart, RE2 has no lookahead.
	addressDNSName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$`)
)

// AddressParts are the scheme ("" without one) and the host of raw; ok is false when it is not reportable.
func AddressParts(raw string) (scheme, host string, ok bool) {
	rest := strings.TrimSpace(raw)
	if rest == "" || strings.Contains(strings.ToLower(rest), "%40") {
		return "", "", false
	}
	// Bytes, before any case folding: every non-ASCII byte is refused, so no look-alike (U+212A KELVIN SIGN lowercases
	// to an ASCII 'k') ever gets folded into a plain name.
	for i := 0; i < len(rest); i++ {
		if c := rest[i]; c == '@' || c <= ' ' || c >= 0x7f {
			return "", "", false
		}
	}
	if mark := strings.Index(rest, "://"); mark >= 0 {
		scheme = strings.ToLower(rest[:mark])
		if !addressScheme.MatchString(scheme) {
			return "", "", false
		}
		rest = rest[mark+3:]
	}
	authority := rest
	if end := strings.IndexAny(rest, `/?#\`); end >= 0 {
		authority = rest[:end]
	}
	switch {
	case strings.HasPrefix(authority, "["):
		closing := strings.IndexByte(authority, ']')
		if closing <= 0 || !addressPort.MatchString(authority[closing+1:]) {
			return "", "", false
		}
		host = authority[1:closing]
	case strings.Count(authority, ":") == 1:
		before, after, _ := strings.Cut(authority, ":")
		if !addressPort.MatchString(":" + after) {
			return "", "", false
		}
		host = before
	default:
		host = authority
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if strings.Contains(host, ":") {
		// An IPv6 literal of hex digits, ':' and '.' only: a zone id ('%') fails.
		address, err := netip.ParseAddr(host)
		if err != nil || !address.Is6() || address.Zone() != "" || strings.ContainsAny(host, "%") {
			return "", "", false
		}
	} else if len(host) < 1 || len(host) > 253 || !addressDNSName.MatchString(host) {
		return "", "", false
	}
	return scheme, host, true
}

// Address is raw for an event: {"scheme": …, "host": …} (no scheme without one), {"set": true} when it is not
// reportable, {"set": false} when it is blank.
func Address(raw string) Fields {
	if strings.TrimSpace(raw) == "" {
		return Fields{"set": false}
	}
	scheme, host, ok := AddressParts(raw)
	if !ok {
		return Fields{"set": true}
	}
	fields := Fields{"host": host}
	if scheme != "" {
		fields["scheme"] = scheme
	}
	return fields
}
