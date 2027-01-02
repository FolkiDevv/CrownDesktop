package subscription

import (
	"encoding/base64"
	"errors"
	"net"
	"net/url"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/idna"
)

// MaxTextBytes bounds what Classify reads: a pasted text, a QR code or a dropped file larger than this is refused.
const MaxTextBytes = 1 << 20

// maxURLBytes bounds one subscription URL.
const maxURLBytes = 8 << 10

var (
	// ErrNotHTTP: the text is not one http(s) URL.
	ErrNotHTTP = errors.New("subscription: not an http(s) URL")
	// ErrNoHost: the URL has no host.
	ErrNoHost = errors.New("subscription: the URL has no host")
)

// Preview checks that rawURL is one http(s) URL with a host and returns the host to show the user: lower case, without
// the user info, port, path, query or fragment, which may hold a token. It sends nothing.
func Preview(rawURL string) (string, error) {
	u, err := parseHTTP(rawURL)
	if err != nil {
		return "", err
	}
	return displayHost(u), nil
}

// displayHost is the host as the user should read it: an internationalized name in its ASCII (punycode) form, so a
// look-alike of another site in other letters cannot pass for it in the question.
func displayHost(u *url.URL) string {
	host := strings.ToLower(u.Hostname())
	if !isASCII(host) {
		if ascii, err := idna.Lookup.ToASCII(host); err == nil {
			host = ascii
		}
	}
	if strings.Contains(host, ":") {
		return "[" + host + "]"
	}
	return host
}

// parseHTTP is the strict check behind Preview: one line, no spaces or control characters, http or https, a host.
func parseHTTP(rawURL string) (*url.URL, error) {
	text := strings.TrimSpace(rawURL)
	if text == "" || len(text) > maxURLBytes || !utf8.ValidString(text) {
		return nil, ErrNotHTTP
	}
	for _, r := range text {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return nil, ErrNotHTTP
		}
	}
	lower := strings.ToLower(text)
	if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
		return nil, ErrNotHTTP
	}
	u, err := url.Parse(text)
	if err != nil {
		// url.Parse quotes the input in its error: never return it.
		return nil, ErrNotHTTP
	}
	if u.Scheme = strings.ToLower(u.Scheme); u.Scheme != "http" && u.Scheme != "https" {
		return nil, ErrNotHTTP
	}
	if u.Hostname() == "" || u.Opaque != "" {
		return nil, ErrNoHost
	}
	if host := u.Hostname(); !isASCII(host) {
		if _, err := idna.Lookup.ToASCII(host); err != nil {
			return nil, ErrNoHost
		}
	}
	if port := u.Port(); port != "" && !validPort(port) {
		return nil, ErrNoHost
	}
	return u, nil
}

func validPort(port string) bool {
	if len(port) > 5 {
		return false
	}
	n := 0
	for _, c := range port {
		if c < '0' || c > '9' {
			return false
		}
		n = n*10 + int(c-'0')
	}
	return n > 0 && n <= 65535
}

// Normalize is the form two links of the same subscription share (Crown::Import::Text::Normalize): no fragment, the
// scheme and host in lower case, no default port, no trailing slash, query parameters sorted. The user info stays: it
// tells two accounts apart.
func Normalize(link string) string {
	rest := strings.TrimSpace(link)
	if i := strings.IndexByte(rest, '#'); i >= 0 {
		rest = rest[:i]
	}
	schemeEnd := strings.Index(rest, "://")
	if schemeEnd <= 0 {
		return rest
	}
	scheme := strings.ToLower(rest[:schemeEnd])
	rest = rest[schemeEnd+3:]
	query := ""
	if q := strings.IndexByte(rest, '?'); q >= 0 {
		query, rest = rest[q+1:], rest[:q]
	}
	authority := rest
	if s := strings.IndexByte(rest, '/'); s >= 0 {
		authority = rest[:s]
	}
	path := strings.TrimRight(rest[len(authority):], "/")
	userInfo, host := "", authority
	if at := strings.LastIndexByte(authority, '@'); at >= 0 {
		userInfo, host = authority[:at+1], authority[at+1:]
	}
	host = strings.ToLower(host)
	if (scheme == "https" && strings.HasSuffix(host, ":443")) || (scheme == "http" && strings.HasSuffix(host, ":80")) {
		host = host[:strings.LastIndexByte(host, ':')]
	}
	var params []string
	for _, p := range strings.Split(query, "&") {
		if p != "" {
			params = append(params, p)
		}
	}
	sort.Strings(params)
	tail := ""
	if len(params) > 0 {
		tail = "?" + strings.Join(params, "&")
	}
	return scheme + "://" + userInfo + host + path + tail
}

// Source is where an import text came from. Every source goes through the same plan and the same confirmation; the
// source only changes what the question says.
type Source int

const (
	SourceText Source = iota
	SourceQR
	SourceFile
	SourceDrop
	// SourceLink is an external link handed to the app (crown://, throne://, clash://): a click on a web page.
	SourceLink
)

// PlanKind is what an import text turns out to be.
type PlanKind int

const (
	PlanEmpty PlanKind = iota
	// PlanSubscription: one subscription at Plan.URL.
	PlanSubscription
	// PlanServers: Plan.Entries are servers for «Мои серверы».
	PlanServers
	// PlanRoute: a routing profile link, which only the classic interface imports.
	PlanRoute
	// PlanRejected: a command Crown does not run, or a link it cannot read; Plan.Reason says which.
	PlanRejected
	// PlanNotRecognized: nothing Crown can import.
	PlanNotRecognized
)

// Reasons of a rejected plan or an unusable entry. They are codes for the UI, never texts with the input in them.
const (
	ReasonTooLarge        = "too-large"
	ReasonCommand         = "unsupported-command"
	ReasonBadLink         = "bad-link"
	ReasonWarp            = "warp-registration"
	ReasonProtocol        = "unsupported-protocol"
	ReasonMethod          = "unsupported-method"
	ReasonPlugin          = "unsupported-plugin"
	ReasonMalformed       = "malformed"
	ReasonUnknownScheme   = "unknown-scheme"
	ReasonFormat          = "unsupported-format"
	ReasonPlaceholder     = "placeholder"
	ReasonUnroutable      = "unroutable"
	ReasonNotHTTPProvider = "not-http"
)

// Plan is what an import would do, made before anything is fetched or written. URL holds the subscription's token:
// keep it out of logs and show Host instead.
type Plan struct {
	Kind   PlanKind
	Source Source
	URL    string
	// Host is the subscription's host, safe to show.
	Host string
	// Name is the group name the link suggests (may be empty).
	Name    string
	Entries []Entry
	Reason  string
}

// Usable counts the entries Crown can run.
func (p Plan) Usable() int {
	n := 0
	for _, e := range p.Entries {
		if e.Usable() {
			n++
		}
	}
	return n
}

// Classify reads an import text from any source. It sends no request and writes nothing: the caller asks the user with
// the plan and only then fetches or saves.
func Classify(text string, source Source) Plan {
	plan := Plan{Source: source}
	if len(text) > MaxTextBytes {
		plan.Kind, plan.Reason = PlanRejected, ReasonTooLarge
		return plan
	}
	content := strings.TrimSpace(text)
	if content == "" {
		plan.Kind = PlanEmpty
		return plan
	}
	single := !strings.ContainsAny(content, "\r\n")
	if single {
		lower := strings.ToLower(content)
		switch {
		case strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://"):
			return subscriptionPlan(plan, content, "")
		case strings.HasPrefix(lower, "crown://"), strings.HasPrefix(lower, "throne://"), strings.HasPrefix(lower, "clash://"):
			return commandPlan(plan, content)
		case strings.HasPrefix(lower, "warp://"):
			plan.Kind, plan.Reason = PlanRejected, ReasonWarp
			return plan
		}
	}
	plan.Entries = parseBody([]byte(content), true)
	if len(plan.Entries) == 0 {
		plan.Kind = PlanNotRecognized
		return plan
	}
	plan.Kind = PlanServers
	return plan
}

func subscriptionPlan(plan Plan, rawURL, name string) Plan {
	u, err := parseHTTP(rawURL)
	if err != nil {
		plan.Kind, plan.Reason = PlanRejected, ReasonBadLink
		return plan
	}
	plan.Kind = PlanSubscription
	plan.URL = strings.TrimSpace(rawURL)
	plan.Host = displayHost(u)
	plan.Name = cleanName(name)
	return plan
}

// commandPlan reads crown://, throne:// and clash:// links. Only the subscribe commands are taken; a route link is
// named as such; any other command is refused, never run.
func commandPlan(plan Plan, link string) Plan {
	lower := strings.ToLower(link)
	scheme := lower[:strings.Index(lower, "://")]
	rest := link[len(scheme)+3:]
	commandEnd := strings.IndexAny(rest, "/?#@")
	if commandEnd < 0 {
		commandEnd = len(rest)
	}
	command := strings.ToLower(rest[:commandEnd])
	tail := rest[commandEnd:]
	switch {
	case scheme == "clash" && command == "install-config",
		scheme == "crown" && (command == "addsub" || command == "install-config"),
		scheme == "throne" && command == "addsub":
		rawURL, name, ok := subscribeTarget(tail)
		if !ok {
			plan.Kind, plan.Reason = PlanRejected, ReasonBadLink
			return plan
		}
		return subscriptionPlan(plan, rawURL, name)
	case (scheme == "throne" || scheme == "crown") && (command == "route" || command == "remoteroute"):
		plan.Kind = PlanRoute
		return plan
	}
	plan.Kind, plan.Reason = PlanRejected, ReasonCommand
	return plan
}

// subscribeTarget reads the URL and name of a subscribe link's tail: "/<base64 of URL#name>" (throne://addsub),
// "/<raw URL>#name" (crown://addsub), or "?url=...&name=..." (clash://install-config, crown://addsub).
func subscribeTarget(tail string) (rawURL, name string, ok bool) {
	path := strings.TrimPrefix(tail, "/")
	lowerPath := strings.ToLower(path)
	switch {
	case strings.HasPrefix(lowerPath, "http://") || strings.HasPrefix(lowerPath, "https://"):
		if hash := strings.IndexByte(path, '#'); hash >= 0 {
			return path[:hash], percentDecode(path[hash+1:]), true
		}
		return path, "", true
	case strings.HasPrefix(path, "?"):
		query := path[1:]
		if hash := strings.IndexByte(query, '#'); hash >= 0 {
			query = query[:hash]
		}
		rawURL, name = queryTarget(query)
		return rawURL, name, rawURL != ""
	case path != "":
		payload := path
		if hash := strings.IndexByte(payload, '#'); hash >= 0 {
			payload = payload[:hash]
		}
		data, err := decodeBase64(percentDecode(payload))
		if err != nil || len(data) == 0 || !utf8.Valid(data) {
			return "", "", false
		}
		text := string(data)
		if hash := strings.IndexByte(text, '#'); hash >= 0 {
			return strings.TrimSpace(text[:hash]), percentDecode(text[hash+1:]), true
		}
		return strings.TrimSpace(text), "", true
	}
	return "", "", false
}

// queryTarget: a raw http(s) URL in url= runs up to &name= or the end and is not decoded (a panel inserts it as it
// is); an encoded one is decoded once.
func queryTarget(query string) (rawURL, name string) {
	// Fold only ASCII so every byte offset still refers to the original query.
	folded := []byte(query)
	for i, b := range folded {
		if 'A' <= b && b <= 'Z' {
			folded[i] += 'a' - 'A'
		}
	}
	lower := string(folded)
	for _, prefix := range []string{"url=http://", "url=https://"} {
		at := strings.Index(lower, prefix)
		if at < 0 || (at > 0 && query[at-1] != '&') {
			continue
		}
		start := at + len("url=")
		end := strings.Index(lower[start:], "&name=")
		rest := query[:at]
		if end < 0 {
			end = len(query)
		} else {
			end += start
			rest += query[end+1:]
		}
		return query[start:end], firstParam(rest, "name")
	}
	return firstParam(query, "url"), firstParam(query, "name")
}

func firstParam(query, key string) string {
	for _, pair := range strings.Split(query, "&") {
		k, v, _ := strings.Cut(pair, "=")
		if strings.EqualFold(k, key) {
			return percentDecode(v)
		}
	}
	return ""
}

// percentDecode decodes %XX as UTF-8 and leaves '+' and malformed escapes as they are.
func percentDecode(text string) string {
	if !strings.Contains(text, "%") {
		return text
	}
	out := make([]byte, 0, len(text))
	for i := 0; i < len(text); i++ {
		if text[i] == '%' && i+2 < len(text) && isHex(text[i+1]) && isHex(text[i+2]) {
			out = append(out, unhex(text[i+1])<<4|unhex(text[i+2]))
			i += 2
			continue
		}
		out = append(out, text[i])
	}
	return strings.ToValidUTF8(string(out), "\uFFFD")
}

func isHex(c byte) bool { return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F' }

func unhex(c byte) byte {
	switch {
	case c >= '0' && c <= '9':
		return c - '0'
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10
	}
	return c - 'A' + 10
}

// decodeBase64 takes standard and URL alphabets, with or without padding.
func decodeBase64(text string) ([]byte, error) {
	text = strings.TrimSpace(text)
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if data, err := enc.DecodeString(text); err == nil {
			return data, nil
		}
	}
	return nil, errors.New("subscription: not base64")
}

// cleanName keeps a name the UI can show: one line, no control characters, at most 128 characters.
func cleanName(name string) string {
	var b strings.Builder
	n := 0
	for _, r := range strings.TrimSpace(name) {
		if n == 128 {
			break
		}
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' || unicode.Is(unicode.Bidi_Control, r) {
			r = ' '
		}
		b.WriteRune(r)
		n++
	}
	return strings.TrimSpace(b.String())
}

// ProviderURL keeps a provider's page link (Profile-Web-Page-Url, Support-Url) only if it is a plain http(s) URL with a
// host and no user info (Crown::Subscriptions::ProviderLinks); "" otherwise.
func ProviderURL(raw string) string {
	u, err := parseHTTP(raw)
	if err != nil || u.User != nil {
		return ""
	}
	return u.String()
}

// isLoopbackHost: localhost or a loopback address.
func isLoopbackHost(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(strings.TrimPrefix(host, "["), "]"))
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}
