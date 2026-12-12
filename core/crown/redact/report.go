// Package redact is the report editor (GLOSSARY «Редактор отчётов»): it cleans the «Починка» report and the
// Пакет журнала of secrets before they leave the device (connection-repair «Отчёт без секретов», design.md D8).
//
// The behavior follows ReportRedactor.kt and LogRedactor.kt of FolkiDevv/Crown (ADR 0003). Their Java regular
// expressions with lookbehind, lookahead and backreferences are matched here by scanners (scan.go) that find what the
// Java pattern finds; the plain ones run on RE2.
package redact

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// Redactor cleans the lines of one report. Every line goes through a pass of its own that the log export does not have
// and then through LogRedactor with the destinations hidden (see Redact). The own pass turns the addresses and domains
// of the user's servers (anywhere in the text), the host of any URL and the subscription links into labels:
// `<server-1>`, `<host-1>`, `<subscription-1>`, `<subscription-1-host>`. A name gets the same label everywhere in one
// report, so the specialist still sees which lines speak of the same server.
//
// The secret values of the user's profiles (passwords, UUIDs, keys, gRPC service names… — SecretValues) become
// `<redacted>` wherever they are, whatever the text around them: the cores also print them in their own words.
//
// One instance per report: the labels of the hosts not known in advance are given out as they are met. A Redactor is
// safe for concurrent use, but lines cleaned in parallel get those labels in no fixed order.
type Redactor struct {
	mu    sync.Mutex
	log   LogRedactor
	hosts int

	// labels maps a normalized name to its label: the servers first, then the hosts of subscription links, then the
	// hosts met in URLs.
	labels map[string]string

	// links are the subscription links, longest first so that a link that is the start of another is not cut out of it.
	links []link

	// names are the known names and addresses anywhere in free text, as whole words, the longest first: dotted names,
	// addresses and single-label names ("mybox7", even "vpn": a server called so turns that word of the log into its
	// label too — the spec allows no address of the user's servers in the report).
	names *nameSet

	// otherLabels maps the display name of a profile that is not an own server to the label of its server; otherNames
	// are those names as whole tokens, case as written, and ownNames the own servers' display names, inside which
	// another profile's name stays.
	otherLabels map[string]string
	otherNames  *tokenSet
	ownNames    *tokenSet

	// secrets are the known secret values in their three patterns (see secretGroups).
	secrets []*secretGroup
}

type link struct{ link, label string }

// New makes the redactor of one report. servers are the names of the user's servers (ServerNames), subscriptions the
// subscription links, secrets the secret values of the profiles (SecretValues).
//
// named (the Пакет журнала, telemetry spec «Пакет журнала»): server names (as in servers) of the own subscriptions →
// their display names. Such a server becomes `<server:Имя>` (NamedLabel) instead of `<server-N>`; the other servers
// are numbered among themselves. Empty (the «Починка» export): every server is numbered.
//
// others: the display names of the other profiles (foreign, manual, Custom) → their server. Such a name leaves the
// device only as its server's label.
func New(servers, subscriptions, secrets []string, named, others map[string]string) *Redactor {
	r := &Redactor{log: LogRedactor{HideDestinations: true}, labels: map[string]string{}, otherLabels: map[string]string{}}
	putIfAbsent := func(m map[string]string, k, v string) {
		if _, ok := m[k]; !ok {
			m[k] = v
		}
	}
	// Every spelling of a server gets its label: IPv6 compressed / full / zero-padded, IDN as Unicode and punycode.
	var order []string // the keys of labels in the order they were given, for the names pattern
	putLabel := func(form, label string) {
		if _, ok := r.labels[form]; !ok {
			r.labels[form] = label
			order = append(order, form)
		}
	}
	ownLabels := map[string]string{}
	for _, server := range sortedKeys(named) {
		name := nameOf(server)
		if name == "" {
			continue
		}
		if label := NamedLabel(named[server], name); label != "" {
			putIfAbsent(ownLabels, name, label)
		}
	}
	numbered := 0
	for _, name := range distinct(mapNonEmpty(servers, nameOf)) {
		label, ok := ownLabels[name]
		if !ok {
			numbered++
			label = "<server-" + strconv.Itoa(numbered) + ">"
		}
		for _, form := range Forms(name) {
			putLabel(form, label)
		}
	}
	distinctLinks := distinct(mapNonEmpty(subscriptions, strings.TrimSpace))
	for i, l := range distinctLinks {
		r.links = append(r.links, link{l, "<subscription-" + strconv.Itoa(i+1) + ">"})
	}
	sort.SliceStable(r.links, func(i, j int) bool { return utf16Len(r.links[i].link) > utf16Len(r.links[j].link) })
	for i, l := range distinctLinks {
		host := HostOf(l)
		if host == "" {
			continue
		}
		if name := nameOf(host); name != "" {
			for _, form := range Forms(name) {
				putLabel(form, "<subscription-"+strconv.Itoa(i+1)+"-host>")
			}
		}
	}
	// A known name as a whole word; a subdomain of a server's domain names the server too: "cdn.vpn.example.com" or
	// "узел.vpn.example.com" becomes the label of "vpn.example.com". Word edges and subdomain labels are Unicode
	// letters and digits (IDN, Cyrillic names; punycode is ASCII); a colon may come before a name ("tcp:host:443").
	r.names = newNameSet(order)
	// The names of the other profiles leave the device only as their server's label: a name often is the address or
	// holds it, and other servers' names never leave it (spec «Свои и чужие серверы»). An own profile's name may (it is
	// its label); a name that is also an own name is left to it.
	own := map[string]bool{}
	var ownList []string
	for _, display := range sortedValues(named) {
		if d := strings.TrimSpace(display); d != "" && !own[d] {
			own[d] = true
			ownList = append(ownList, d)
		}
	}
	var otherList []string
	for _, display := range sortedKeys(others) {
		name := OtherName(display)
		if name == "" || own[name] {
			continue
		}
		server := nameOf(others[display])
		if server == "" {
			continue
		}
		label, ok := r.labels[server]
		if !ok {
			continue
		}
		if _, have := r.otherLabels[name]; !have {
			r.otherLabels[name] = label
			otherList = append(otherList, name)
		}
	}
	r.otherNames = newTokenSet(otherList)
	if r.otherNames != nil {
		r.ownNames = newTokenSet(ownList)
	}
	r.secrets = secretGroups(distinct(mapNonEmpty(secrets, strings.TrimSpace)))
	return r
}

// minAnywhere: secret values this long are replaced anywhere, even inside a longer word; shorter ones as a whole token.
const minAnywhere = 6

// secretGroups sorts the known secret values, longest first, into their patterns. Every length is masked — a password
// "12345" or "7" too: minAnywhere characters and more anywhere (a number of digits only: not inside a longer number),
// shorter ones as a whole token (not inside a word or a number: "17", "7ms", "v7", "1.7", "10.0.0.7" stay). A user with
// a one-character password sees that character standing alone in the log masked as well: privacy first.
func secretGroups(values []string) []*secretGroup {
	sorted := append([]string(nil), values...)
	sort.SliceStable(sorted, func(i, j int) bool { return utf16Len(sorted[i]) > utf16Len(sorted[j]) })
	var anywhere, digits, short []string
	for _, v := range sorted {
		switch {
		case utf16Len(v) < minAnywhere:
			short = append(short, v)
		case allRunes(v, unicode.IsDigit):
			digits = append(digits, v)
		default:
			anywhere = append(anywhere, v)
		}
	}
	var out []*secretGroup
	for _, g := range []*secretGroup{newSecretGroup(secretAnywhere, anywhere), newSecretGroup(secretDigits, digits), newSecretGroup(secretToken, short)} {
		if g != nil {
			out = append(out, g)
		}
	}
	return out
}

// kind orders the sensitivity of a span: a secret is the most sensitive.
type kind int

const (
	kindLabel kind = iota
	kindIP
	kindHost
	kindServer
	kindSecret
)

// span is a stretch of the line (bytes) and what replaces it.
type span struct {
	start, end int
	kind       kind
	text       string
}

func kindOf(label string) kind {
	if strings.HasPrefix(label, "<host-") {
		return kindHost
	}
	return kindServer
}

// Redact cleans one line. First the own pass, on the ORIGINAL text: every matcher — the subscription links, the labels
// already there, whole URLs (scheme, credentials, host, port, the rest), IPv6 addresses (also after a network prefix),
// the known names, the destinations Xray names in its own words, the known secrets — collects spans of the same text,
// the overlaps are resolved and each span becomes an opaque placeholder. Then LogRedactor on what is left, which
// cannot alter a placeholder; then the placeholders become their labels. No matcher sees text another one rewrote, so
// a secret that is part of a server name, spelled like a URL scheme or shaped like an IP or a UUID cannot hide a name,
// a URL or itself.
func (r *Redactor) Redact(line string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.redact(line)
}

// RedactText cleans every line of text; the lines are joined with "\n".
func (r *Redactor) RedactText(text string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return eachLine(text, r.redact)
}

func (r *Redactor) redact(line string) string {
	// JSON writers escape "/" as "\/": URLs in JSON must look like URLs to the patterns.
	original := strings.ReplaceAll(line, `\/`, "/")
	var replacements []string
	s := resolve(original, r.spans(original), func(text string) string {
		replacements = append(replacements, text)
		return placeholder(len(replacements) - 1)
	})
	s = r.log.Redact(s)
	if containsAny(asciiLower(s), camelSecretWords) {
		s = camelSecret.replace(s, func(quote, key, separator, value string) string {
			if strings.HasPrefix(value, "[") {
				return quote + key + quote + separator + `["<redacted>"]`
			}
			return quote + key + quote + separator + `"<redacted>"`
		})
	}
	if len(replacements) == 0 {
		return s
	}
	return replacePlaceholders(s, replacements)
}

func (r *Redactor) spans(s string) []span {
	var out []span
	// Only a generated label already in the line is kept as it is; every other replacement — also one that rebuilds
	// its text unchanged, as a pathless loopback URL — has the secrets in its kept text masked.
	add := func(start, end int, k kind, text string, generated bool) {
		if !generated {
			text = r.maskKept(text)
		}
		out = append(out, span{start, end, k, text})
	}
	// A subscription link whole (it is a secret: its path holds the token).
	for _, l := range r.links {
		for from := 0; ; {
			at := strings.Index(s[from:], l.link)
			if at < 0 {
				break
			}
			at += from
			add(at, at+len(l.link), kindSecret, l.label, false)
			from = at + len(l.link)
		}
	}
	// The labels already in the line stay as they are; nothing inside them is matched (a server "x", a secret
	// "redacted").
	if strings.Contains(s, "<") {
		for _, m := range labelPattern.FindAllStringIndex(s, -1) {
			add(m[0], m[1], kindLabel, s[m[0]:m[1]], true)
		}
	}
	// A URL is rebuilt whole, never copied, as LogRedactor would write it: the credentials (up to the last "@" before
	// the host — a password may hold one) become "<redacted>@", the host its label, the port stays, anything after it
	// "/<redacted>". A scheme that is a secret ("https", "foo.bar", "pw-1.2.3.4") is masked with it.
	if strings.Contains(s, "://") {
		for _, m := range reportURL.FindAllStringSubmatchIndex(s, -1) {
			group := func(i int) string {
				if m[2*i] < 0 {
					return ""
				}
				return s[m[2*i]:m[2*i+1]]
			}
			scheme := group(1)
			if r.isSecret(scheme) {
				scheme = "<redacted>"
			}
			credentials := ""
			if m[2*urlCredentials] >= 0 {
				credentials = "<redacted>@"
			}
			host := group(urlHost)
			label := r.labelFor(host)
			rest := ""
			if group(urlRest) != "" {
				rest = "/<redacted>"
			}
			k := kindLabel
			if label != host {
				k = kindOf(label)
			}
			add(m[0], m[1], k, scheme+"://"+credentials+label+group(urlPort)+rest, false)
		}
	}
	// An IPv6 address in any spelling, also after a network prefix ("tcp:fd00:0::1"); "fdab:beef::1" is an address as
	// a whole. After such a prefix LogRedactor's IPv6 rule does not see an address at all, so a public one is masked
	// here; a prefix that is a secret ("tcp" as a password) is masked with it.
	findIPv6Tokens(s, func(t ipv6Token) {
		whole := CanonicalIPv6(strings.ToLower(s[t.whole.start:t.whole.end]))
		prefix, hasPrefix := "", false
		if whole == "" && t.prefix.start >= 0 {
			prefix, hasPrefix = s[t.prefix.start:t.prefix.end], true
		}
		canonical := whole
		if canonical == "" {
			if canonical = CanonicalIPv6(strings.ToLower(s[t.address.start:t.address.end])); canonical == "" {
				return
			}
		}
		label, known := r.labels[canonical]
		replacement, k := label, kindIP
		if known {
			k = kindOf(label)
		} else if hasPrefix && !isPrivateIPv6(canonical) {
			replacement = "<ip>"
		} else {
			return
		}
		if hasPrefix {
			if r.isSecret(prefix) {
				prefix = "<redacted>"
			}
			replacement = prefix + ":" + replacement
		}
		add(t.whole.start, t.whole.end, k, replacement, false)
	})
	var f *folded
	if r.names != nil || len(r.secrets) > 0 {
		f = fold(s)
	}
	if r.names != nil {
		r.names.find(f, func(m match, name string) {
			if label, ok := r.labels[name]; ok {
				add(f.offs[m.start], f.offs[m.end], kindOf(label), label, false)
			}
		})
	}
	if r.otherNames != nil {
		var inOwn []match
		ownDone := false
		r.otherNames.find(s, func(m match) {
			if !ownDone {
				ownDone = true
				if r.ownNames != nil {
					r.ownNames.find(s, func(o match) { inOwn = append(inOwn, o) })
				}
			}
			for _, o := range inOwn {
				if m.start >= o.start && m.end <= o.end {
					return
				}
			}
			if label, ok := r.otherLabels[s[m.start:m.end]]; ok {
				add(m.start, m.end, kindServer, label, false)
			}
		})
	}
	// The domains of a destination line, decided on the ORIGINAL line: LogRedactor's own destination words ("lookup",
	// "connection to", "dns"…) and the ones Xray uses ("TCP Connect request to tcp:site:443", "taking detour [proxy]
	// for [tcp:site:443]"). Once a destination word is itself a secret and becomes a placeholder, LogRedactor no
	// longer sees the line as one — so the domains are hidden here, before.
	if isReportDestinationLine(s, asciiLower(s)) {
		findDomains(s, domainRules{notAfterLT: true, upperTLD: true}, func(m, tld match) {
			// A top-level domain that is a single-label server ("foo.mybox." in a lookup) is that server's label.
			if label, ok := r.labels[strings.ToLower(s[tld.start:tld.end])]; ok {
				add(m.start, m.end, kindOf(label), "<domain>."+label, false)
				return
			}
			add(m.start, m.end, kindHost, "<domain>."+s[tld.start:tld.end], false)
		})
	}
	for _, g := range r.secrets {
		g.find(f, nil, func(m match) { add(f.offs[m.start], f.offs[m.end], kindSecret, "<redacted>", false) })
	}
	return out
}

// isSecret tells whether a known secret is in text.
func (r *Redactor) isSecret(text string) bool {
	if len(r.secrets) == 0 || text == "" {
		return false
	}
	f := fold(text)
	for _, g := range r.secrets {
		for p := range f.runes {
			if g.matchAt(f, p) > p {
				return true
			}
		}
	}
	return false
}

// maskKept masks the known names and secrets in the text a replacement keeps — a URL keeps its scheme, a loopback host
// and its port, a destination its top-level domain, an IPv6 address its network prefix: none of them may be a server
// address or a secret (the span of a name or a secret inside the replaced text is dropped by resolve). The labels in it
// are skipped. Kotlin masks only the secrets there; a known name left so is a leak.
func (r *Redactor) maskKept(text string) string {
	if r.names != nil {
		f := fold(text)
		var labels []match // rune ranges
		if strings.Contains(text, "<") {
			for _, m := range keptLabelPattern.FindAllStringIndex(text, -1) {
				labels = append(labels, match{utf8.RuneCountInString(text[:m[0]]), utf8.RuneCountInString(text[:m[1]])})
			}
		}
		var b strings.Builder
		last, any := 0, false
		r.names.find(f, func(m match, name string) {
			for _, l := range labels {
				if m.start < l.end && l.start < m.end {
					return
				}
			}
			if label, ok := r.labels[name]; ok {
				any = true
				b.WriteString(text[last:f.offs[m.start]])
				b.WriteString(label)
				last = f.offs[m.end]
			}
		})
		if any {
			b.WriteString(text[last:])
			text = b.String()
		}
	}
	for _, g := range r.secrets {
		f := fold(text)
		labelEnds := map[int]int{} // rune start → rune end
		if strings.Contains(text, "<") {
			for _, m := range labelPattern.FindAllStringIndex(text, -1) {
				labelEnds[utf8.RuneCountInString(text[:m[0]])] = utf8.RuneCountInString(text[:m[1]])
			}
		}
		var b strings.Builder
		last, any := 0, false
		g.find(f, func(p int) int {
			if e, ok := labelEnds[p]; ok {
				return e
			}
			return -1
		}, func(m match) {
			any = true
			b.WriteString(text[last:f.offs[m.start]])
			b.WriteString("<redacted>")
			last = f.offs[m.end]
		})
		if any {
			b.WriteString(text[last:])
			text = b.String()
		}
	}
	return text
}

// resolve replaces the spans once. Of overlapping spans the one that contains the other wins (a URL over the secret
// that is its scheme, a server name over the secret that is part of it, a label over a name inside it); spans that
// overlap in part become one, replaced as the more sensitive of the two (secret > server > host > IP).
func resolve(s string, found []span, wrap func(string) string) string {
	if len(found) == 0 {
		return s
	}
	sort.SliceStable(found, func(i, j int) bool {
		a, b := found[i], found[j]
		if a.start != b.start {
			return a.start < b.start
		}
		if la, lb := a.end-a.start, b.end-b.start; la != lb {
			return la > lb
		}
		return a.kind > b.kind
	})
	chosen := make([]span, 0, len(found))
	for _, sp := range found {
		if len(chosen) == 0 || sp.start >= chosen[len(chosen)-1].end {
			chosen = append(chosen, sp)
			continue
		}
		last := chosen[len(chosen)-1]
		if sp.end <= last.end {
			continue
		}
		top := last
		if sp.kind > last.kind {
			top = sp
		}
		text := top.text
		if top.kind == kindSecret || top.kind == kindLabel {
			text = "<redacted>"
		}
		chosen[len(chosen)-1] = span{last.start, sp.end, top.kind, text}
	}
	// Left to right, so the placeholders are numbered in reading order.
	var b strings.Builder
	b.Grow(len(s))
	last := 0
	for _, sp := range chosen {
		b.WriteString(s[last:sp.start])
		b.WriteString(wrap(sp.text))
		last = sp.end
	}
	b.WriteString(s[last:])
	return b.String()
}

// The placeholder of a replacement while LogRedactor runs: private-use characters around letters g–z only — no digit,
// no hex letter, nothing shaped like an IP, a UUID, a key or a domain that a LogRedactor rule could take. The letters
// are the index in base 20.
const (
	placeholderOpen  = ''
	placeholderClose = ''
	placeholderBase  = 20
)

func placeholder(index int) string {
	var letters []byte
	for n := index; ; {
		letters = append(letters, byte('g'+n%placeholderBase))
		if n /= placeholderBase; n == 0 {
			break
		}
	}
	for i, j := 0, len(letters)-1; i < j; i, j = i+1, j-1 {
		letters[i], letters[j] = letters[j], letters[i]
	}
	return string(placeholderOpen) + string(letters) + string(placeholderClose)
}

var placeholderPattern = regexp.MustCompile("([g-z]+)")

func replacePlaceholders(s string, replacements []string) string {
	return replaceGroups(placeholderPattern, s, func(g func(int) string) string {
		n := 0
		for _, c := range g(1) {
			n = n*placeholderBase + int(c-'g')
			if n > len(replacements) {
				break
			}
		}
		if n < len(replacements) {
			return replacements[n]
		}
		return "<redacted>"
	})
}

// labelFor returns the label of a URL's host. Every host but loopback gets one, also a name free text would not take
// for a host (a single label such as "gateway" in `http://gateway:8080/`): inside a URL it is a host for sure.
func (r *Redactor) labelFor(host string) string {
	trimmed := strings.TrimSpace(host)
	name := Normalize(host)
	if name == "" {
		name = strings.ToLower(strings.TrimRight(strings.TrimSuffix(strings.TrimPrefix(trimmed, "["), "]"), "."))
	}
	if name == "" {
		return host
	}
	// A scoped IPv6 address ("[fe80::1%25wlan0]") is that address for the lookups and the label; the whole host gets
	// the label. Only a bracketed host has a zone: elsewhere "%" is part of the name ("localhost%2Eevil.com").
	unzoned := name
	if strings.HasPrefix(trimmed, "[") {
		unzoned = substringBefore(name, "%")
	}
	// An IPv6 address is looked up and stored under its RFC 5952 spelling, so every spelling of it shares one label.
	address := CanonicalIPv6(unzoned)
	if address == "" {
		address = unzoned
	}
	// A configured server keeps its label even on loopback; another spelling of a known address or name (punycode)
	// has its label already.
	if label, ok := r.labels[address]; ok {
		return label
	}
	for _, form := range Forms(address) {
		if label, ok := r.labels[form]; ok {
			return label
		}
	}
	if isLoopback(address) {
		// Loopback stays readable, but not a zone id, which may spell anything ("[::1%25vpn.example.com]").
		if unzoned != name {
			return "[" + unzoned + "]"
		}
		return host
	}
	r.hosts++
	label := "<host-" + strconv.Itoa(r.hosts) + ">"
	r.labels[address] = label
	return label
}

// The groups of reportURL.
const (
	urlCredentials = 2
	urlHost        = 3
	urlPort        = 4
	urlRest        = 5
)

var (
	// labelPattern: the labels LogRedactor and the own pass put in the text; kept whole, nothing inside them is matched.
	labelPattern = regexp.MustCompile(`<(?:redacted|uuid|ip|key|domain|(?:server|host|subscription)-\d+(?:-host)?)>`)

	// keptLabelPattern: those and the named labels `<server:Имя>` (NamedLabel), which the name pass of maskKept must not
	// rewrite: a word of a display name may be another server's single-label name. The secrets in a named label are
	// still masked, as in Kotlin.
	keptLabelPattern = regexp.MustCompile(labelPattern.String() + `|<server:[^<>]+>`)

	// reportURL is a URL: scheme (group 1, RFC 3986), credentials (group 2, up to the last "@" before the host — a
	// password may hold one), host (group 3: a bracketed IPv6 address, which may carry a zone id, or a name / IPv4
	// address), port (group 4) and the rest (group 5: path, query, fragment — what LogRedactor writes as "/<redacted>").
	reportURL = regexp.MustCompile(`\b([a-zA-Z][a-zA-Z0-9+.\-]*)://([^\s/?#"']*@)?(\[[0-9A-Fa-f:.]+(?:%[^\s\]/?#"'<>]*)?\]|[^\s/?#"'<>:@\[\]\\]+)(:\d{1,5})?([^\s"'<>]*)`)

	camelSecretWords = []string{"short", "server", "service", "verify", "seed", "mldsa65"}
)

func distinct(list []string) []string {
	seen := map[string]bool{}
	out := list[:0:0]
	for _, s := range list {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func mapNonEmpty(list []string, f func(string) string) []string {
	var out []string
	for _, s := range list {
		if v := f(s); v != "" {
			out = append(out, v)
		}
	}
	return out
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func sortedValues(m map[string]string) []string {
	values := make([]string, 0, len(m))
	for _, k := range sortedKeys(m) {
		values = append(values, m[k])
	}
	return values
}
