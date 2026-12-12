package redact

import (
	"regexp"
	"strings"
)

// pairRule is a key/value pattern of the form `("?)(KEY)\1(\s*[:=]\s*)(VALUE)`, matched by hand: RE2 has no
// backreference, and as an alternation its backtracking engine spends most of the cleaning time on these rules.
//
// The key is made of `[\w\-]` characters and the separator starts with a character outside them, so a key always
// ends where its run of such characters ends. A quoted key is the whole run between the quotes, and its match starts
// at the quote, before any bare key in the same run. A bare key is, for a rule whose key is `[\w\-]*WORD[\w\-]*`, the
// whole run (the earliest start); for a rule of fixed keys, the longest suffix of the run that is one of them.
type pairRule struct {
	// wholeRun: any run that holds one of the words (lower case) is a key.
	words []string
	// keys: the fixed keys, matched whole and case-insensitively; used when words is empty.
	keys *regexp.Regexp
	// value matches the value at the start of the text it is given.
	value *regexp.Regexp
}

func isKeyByte(c byte) bool { return isJavaWordByte(c) || c == '-' }

// isJavaSpace is Java's \s: [ \t\n\x0B\f\r].
func isJavaSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\x0B' || c == '\f' || c == '\r'
}

func (p *pairRule) isKey(key string) bool {
	if len(p.words) > 0 {
		return containsAny(asciiLower(key), p.words)
	}
	return p.keys.MatchString(key)
}

// keyStart returns where the bare key of the run s[start:end] starts, -1 when there is none.
func (p *pairRule) keyStart(s string, start, end int) int {
	if len(p.words) > 0 {
		if p.isKey(s[start:end]) {
			return start
		}
		return -1
	}
	for k := start; k < end; k++ {
		if p.keys.MatchString(s[k:end]) {
			return k
		}
	}
	return -1
}

// valueAt returns the separator and the value after a key ending at i, ok false when there are none.
func (p *pairRule) valueAt(s string, i int) (separator, value string, ok bool) {
	j := i
	for j < len(s) && isJavaSpace(s[j]) {
		j++
	}
	if j >= len(s) || s[j] != ':' && s[j] != '=' {
		return "", "", false
	}
	j++
	for j < len(s) && isJavaSpace(s[j]) {
		j++
	}
	m := p.value.FindStringIndex(s[j:])
	if m == nil {
		return "", "", false
	}
	return s[i:j], s[j : j+m[1]], true
}

// replace replaces every pair, left to right, by what transform makes of its quote ("" or `"`), key, separator and
// value.
func (p *pairRule) replace(s string, transform func(quote, key, separator, value string) string) string {
	var b strings.Builder
	last := 0
	for i := 0; i < len(s); {
		if !isKeyByte(s[i]) {
			i++
			continue
		}
		start, end := i, i
		for end < len(s) && isKeyByte(s[end]) {
			end++
		}
		i = end
		quote, key, from := "", "", -1
		var separator, value string
		if start-1 >= last && byteAt(s, start-1) == '"' && byteAt(s, end) == '"' && p.isKey(s[start:end]) {
			if sep, v, ok := p.valueAt(s, end+1); ok {
				quote, key, from, separator, value = `"`, s[start:end], start-1, sep, v
			}
		}
		if from < 0 {
			if k := p.keyStart(s, start, end); k >= 0 {
				if sep, v, ok := p.valueAt(s, end); ok {
					key, from, separator, value = s[k:end], k, sep, v
				}
			}
		}
		if from < 0 {
			continue
		}
		if last == 0 {
			b.Grow(len(s))
		}
		b.WriteString(s[last:from])
		b.WriteString(transform(quote, key, separator, value))
		last = end + len(quote) + len(separator) + len(value)
		i = last
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

var (
	// logSecret: the keys of secret values; their value is a JSON string, array or object, or a bare word.
	logSecret = &pairRule{
		words: []string{"password", "passwd", "pass", "secret", "token", "key", "uuid", "auth", "psk", "short_id"},
		value: regexp.MustCompile(`^(?:` + reString + `|` + reArray + `|` + reObject + `|[^\s,;&}\]]+)`),
	}
	// logServer: the logged start config names the servers by domain as well as by IP.
	logServer = &pairRule{
		keys:  regexp.MustCompile(`(?i)^(?:server|server_name|sni|host|address|path|service_name)$`),
		value: regexp.MustCompile(`^(?:"(?:[^"\\]|\\.)*"|[^\s,;&}\]]+)`),
	}
	// camelSecret: the secrets under the keys LogRedactor does not know. Xray writes them in camelCase (`shortId`,
	// `serverName`, the gRPC `serviceName`, `verifyPeerCertByName`), and the mKCP `seed` and the ML-DSA-65 verify key
	// have no "key" / "password" in their names.
	camelSecret = &pairRule{
		keys:  regexp.MustCompile(`(?i)^(?:` + camelSecretKeys + `)$`),
		value: regexp.MustCompile(`^(?:` + camelSecretValue + `)`),
	}
)

const (
	camelSecretKeys  = `short[_\-]?ids?|server[_\-]?names?|service[_\-]?names?|verify[_\-]?peer[_\-]?cert[_\-]?by[_\-]?names?|seed|mldsa65[_\-]?verify`
	camelSecretValue = `"(?:[^"\\]|\\.)*"|\[(?:[^\[\]"]|"(?:[^"\\]|\\.)*")*\]|[^\s,;&}\]]+`
)
