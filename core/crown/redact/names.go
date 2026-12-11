package redact

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/idna"
)

// singleLabelPattern is a host name of one label: letters and digits at both ends, "_" and "-" inside.
var singleLabelPattern = regexp.MustCompile(`^[\p{L}\p{N}](?:[\p{L}\p{N}_\-]*[\p{L}\p{N}])?$`)

// SingleLabel returns a single-label host name ("gateway", "vpn", "x", "server-1"; also "gateway:8080") in lower case,
// or "" when raw is no such name.
func SingleLabel(raw string) string {
	s := strings.TrimSpace(raw)
	if strings.Contains(s, "://") {
		if s = HostOf(s); s == "" {
			return ""
		}
	}
	s = substringBefore(s, "/")
	if strings.Count(s, ":") == 1 {
		s = substringBefore(s, ":")
	}
	s = strings.ToLower(strings.TrimRight(s, "."))
	if n := utf16Len(s); n < 1 || n > 63 {
		return ""
	}
	if !singleLabelPattern.MatchString(s) {
		return ""
	}
	return s
}

// Normalize returns the host of "host", "host:port", "[v6]:port", "scheme://host:port/path" or "1.2.3.4/32" in lower
// case, or "" when there is none: only a name with a dot, an IPv4 or an IPv6 address is a host, not a word such as
// "auto" or "none".
func Normalize(raw string) string {
	s := strings.TrimSpace(raw)
	if strings.Contains(s, "://") {
		if s = HostOf(s); s == "" {
			return ""
		}
	}
	s = substringBefore(s, "/")
	switch {
	case strings.HasPrefix(s, "["):
		s = substringBefore(s[1:], "]")
	case strings.Count(s, ":") == 1:
		s = substringBefore(s, ":")
	}
	s = strings.ToLower(strings.TrimRight(s, "."))
	if utf16Len(s) < 3 {
		return ""
	}
	ipv6 := strings.Contains(s, ":") && allRunes(s, func(r rune) bool { return isLetterOrDigit(r) || r == ':' || r == '.' })
	name := strings.Contains(s, ".") && allRunes(s, func(r rune) bool { return isLetterOrDigit(r) || r == '.' || r == '-' || r == '_' })
	if !ipv6 && !name {
		return ""
	}
	if s == "0.0.0.0" || s == "::" {
		return ""
	}
	return s
}

// nameOf is Normalize, or SingleLabel when raw is no host with a dot or an address.
func nameOf(raw string) string {
	if n := Normalize(raw); n != "" {
		return n
	}
	return SingleLabel(raw)
}

// HostOf returns the host of the first URL in url, "" when it has none.
func HostOf(url string) string {
	m := reportURL.FindStringSubmatchIndex(url)
	if m == nil {
		return ""
	}
	return url[m[2*urlHost]:m[2*urlHost+1]]
}

// idnProfile converts like java.net.IDN with ALLOW_UNASSIGNED: case and width mapped, transitional (IDNA2003 maps
// "ß" to "ss"), no STD3 rules, so "_" stays allowed, and no label checks, so "vpn-" or "ab--cd" convert too.
// idnStrict is the non-transitional (IDNA2008) conversion: the punycode browsers and newer resolvers use for "ß".
var (
	idnProfile = idna.New(idna.MapForLookup(), idna.Transitional(true), idna.StrictDomainName(false), idna.ValidateLabels(false))
	idnStrict  = idna.New(idna.MapForLookup(), idna.Transitional(false), idna.StrictDomainName(false), idna.ValidateLabels(false))
)

// Forms returns the spellings of one name: IPv6 compressed (RFC 5952), full and zero-padded; IDN as punycode and
// Unicode. The name itself comes first.
func Forms(name string) []string {
	out := []string{name}
	add := func(form string) {
		if form == "" {
			return
		}
		for _, have := range out {
			if have == form {
				return
			}
		}
		out = append(out, form)
	}
	if strings.Contains(name, ":") {
		if groups := ipv6Groups(name); groups != nil {
			for _, form := range ipv6Spellings(groups) {
				add(form)
			}
		}
		return out
	}
	if ascii, err := idnProfile.ToASCII(name); err == nil {
		add(strings.ToLower(ascii))
	}
	if ascii, err := idnStrict.ToASCII(name); err == nil {
		add(strings.ToLower(ascii))
	}
	if unicodeName, err := idnProfile.ToUnicode(name); err == nil {
		add(strings.ToLower(unicodeName))
	}
	return out
}

// ipv6Groups returns the eight groups of an IPv6 address written in lower-case hex (no embedded IPv4), nil if s is
// none.
func ipv6Groups(s string) []int {
	if strings.Count(s, ":") < 2 {
		return nil
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c == ':') {
			return nil
		}
	}
	halves := strings.Split(s, "::")
	if len(halves) > 2 {
		return nil
	}
	head := nonEmpty(strings.Split(halves[0], ":"))
	var tail []string
	if len(halves) == 2 {
		tail = nonEmpty(strings.Split(halves[1], ":"))
	}
	missing := 8 - len(head) - len(tail)
	if len(halves) == 1 && missing != 0 || len(halves) == 2 && missing < 1 {
		return nil
	}
	if len(halves) == 1 && (strings.HasPrefix(s, ":") || strings.HasSuffix(s, ":")) {
		return nil
	}
	all := make([]string, 0, 8)
	all = append(all, head...)
	for i := 0; i < missing; i++ {
		all = append(all, "0")
	}
	all = append(all, tail...)
	groups := make([]int, 8)
	for i, group := range all {
		if len(group) > 4 {
			return nil
		}
		v, err := strconv.ParseUint(group, 16, 16)
		if err != nil {
			return nil
		}
		groups[i] = int(v)
	}
	return groups
}

// CanonicalIPv6 returns the RFC 5952 spelling of an IPv6 address given in lower-case hex, "" if s is none.
func CanonicalIPv6(s string) string {
	groups := ipv6Groups(s)
	if groups == nil {
		return ""
	}
	spellings := ipv6Spellings(groups)
	return spellings[len(spellings)-1]
}

// ipv6Spellings returns the full, the zero-padded and the compressed (RFC 5952, last) spellings of groups.
func ipv6Spellings(groups []int) []string {
	hex := func(list []int) string {
		parts := make([]string, len(list))
		for i, g := range list {
			parts[i] = strconv.FormatInt(int64(g), 16)
		}
		return strings.Join(parts, ":")
	}
	bestStart, bestLength := -1, 1
	for i := 0; i < 8; {
		if groups[i] != 0 {
			i++
			continue
		}
		j := i
		for j < 8 && groups[j] == 0 {
			j++
		}
		if j-i > bestLength {
			bestStart, bestLength = i, j-i
		}
		i = j
	}
	compressed := hex(groups)
	if bestStart >= 0 {
		compressed = hex(groups[:bestStart]) + "::" + hex(groups[bestStart+bestLength:])
	}
	padded := make([]string, 8)
	for i, g := range groups {
		padded[i] = strconv.FormatInt(int64(0x10000+g), 16)[1:]
	}
	return []string{hex(groups), strings.Join(padded, ":"), compressed}
}

// isPrivateIPv6 tells, as the log rules count them, whether an address is not public: unspecified, loopback,
// link-local, unique local or multicast.
func isPrivateIPv6(v string) bool {
	return v == "::" || v == "::1" || strings.HasPrefix(v, "fe8") || strings.HasPrefix(v, "fe9") ||
		strings.HasPrefix(v, "fea") || strings.HasPrefix(v, "feb") || strings.HasPrefix(v, "fc") ||
		strings.HasPrefix(v, "fd") || strings.HasPrefix(v, "ff")
}

var loopbackV4 = regexp.MustCompile(`^127\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$`)

// isLoopback is localhost, ::1 or an IPv4 address in 127/8 — not a host name that merely starts with "127.".
func isLoopback(name string) bool {
	if name == "localhost" || name == "::1" {
		return true
	}
	m := loopbackV4.FindStringSubmatch(name)
	if m == nil {
		return false
	}
	for _, octet := range m[1:] {
		if v, _ := strconv.Atoi(octet); v > 255 {
			return false
		}
	}
	return true
}

func substringBefore(s, sep string) string {
	if i := strings.Index(s, sep); i >= 0 {
		return s[:i]
	}
	return s
}

func nonEmpty(list []string) []string {
	out := list[:0:0]
	for _, s := range list {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

func allRunes(s string, ok func(rune) bool) bool {
	for _, r := range s {
		if !ok(r) {
			return false
		}
	}
	return true
}

// isLetterOrDigit is Java's Character.isLetterOrDigit: a letter or a decimal digit.
func isLetterOrDigit(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// isWord is \p{L}, \p{N} or "_".
func isWord(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) || r == '_' }

// utf16Len is the length Kotlin's String.length gives.
func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// runeBefore and runeAt return the rune that ends before byte i / starts at byte i of s, utf8.RuneError outside s.
func runeBefore(s string, i int) rune {
	if i <= 0 {
		return utf8.RuneError
	}
	r, _ := utf8.DecodeLastRuneInString(s[:i])
	return r
}

func runeAt(s string, i int) rune {
	if i >= len(s) {
		return utf8.RuneError
	}
	r, _ := utf8.DecodeRuneInString(s[i:])
	return r
}
