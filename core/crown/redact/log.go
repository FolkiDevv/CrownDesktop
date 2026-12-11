package redact

import (
	"regexp"
	"strings"
)

// LogRedactor is the best-effort cleaning of exported log lines (LogRedactor.kt of FolkiDevv/Crown): URL paths,
// queries and credentials, secret and server-naming key/value pairs, Wi-Fi names, UUIDs, base64 keys, public IP
// addresses and, with HideDestinations, the domain names in connection and DNS lines.
type LogRedactor struct {
	HideDestinations bool
}

// The JSON values the key/value rules take whole: a string, and arrays and objects nested up to two levels. Java runs
// them possessively; with these alternatives the possessive and the greedy match are the same.
const (
	reString = `"(?:[^"\\]+|\\.)*"`
	reArray  = `\[(?:[^\[\]"]+|` + reString + `|\[(?:[^\[\]"]+|` + reString + `)*\])*\]`
	reObject = `\{(?:[^{}"]+|` + reString + `|\{(?:[^{}"]+|` + reString + `)*\})*\}`
)

var (
	logURL = regexp.MustCompile(`\b([a-zA-Z][a-zA-Z0-9+.\-]*)://([^\s/@"'<>]*@)?([^\s/?#"'<>]+)([^\s"'<>]*)`)
	// The core logs the connected Wi-Fi ("ssid NAME", "SSID=NAME, BSSID=…"); route rules list them as arrays.
	logWiFi     = regexp.MustCompile(`(?i)\b(b?ssid)(\s*[:=]\s*|\s+)("(?:[^"\\]|\\.)*"|[^\s,;]+)`)
	logWiFiList = regexp.MustCompile(`(?i)("wifi_b?ssid"\s*:\s*)\[[^\]]*\]`)
	logUUID     = regexp.MustCompile(`\b[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}\b`)
	// NGUtil.isIpv6Address, matched whole.
	ipv6Address = regexp.MustCompile(`^(?:(?:[0-9A-Fa-f]{1,4})?(?::[0-9A-Fa-f]{1,4})*::(?:[0-9A-Fa-f]{1,4})?(?::[0-9A-Fa-f]{1,4})*|[0-9A-Fa-f]{1,4}(?::[0-9A-Fa-f]{1,4}){7})$`)
)

// The words that must be in a line before a rule can match there: a quick check that skips the regular expressions.
var (
	secretWords = []string{"pass", "secret", "token", "key", "uuid", "auth", "psk", "short_id"}
	serverWords = []string{"server", "sni", "host", "address", "path", "service_name"}
)

// Redact cleans one line.
func (l LogRedactor) Redact(line string) string {
	s := line
	if strings.Contains(s, "://") {
		s = replaceGroups(logURL, s, func(g func(int) string) string {
			out := g(1) + "://"
			if g(2) != "" {
				out += "<redacted>@"
			}
			out += g(3)
			if g(4) != "" {
				out += "/<redacted>"
			}
			return out
		})
	}
	lower := asciiLower(s)
	if containsAny(lower, secretWords) {
		s = redactValues(logSecret, s)
	}
	if containsAny(lower, serverWords) {
		s = redactValues(logServer, s)
	}
	if strings.Contains(lower, "ssid") {
		s = replaceGroups(logWiFiList, s, func(g func(int) string) string { return g(1) + `["<redacted>"]` })
		s = replaceGroups(logWiFi, s, func(g func(int) string) string { return g(1) + g(2) + "<redacted>" })
	}
	if strings.Contains(s, "-") {
		s = logUUID.ReplaceAllLiteralString(s, "<uuid>")
	}
	s = replaceMatches(s, findBase64, func(v string) string {
		if hasUpper(v) && hasLower(v) && hasDigit(v) {
			return "<key>"
		}
		return v
	})
	s = replaceIPv4(s)
	s = replaceMatches(s, findLogIPv6, func(v string) string {
		if !isIPv6Address(v) || isPrivateIPv6(strings.ToLower(v)) {
			return v
		}
		return "<ip>"
	})
	if l.HideDestinations && containsAny(asciiLower(s), logDestinationWords) {
		s = replaceDomains(s, domainRules{})
	}
	return s
}

// RedactText cleans every line of text; the lines are joined with "\n".
func (l LogRedactor) RedactText(text string) string {
	return eachLine(text, l.Redact)
}

// redactValues replaces the value of a key/value pair by "<redacted>" in the shape of the value.
func redactValues(pairs *pairRule, s string) string {
	return pairs.replace(s, func(quote, key, separator, value string) string {
		redacted := "<redacted>"
		if value != "" {
			switch value[0] {
			case '"':
				redacted = `"<redacted>"`
			case '[':
				redacted = `["<redacted>"]`
			case '{':
				redacted = "{<redacted>}"
			}
		}
		return quote + key + quote + separator + redacted
	})
}

func replaceIPv4(s string) string {
	var b strings.Builder
	last := 0
	findIPv4(s, func(m match, octets [4]int) {
		for _, o := range octets {
			if o > 255 {
				return
			}
		}
		if isPrivateIPv4(octets) {
			return
		}
		if last == 0 {
			b.Grow(len(s))
		}
		b.WriteString(s[last:m.start])
		b.WriteString("<ip>")
		last = m.end
	})
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

func isPrivateIPv4(o [4]int) bool {
	switch {
	case o[0] == 10 || o[0] == 127 || o[0] == 0:
		return true
	case o[0] == 172 && o[1] >= 16 && o[1] <= 31:
		return true
	case o[0] == 192 && o[1] == 168:
		return true
	case o[0] == 169 && o[1] == 254:
		return true
	case o[0] == 100 && o[1] >= 64 && o[1] <= 127:
		return true
	case o[0] >= 224:
		return true
	}
	return false
}

// isIPv6Address is NGUtil.isIpv6Address: brackets dropped, then the whole address.
func isIPv6Address(value string) bool {
	addr := value
	if strings.Index(addr, "[") == 0 && strings.LastIndex(addr, "]") > 0 {
		addr = addr[1:strings.LastIndex(addr, "]")]
	}
	return ipv6Address.MatchString(addr)
}

func replaceDomains(s string, rules domainRules) string {
	var b strings.Builder
	last, any := 0, false
	findDomains(s, rules, func(m, tld match) {
		any = true
		b.WriteString(s[last:m.start])
		b.WriteString("<domain>.")
		b.WriteString(s[tld.start:tld.end])
		last = m.end
	})
	if !any {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

// replaceMatches replaces every match a scanner finds by what transform makes of it.
func replaceMatches(s string, scan func(string, func(match)), transform func(string) string) string {
	var b strings.Builder
	last, any := 0, false
	scan(s, func(m match) {
		v := s[m.start:m.end]
		r := transform(v)
		if r == v {
			return
		}
		any = true
		b.WriteString(s[last:m.start])
		b.WriteString(r)
		last = m.end
	})
	if !any {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

// replaceGroups is Regex.replace with a transform that reads the groups of the match ("" for a group that did not
// take part).
func replaceGroups(re *regexp.Regexp, s string, transform func(group func(int) string) string) string {
	all := re.FindAllStringSubmatchIndex(s, -1)
	if all == nil {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	last := 0
	for _, m := range all {
		group := func(i int) string {
			if m[2*i] < 0 {
				return ""
			}
			return s[m[2*i]:m[2*i+1]]
		}
		b.WriteString(s[last:m[0]])
		b.WriteString(transform(group))
		last = m[1]
	}
	b.WriteString(s[last:])
	return b.String()
}

func hasUpper(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return r >= 'A' && r <= 'Z' }) >= 0
}
func hasLower(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return r >= 'a' && r <= 'z' }) >= 0
}
func hasDigit(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return r >= '0' && r <= '9' }) >= 0
}

// eachLine applies redact to every line of text (separated by "\n", "\r\n" or "\r", as Kotlin's lineSequence) and
// joins the results with "\n".
func eachLine(text string, redact func(string) string) string {
	var b strings.Builder
	b.Grow(len(text) + len(text)/8)
	for i := 0; ; {
		j := strings.IndexAny(text[i:], "\r\n")
		if j < 0 {
			b.WriteString(redact(text[i:]))
			return b.String()
		}
		b.WriteString(redact(text[i : i+j]))
		b.WriteByte('\n')
		i += j + 1
		if text[i-1] == '\r' && i < len(text) && text[i] == '\n' {
			i++
		}
	}
}
