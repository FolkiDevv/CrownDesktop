package redact

// Scanners for the Kotlin patterns that RE2 cannot express: lookbehind, lookahead and backreferences. Each one finds
// exactly what the Java pattern it names finds with find() in a loop: the leftmost match, the one a backtracking engine
// picks there, and the next search after its end. Where backtracking cannot change the result (a run of a class that
// must be followed by a character outside it), the scanner takes the run whole; the comments say why.

import (
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

func isASCIIDigit(c byte) bool   { return c >= '0' && c <= '9' }
func isASCIILetter(c byte) bool  { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }
func isASCIIAlnum(c byte) bool   { return isASCIIDigit(c) || isASCIILetter(c) }
func isHexDigit(c byte) bool     { return isASCIIDigit(c) || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F' }
func isJavaWordByte(c byte) bool { return isASCIIAlnum(c) || c == '_' } // Java's \w without UNICODE_CHARACTER_CLASS
func byteAt(s string, i int) byte { // 0 outside s: in no class
	if i < 0 || i >= len(s) {
		return 0
	}
	return s[i]
}

type match struct{ start, end int }

// ---------------------------------------------------------------------------------------------------------- IPv4

// findIPv4 is `(?<![\d.])(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})(?![\d.])`. A shorter group would leave a digit
// where a dot or the lookahead must be, so every group is its whole run of digits.
func findIPv4(s string, each func(m match, octets [4]int)) {
	for p := 0; p < len(s); p++ {
		if !isASCIIDigit(s[p]) {
			continue
		}
		if prev := byteAt(s, p-1); isASCIIDigit(prev) || prev == '.' {
			continue
		}
		var octets [4]int
		i, ok := p, true
		for g := 0; g < 4 && ok; g++ {
			if g > 0 {
				if byteAt(s, i) != '.' {
					ok = false
					break
				}
				i++
			}
			start, v := i, 0
			for i < len(s) && isASCIIDigit(s[i]) {
				v = v*10 + int(s[i]-'0')
				i++
			}
			if n := i - start; n < 1 || n > 3 {
				ok = false
			}
			octets[g] = v
		}
		if !ok {
			continue
		}
		if next := byteAt(s, i); isASCIIDigit(next) || next == '.' {
			continue
		}
		each(match{p, i}, octets)
		p = i - 1
	}
}

// ---------------------------------------------------------------------------------------------------------- IPv6

// hexColonEnd is `[0-9A-Fa-f]{0,4}(?::[0-9A-Fa-f]{0,4}){2,7}` from q followed by a lookahead, or -1. A group shorter
// than its run of hex digits leaves a hex digit next, which neither a colon nor the lookahead (it excludes letters
// and digits) accepts; fewer colon groups leave a colon next, which the lookahead excludes too. So only the greedy
// parse can match.
func hexColonEnd(s string, q int, lookaheadOK func(i int) bool) int {
	i := q
	run := func() int {
		n := 0
		for i+n < len(s) && isHexDigit(s[i+n]) {
			n++
		}
		return n
	}
	if n := run(); n > 4 {
		return -1
	} else {
		i += n
	}
	k := 0
	for k < 7 && byteAt(s, i) == ':' {
		i++
		n := run()
		if n > 4 {
			return -1
		}
		i += n
		k++
	}
	if k < 2 || !lookaheadOK(i) {
		return -1
	}
	return i
}

// findLogIPv6 is LogRedactor's `(?<![0-9A-Za-z:])[0-9A-Fa-f]{0,4}(?::[0-9A-Fa-f]{0,4}){2,7}(?![0-9A-Za-z:])`.
func findLogIPv6(s string, each func(m match)) {
	ahead := func(i int) bool { c := byteAt(s, i); return !isASCIIAlnum(c) && c != ':' }
	for p := 0; p < len(s); p++ {
		if c := s[p]; !isHexDigit(c) && c != ':' {
			continue
		}
		if prev := byteAt(s, p-1); isASCIIAlnum(prev) || prev == ':' {
			continue
		}
		if end := hexColonEnd(s, p, ahead); end >= 0 {
			each(match{p, end})
			p = end - 1
		}
	}
}

// ipv6Token is a match of the report's IPv6 token: the whole match, the network prefix (start -1 when there is
// none) and the address.
type ipv6Token struct {
	whole, prefix, address match
}

// findIPv6Tokens is the report's
// `(?<![\p{L}\p{N}_:.])(?:([a-zA-Z][a-zA-Z0-9+\-]{0,10}|<[a-z0-9\-]{1,30}>):)?([0-9A-Fa-f]{0,4}(?::[0-9A-Fa-f]{0,4}){2,7})(?![\p{L}\p{N}_:])`.
// The prefix is tried first (the greedy "?"); its run must be followed by the colon, so it is the whole run.
func findIPv6Tokens(s string, each func(t ipv6Token)) {
	ahead := func(i int) bool { r := runeAt(s, i); return i >= len(s) || !isWord(r) && r != ':' }
	for p := 0; p < len(s); {
		size := 1
		if s[p] >= utf8.RuneSelf {
			_, size = utf8.DecodeRuneInString(s[p:])
		}
		c := s[p]
		if !(isASCIILetter(c) || isASCIIDigit(c) || c == ':' || c == '<') {
			p += size
			continue
		}
		if p > 0 {
			if prev := runeBefore(s, p); isWord(prev) || prev == ':' || prev == '.' {
				p += size
				continue
			}
		}
		token, ok := ipv6Token{}, false
		if q := ipv6PrefixEnd(s, p); q >= 0 {
			if end := hexColonEnd(s, q+1, ahead); end >= 0 {
				token, ok = ipv6Token{match{p, end}, match{p, q}, match{q + 1, end}}, true
			}
		}
		if !ok {
			if end := hexColonEnd(s, p, ahead); end >= 0 {
				token, ok = ipv6Token{match{p, end}, match{-1, -1}, match{p, end}}, true
			}
		}
		if ok && token.whole.end > p {
			each(token)
			p = token.whole.end
			continue
		}
		p += size
	}
}

// ipv6PrefixEnd returns the index of the colon after a network prefix at p (`[a-zA-Z][a-zA-Z0-9+\-]{0,10}` or
// `<[a-z0-9\-]{1,30}>`), -1 if there is none.
func ipv6PrefixEnd(s string, p int) int {
	if isASCIILetter(s[p]) {
		i := p + 1
		for i < len(s) && (isASCIIAlnum(s[i]) || s[i] == '+' || s[i] == '-') {
			i++
		}
		if i-p <= 11 && byteAt(s, i) == ':' {
			return i
		}
		return -1
	}
	if s[p] == '<' {
		i := p + 1
		for i < len(s) && (s[i] >= 'a' && s[i] <= 'z' || isASCIIDigit(s[i]) || s[i] == '-') {
			i++
		}
		if n := i - p - 1; n >= 1 && n <= 30 && byteAt(s, i) == '>' && byteAt(s, i+1) == ':' {
			return i + 1
		}
	}
	return -1
}

// -------------------------------------------------------------------------------------------------------- Base64

func isBase64Byte(c byte) bool {
	return isASCIIAlnum(c) || c == '+' || c == '/' || c == '_' || c == '-'
}

// findBase64 is `(?<![A-Za-z0-9+/_\-])[A-Za-z0-9+/_\-]{32,}={0,2}(?![A-Za-z0-9+/=_\-])`: the lookbehind excludes the
// run's own class, so a match is a whole run; fewer "=" than follow would leave one next, which the lookahead excludes.
func findBase64(s string, each func(m match)) {
	for p := 0; p < len(s); {
		if !isBase64Byte(s[p]) {
			p++
			continue
		}
		i := p
		for i < len(s) && isBase64Byte(s[i]) {
			i++
		}
		end := i
		for end < len(s) && s[end] == '=' && end-i < 2 {
			end++
		}
		if next := byteAt(s, end); i-p >= 32 && next != '=' && !isBase64Byte(next) {
			each(match{p, end})
		}
		p = i
	}
}

// -------------------------------------------------------------------------------------------------------- Domain

// domainRules are the two domain patterns: LogRedactor's
// `(?<![\w.\-])(?:[a-zA-Z0-9](?:[a-zA-Z0-9\-]{0,61}[a-zA-Z0-9])?\.)+([a-z]{2,63})\.?(?![\w\-])` and the report's,
// which also skips a name right after "<" and takes an upper-case top-level domain.
type domainRules struct {
	notAfterLT bool
	upperTLD   bool
}

func (d domainRules) tldByte(c byte) bool {
	return c >= 'a' && c <= 'z' || d.upperTLD && c >= 'A' && c <= 'Z'
}

// findDomains finds the domains with their top-level domain (the second match). A label is a whole run of
// `[a-zA-Z0-9\-]`, since it must be followed by a dot; the labels are taken greedily and given back one by one, the
// top-level domain must be its whole run of letters (a shorter one leaves a letter next), and the final dot is tried
// before its absence.
func findDomains(s string, rules domainRules, each func(m, tld match)) {
	ahead := func(i int) bool { c := byteAt(s, i); return !isJavaWordByte(c) && c != '-' }
	var labelEnds []int
	for p := 0; p < len(s); p++ {
		if !isASCIIAlnum(s[p]) {
			continue
		}
		if prev := byteAt(s, p-1); isJavaWordByte(prev) || prev == '.' || prev == '-' || rules.notAfterLT && prev == '<' {
			continue
		}
		labelEnds = labelEnds[:0]
		for i := p; ; {
			j := i
			for j < len(s) && (isASCIIAlnum(s[j]) || s[j] == '-') {
				j++
			}
			if j == i || j-i > 63 || s[i] == '-' || s[j-1] == '-' || byteAt(s, j) != '.' {
				break
			}
			i = j + 1
			labelEnds = append(labelEnds, i)
		}
		found := false
		for k := len(labelEnds) - 1; k >= 0 && !found; k-- {
			t := labelEnds[k]
			e := t
			for e < len(s) && rules.tldByte(s[e]) {
				e++
			}
			if n := e - t; n < 2 || n > 63 {
				continue
			}
			switch {
			case byteAt(s, e) == '.' && ahead(e+1):
				each(match{p, e + 1}, match{t, e})
				p, found = e, true
			case ahead(e):
				each(match{p, e}, match{t, e})
				p, found = e-1, true
			}
		}
	}
}

// ----------------------------------------------------------------------------------------------- Destination lines

// logDestinationWords are LogRedactor's `(?i)connection (?:to|from)|domain|dns|exchang|lookup|resolv|sniff`.
var logDestinationWords = []string{"connection to", "connection from", "domain", "dns", "exchang", "lookup", "resolv", "sniff"}

// reportDestinationWords are the report's own beyond them (Xray's wording).
var reportDestinationWords = append(append([]string{}, logDestinationWords...),
	"connect request to", "taking detour", "dialing", "creating connection to", "tunneling request",
	"tunnelling request", "received request for", "accepted tcp:", "accepted udp:", "connection opened to",
	"default route for")

func containsAny(lower string, words []string) bool {
	for _, w := range words {
		if strings.Contains(lower, w) {
			return true
		}
	}
	return false
}

// isReportDestinationLine is the report's DESTINATION_LINE, with its last alternative
// `(?<![\w/])(?:tcp|udp):(?=[a-z0-9\[])` (case-insensitive) checked by hand.
func isReportDestinationLine(s, lower string) bool {
	if containsAny(lower, reportDestinationWords) {
		return true
	}
	for _, proto := range []string{"tcp:", "udp:"} {
		for from := 0; ; {
			i := strings.Index(lower[from:], proto)
			if i < 0 {
				break
			}
			i += from
			from = i + 1
			// lower has the bytes of s where they are ASCII; a non-ASCII byte is in no class here.
			if prev := byteAt(lower, i-1); isJavaWordByte(prev) || prev == '/' {
				continue
			}
			if next := byteAt(lower, i+4); next >= 'a' && next <= 'z' || isASCIIDigit(next) || next == '[' {
				return true
			}
		}
	}
	return false
}

// asciiLower lowercases the ASCII letters only, so every byte keeps its index (Java's (?i) without UNICODE_CASE).
func asciiLower(s string) string {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c >= 'A' && c <= 'Z' {
			b := []byte(s)
			for j := i; j < len(b); j++ {
				if b[j] >= 'A' && b[j] <= 'Z' {
					b[j] += 'a' - 'A'
				}
			}
			return string(b)
		}
	}
	return s
}

// ------------------------------------------------------------------------------------------- Case-insensitive text

// foldRune is the case Java's (?iu) compares: the lower case of the upper case ("I" and "ı" are one, so are "Σ", "σ"
// and "ς").
func foldRune(r rune) rune { return unicode.ToLower(unicode.ToUpper(r)) }

// folded is a line as runes for the case-insensitive literal matchers: the runes, their folded case (foldRune) and the
// byte offset of every rune (one more at the end).
type folded struct {
	runes, lower []rune
	offs         []int
}

func fold(s string) *folded {
	f := &folded{runes: make([]rune, 0, len(s)), lower: make([]rune, 0, len(s)), offs: make([]int, 0, len(s)+1)}
	for i, r := range s {
		f.runes = append(f.runes, r)
		f.lower = append(f.lower, foldRune(r))
		f.offs = append(f.offs, i)
	}
	f.offs = append(f.offs, len(s))
	return f
}

func (f *folded) at(i int) rune {
	if i < 0 || i >= len(f.runes) {
		return utf8.RuneError
	}
	return f.runes[i]
}

func (f *folded) hasAt(p int, lit []rune) bool {
	if p+len(lit) > len(f.lower) {
		return false
	}
	for i, r := range lit {
		if f.lower[p+i] != r {
			return false
		}
	}
	return true
}

func foldRunes(s string) []rune {
	out := []rune(s)
	for i, r := range out {
		out[i] = foldRune(r)
	}
	return out
}

// ------------------------------------------------------------------------------------------------------- Secrets

type secretKind int

const (
	secretAnywhere secretKind = iota // minAnywhere characters and more, not all digits: anywhere
	secretDigits                     // as long, all digits: not inside a longer number
	secretToken                      // shorter: a whole token
)

// secretGroup is one of the report's secret patterns: the alternation of its values, longest first, case-insensitive.
// The values are indexed by their first lower-case rune and keep the global longest-first order in each list.
type secretGroup struct {
	kind    secretKind
	byFirst map[rune][][]rune
}

func newSecretGroup(kind secretKind, values []string) *secretGroup {
	if len(values) == 0 {
		return nil
	}
	g := &secretGroup{kind: kind, byFirst: map[rune][][]rune{}}
	for _, v := range values {
		lit := foldRunes(v)
		g.byFirst[lit[0]] = append(g.byFirst[lit[0]], lit)
	}
	return g
}

func (g *secretGroup) before(f *folded, p int) bool {
	prev := f.at(p - 1)
	if p > 1 && prev == '.' && unicode.IsNumber(f.at(p-2)) {
		return false
	}
	switch g.kind {
	case secretDigits:
		return p == 0 || !unicode.IsNumber(prev)
	case secretToken:
		return p == 0 || !isWord(prev)
	}
	return true
}

func (g *secretGroup) after(f *folded, e int) bool {
	next := f.at(e)
	if e+1 < len(f.runes) && next == '.' && unicode.IsNumber(f.at(e+1)) {
		return false
	}
	switch g.kind {
	case secretDigits:
		return e >= len(f.runes) || !unicode.IsNumber(next)
	case secretToken:
		return e >= len(f.runes) || !isWord(next)
	}
	return true
}

// matchAt returns the end of the longest value of the group at rune p whose lookarounds hold, -1 for none.
func (g *secretGroup) matchAt(f *folded, p int) int {
	candidates := g.byFirst[f.lower[p]]
	if len(candidates) == 0 || g.kind != secretAnywhere && !g.before(f, p) {
		return -1
	}
	for _, lit := range candidates {
		if f.hasAt(p, lit) && (g.kind == secretAnywhere || g.after(f, p+len(lit))) {
			return p + len(lit)
		}
	}
	return -1
}

// find calls each with the rune ranges the pattern's find() loop returns. skip, when set, gives the end of a label
// that starts at a rune (the label alternative tried first in the kept-text patterns), or -1.
func (g *secretGroup) find(f *folded, skip func(p int) int, each func(m match)) {
	for p := 0; p < len(f.runes); {
		if skip != nil {
			if e := skip(p); e > p {
				p = e
				continue
			}
		}
		if e := g.matchAt(f, p); e > p {
			each(match{p, e})
			p = e
			continue
		}
		p++
	}
}

// ---------------------------------------------------------------------------------------------- Whole-word names

// nameSet is the report's `names` pattern:
// `(?iu)(?<![\p{L}\p{N}_.\-])((?:[\p{L}\p{N}_\-]+\.)*)(KNOWN)(?![\p{L}\p{N}_\-]|\.[\p{L}\p{N}_\-])` with the known
// names longest first. A known name sits at the start or after the last of the subdomain labels, which the greedy
// prefix gives back one by one; at one start the longest known name wins.
type nameSet struct {
	known   map[string]string // folded name → the name as given
	lengths map[int]bool      // in runes
	maxLen  int
	firsts  map[rune]bool // the folded first runes
	// extra are the runes of the known names other than label runes and ".": ":" of IPv6 addresses, "·" or an emoji
	// of IDN names. A name may start at one, holds it, and may end before it, like the lookahead allows.
	extra map[rune]bool
}

func newNameSet(names []string) *nameSet {
	if len(names) == 0 {
		return nil
	}
	n := &nameSet{known: map[string]string{}, lengths: map[int]bool{}, firsts: map[rune]bool{}, extra: map[rune]bool{}}
	for _, name := range names {
		runes := foldRunes(name)
		if len(runes) == 0 {
			continue
		}
		if _, ok := n.known[string(runes)]; !ok {
			n.known[string(runes)] = name
		}
		n.lengths[len(runes)] = true
		n.maxLen = max(n.maxLen, len(runes))
		n.firsts[runes[0]] = true
		for _, r := range runes {
			if !isLabelRune(r) && r != '.' {
				n.extra[r] = true
			}
		}
	}
	return n
}

func isLabelRune(r rune) bool { return isWord(r) || r == '-' }

// find calls each with the match (rune range) and the known name it is.
func (n *nameSet) find(f *folded, each func(m match, name string)) {
	count := len(f.runes)
	var dots, bounds []int
	for p := 0; p < count; p++ {
		r := f.runes[p]
		if !isLabelRune(r) {
			// No subdomain label starts here: only a known name that starts with this rune.
			if !n.firsts[f.lower[p]] {
				continue
			}
		}
		if prev := f.at(p - 1); p > 0 && (isLabelRune(prev) || prev == '.') {
			continue
		}
		// The run a name and its subdomain labels can span, the starts of the names (after each "label.") and the
		// ends the lookahead allows inside the run (before a "." that no label character follows, before any other
		// rune of a name, and its end). Once the labels end, no name reaches past the last start plus the longest name.
		dots, bounds = dots[:0], bounds[:0]
		dots = append(dots, p)
		labels := true
		e := p
		for ; e < count; e++ {
			c := f.runes[e]
			if !labels && e > dots[len(dots)-1]+n.maxLen {
				break
			}
			if c == '.' || n.extra[f.lower[e]] {
				if c != '.' || !isLabelRune(f.at(e+1)) {
					bounds = append(bounds, e)
				}
				if c == '.' && labels && e > dots[len(dots)-1] {
					dots = append(dots, e+1)
				} else if c != '.' || e == dots[len(dots)-1] {
					labels = false
				}
				continue
			}
			if !isLabelRune(c) {
				break
			}
		}
		bounds = append(bounds, e)
		found := false
		for d := len(dots) - 1; d >= 0 && !found; d-- {
			start := dots[d]
			// The ends in (start, start+maxLen], longest first.
			hi := sort.SearchInts(bounds, start+n.maxLen+1)
			for b := hi - 1; b >= 0 && bounds[b] > start; b-- {
				end := bounds[b]
				if !n.lengths[end-start] {
					continue
				}
				if name, ok := n.known[string(f.lower[start:end])]; ok {
					each(match{p, end}, name)
					p, found = end-1, true
					break
				}
			}
		}
	}
}

// --------------------------------------------------------------------------------------------- Exact-case tokens

// tokenSet is `(?<![\p{L}\p{N}_])(?:NAMES)(?![\p{L}\p{N}_])` with the names longest first, case as written.
type tokenSet struct {
	byFirst map[rune][]string
}

func newTokenSet(names []string) *tokenSet {
	if len(names) == 0 {
		return nil
	}
	sorted := append([]string(nil), names...)
	sort.SliceStable(sorted, func(i, j int) bool { return utf16Len(sorted[i]) > utf16Len(sorted[j]) })
	t := &tokenSet{byFirst: map[rune][]string{}}
	for _, name := range sorted {
		r, _ := utf8.DecodeRuneInString(name)
		t.byFirst[r] = append(t.byFirst[r], name)
	}
	return t
}

func (t *tokenSet) find(s string, each func(m match)) {
	for p := 0; p < len(s); {
		r, size := utf8.DecodeRuneInString(s[p:])
		candidates := t.byFirst[r]
		if len(candidates) > 0 && (p == 0 || !isWord(runeBefore(s, p))) {
			matched := false
			for _, name := range candidates {
				if strings.HasPrefix(s[p:], name) {
					if e := p + len(name); e >= len(s) || !isWord(runeAt(s, e)) {
						each(match{p, e})
						p, matched = e, true
						break
					}
				}
			}
			if matched {
				continue
			}
		}
		p += size
	}
}
