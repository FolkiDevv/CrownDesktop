package subscription

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	// DefaultMaxBytes is the largest body read, as the Qt updater's kMaxSubscriptionBytes.
	DefaultMaxBytes = 64 << 20
	// DefaultTimeout bounds one whole request, redirects and body included.
	DefaultTimeout = 30 * time.Second
	// DefaultMaxRedirects is QNetworkRequest's own limit, which the Qt updater keeps.
	DefaultMaxRedirects = 50
	// DefaultUserAgent is sent when the subscription sets none.
	DefaultUserAgent = "Crown"
)

// FailureKind says why a fetch failed, for the Сообщение подписки and the retry.
type FailureKind string

const (
	FailNetwork        FailureKind = "network"
	FailTimeout        FailureKind = "timeout"
	FailStatus         FailureKind = "status"
	FailDeviceBlocked  FailureKind = "device-blocked"
	FailDeviceRequired FailureKind = "device-required"
	FailTooLarge       FailureKind = "too-large"
	FailIncomplete     FailureKind = "incomplete"
	FailRedirect       FailureKind = "redirect"
	FailWebPage        FailureKind = "web-page"
	FailProxyRequired  FailureKind = "proxy-required"
	FailCanceled       FailureKind = "canceled"
	FailNotLocal       FailureKind = "not-local"
)

// FetchError is a failed fetch. Its text names the kind and the HTTP status only: never the URL, which holds the token,
// and never the answer's body.
type FetchError struct {
	Kind   FailureKind
	Status int
	cause  error
}

func (e *FetchError) Error() string {
	if e.Status != 0 {
		return fmt.Sprintf("subscription: %s (HTTP %d)", e.Kind, e.Status)
	}
	return "subscription: " + string(e.Kind)
}

// Unwrap exposes only a context error or a fixed device refusal, never the URL.
func (e *FetchError) Unwrap() error { return e.cause }

// Info is what a subscription answer says about itself in its headers.
type Info struct {
	Upload   int64 `json:"upload,omitempty"`
	Download int64 `json:"download,omitempty"`
	Total    int64 `json:"total,omitempty"`
	// Expire is Unix seconds; 0: no end.
	Expire   int64 `json:"expire,omitempty"`
	HasQuota bool  `json:"has_quota,omitempty"`
	// IntervalHours is profile-update-interval; 0: none.
	IntervalHours int    `json:"interval_hours,omitempty"`
	Title         string `json:"title,omitempty"`
	Announce      string `json:"announce,omitempty"`
	WebPageURL    string `json:"web_page_url,omitempty"`
	SupportURL    string `json:"support_url,omitempty"`
	// DeviceLimit is reported by the panel in a header or its 403 message.
	DeviceLimit bool `json:"device_limit,omitempty"`
}

// Answer is a fetched subscription.
type Answer struct {
	Status  int
	Info    Info
	Entries []Entry
	// Host is the host that answered, safe to show.
	Host string
}

// Request is one subscription request.
type Request struct {
	URL       string
	UserAgent string
	// Identity holds the HWID headers (x-hwid, x-device-os, x-ver-os, x-device-model).
	// They are removed for the rest of the fetch on the first cross-origin redirect.
	Identity http.Header
}

// Fetcher makes subscription requests. Its zero value fetches directly, follows redirects within http(s) and never
// from https to http, and sends identity headers only while redirects stay on the initial origin.
type Fetcher struct {
	// RestrictUserAgent switches to DefaultUserAgent after the first
	// cross-origin redirect, including on later returns to the subscription URL.
	RestrictUserAgent bool
	// OnIntervalComment receives a positive fallback on this fetch only.
	// The caller must wait for an accepted update before using it.
	OnIntervalComment func(hours int)
	// OnUserInfoComment receives quota and expiry only when no valid
	// Subscription-Userinfo header was found. Apply only on acceptance.
	OnUserInfoComment func(Info)
	// Proxy chooses the proxy of a request; nil: direct. The environment's proxy is never used.
	Proxy func(*http.Request) (*url.URL, error)
	// RequireProxy refuses any request Proxy would send directly: with Kill Switch or a required proxy no attempt
	// goes out past the tunnel.
	RequireProxy bool
	// AllowRedirect says whether a redirect to `to` is followed. nil: any http(s) target.
	AllowRedirect func(from, to *url.URL) bool
	// DialContext replaces the dialer (tests, a bound interface).
	DialContext  func(ctx context.Context, network, addr string) (net.Conn, error)
	Timeout      time.Duration
	MaxBytes     int64
	MaxRedirects int
}

// Fetch requests a subscription and parses its answer. It does not decide whether the answer replaces anything: see
// Decide.
func (f *Fetcher) Fetch(ctx context.Context, req Request) (*Answer, error) {
	start, err := parseHTTP(req.URL)
	if err != nil {
		return nil, err
	}
	if f.RequireProxy && f.Proxy == nil {
		return nil, &FetchError{Kind: FailProxyRequired}
	}
	timeout := f.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	maxBytes := f.MaxBytes
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	maxRedirects := f.MaxRedirects
	if maxRedirects <= 0 {
		maxRedirects = DefaultMaxRedirects
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	transport := &http.Transport{
		Proxy:                 f.proxy(),
		ForceAttemptHTTP2:     true,
		TLSHandshakeTimeout:   timeout,
		ResponseHeaderTimeout: timeout,
		DisableKeepAlives:     true,
	}
	if f.DialContext != nil {
		transport.DialContext = f.DialContext
	} else {
		transport.DialContext = (&net.Dialer{Timeout: timeout}).DialContext
	}
	defer transport.CloseIdleConnections()

	var redirectRefused, leftOrigin bool
	client := &http.Client{
		Transport: transport,
		CheckRedirect: func(next *http.Request, via []*http.Request) error {
			if len(via) > maxRedirects {
				redirectRefused = true
				return errRedirect
			}
			from := via[len(via)-1].URL
			if next.URL.Scheme != "http" && next.URL.Scheme != "https" || from.Scheme == "https" && next.URL.Scheme == "http" {
				redirectRefused = true
				return errRedirect
			}
			if f.AllowRedirect != nil && !f.AllowRedirect(from, next.URL) {
				redirectRefused = true
				return errRedirect
			}
			// The previous URL can carry a subscription token, even on a same-host redirect.
			next.Header.Del("Referer")
			// net/http recopies the initial headers on every redirect, even
			// when a chain returns to the subscription after leaving its origin.
			if leftOrigin || !sameHeaderOrigin(start, next.URL) {
				leftOrigin = true
				for name := range req.Identity {
					next.Header.Del(name)
				}
				if f.RestrictUserAgent {
					next.Header.Set("User-Agent", DefaultUserAgent)
				}
			}
			return nil
		},
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, start.String(), nil)
	if err != nil {
		return nil, &FetchError{Kind: FailNetwork}
	}
	ua := req.UserAgent
	if !usableHeaderValue(ua) {
		ua = DefaultUserAgent
	}
	httpReq.Header.Set("User-Agent", ua)
	httpReq.Header.Set("Accept", "*/*")
	for name, values := range req.Identity {
		for _, v := range values {
			if usableHeaderValue(v) {
				httpReq.Header.Add(name, v)
			}
		}
	}

	resp, err := client.Do(httpReq)
	if err != nil {
		if redirectRefused {
			return nil, &FetchError{Kind: FailRedirect}
		}
		return nil, classify(ctx, err)
	}
	defer resp.Body.Close()
	answer := &Answer{Status: resp.StatusCode, Host: displayHost(resp.Request.URL)}
	// A refused device can receive a plausible server list with HTTP 200.
	// Neither the list nor its metadata belongs to the subscription.
	if deviceFlag(resp.Header, "X-Hwid-Blocked") {
		return answer, deviceRefusal(resp.StatusCode, FailDeviceBlocked)
	}
	if deviceFlag(resp.Header, "X-Hwid-Not-Supported") ||
		resp.StatusCode >= 400 && resp.StatusCode < 500 && deviceFlag(resp.Header, "X-Hwid-Active") {
		return answer, deviceRefusal(resp.StatusCode, FailDeviceRequired)
	}
	var userInfoSeen bool
	answer.Info, userInfoSeen = parseInfo(resp.Header, f.OnUserInfoComment != nil)
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		// Some panels signal a refusal only in the 403 body.
		if resp.StatusCode == http.StatusForbidden && !answer.Info.DeviceLimit {
			required, limited := deviceMessage(resp, maxBytes, cancel)
			if required {
				answer.Info = Info{}
				return answer, deviceRefusal(resp.StatusCode, FailDeviceRequired)
			}
			answer.Info.DeviceLimit = limited
		}
		return answer, &FetchError{Kind: FailStatus, Status: resp.StatusCode}
	}
	// We request the whole list. A range or delta can parse as a usable
	// subset and silently remove the remaining servers, even with a 200.
	if resp.StatusCode == http.StatusPartialContent || resp.StatusCode == http.StatusIMUsed || rangeFields(resp.Header) {
		return answer, &FetchError{Kind: FailIncomplete, Status: resp.StatusCode}
	}
	if resp.ContentLength > maxBytes {
		return answer, &FetchError{Kind: FailTooLarge}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		if errors.Is(err, io.ErrUnexpectedEOF) {
			return answer, &FetchError{Kind: FailIncomplete}
		}
		return answer, classify(ctx, err)
	}
	if int64(len(body)) > maxBytes {
		return answer, &FetchError{Kind: FailTooLarge}
	}
	// Trailers are populated only at EOF. Check before parsing any entries.
	if rangeFields(resp.Trailer) {
		return answer, &FetchError{Kind: FailIncomplete, Status: resp.StatusCode}
	}
	if looksLikeWebPage(body) {
		return answer, &FetchError{Kind: FailWebPage}
	}
	text, encoded := decodeBody(body)
	answer.Entries = parseEntries(text, false)
	interval, userInfo := f.OnIntervalComment, f.OnUserInfoComment
	if answer.Info.IntervalHours != 0 {
		interval = nil
	}
	if userInfoSeen {
		userInfo = nil
	}
	if (interval != nil || userInfo != nil) && !answer.Info.DeviceLimit && len(answer.Entries) != 0 {
		metadataComments(body, text, encoded, interval, userInfo)
	}
	return answer, nil
}

func deviceFlag(h http.Header, name string) bool {
	for _, value := range h.Values(name) {
		flag := strings.TrimSpace(value)
		if flag == "1" || strings.EqualFold(flag, "true") {
			return true
		}
	}
	return false
}

var (
	errDeviceBlocked  = errors.New("subscription: device blocked")
	errDeviceRequired = errors.New("subscription: device ID required")
)

// Preserve the existing status failure for HTTP errors. The owner can
// distinguish a refusal without retaining the panel's response.
func deviceRefusal(status int, kind FailureKind) *FetchError {
	if status >= 200 && status <= 299 {
		return &FetchError{Kind: kind, Status: status}
	}
	cause := errDeviceRequired
	if kind == FailDeviceBlocked {
		cause = errDeviceBlocked
	}
	return &FetchError{Kind: FailStatus, Status: status, cause: cause}
}

// Match a bounded prefix without keeping panel text or parsing it as a list.
// A slow error body must not consume the full subscription request timeout.
func deviceMessage(resp *http.Response, maxBytes int64, cancel context.CancelFunc) (required, limited bool) {
	const needID = "HWID header required"
	const limitReached = "Device limit reached"
	limit := min(maxBytes, 4<<10)
	if resp.ContentLength >= 0 {
		limit = min(limit, resp.ContentLength)
	}
	if limit < int64(min(len(needID), len(limitReached))) {
		return false, false
	}
	timer := time.AfterFunc(250*time.Millisecond, cancel)
	defer timer.Stop()
	prefix := make([]byte, limit)
	defer clear(prefix)
	for n := 0; n < len(prefix); {
		read, err := resp.Body.Read(prefix[n:])
		n += read
		if bytes.Contains(prefix[:n], []byte(needID)) {
			return true, false
		}
		if bytes.Contains(prefix[:n], []byte(limitReached)) {
			return false, true
		}
		if err != nil || read == 0 {
			break
		}
	}
	return false, false
}

func rangeFields(h http.Header) bool {
	// Even an empty Content-Range is not evidence of a complete response.
	if len(h.Values("Content-Range")) != 0 {
		return true
	}
	for _, value := range h.Values("Content-Type") {
		media, _, _ := strings.Cut(value, ";")
		if strings.EqualFold(strings.TrimSpace(media), "multipart/byteranges") {
			return true
		}
	}
	return false
}

var errRedirect = errors.New("subscription: redirect refused")

func (f *Fetcher) proxy() func(*http.Request) (*url.URL, error) {
	return func(r *http.Request) (*url.URL, error) {
		var target *url.URL
		if f.Proxy != nil {
			var err error
			if target, err = f.Proxy(r); err != nil {
				return nil, err
			}
		}
		if target == nil && f.RequireProxy {
			return nil, errProxyRequired
		}
		return target, nil
	}
}

var errProxyRequired = errors.New("subscription: a proxy is required")

// classify turns a transport error into a FetchError without its URL.
func classify(ctx context.Context, err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	switch {
	case errors.Is(err, errProxyRequired):
		return &FetchError{Kind: FailProxyRequired}
	case errors.Is(ctx.Err(), context.Canceled) || errors.Is(err, context.Canceled):
		return &FetchError{Kind: FailCanceled, cause: context.Canceled}
	case errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded):
		return &FetchError{Kind: FailTimeout, cause: context.DeadlineExceeded}
	case errors.Is(err, io.ErrUnexpectedEOF):
		return &FetchError{Kind: FailIncomplete}
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return &FetchError{Kind: FailTimeout, cause: context.DeadlineExceeded}
	}
	return &FetchError{Kind: FailNetwork}
}

// Only header forwarding treats an omitted default port as equivalent.
// The stand's redirect gate below retains its exact authority check.
func sameHeaderOrigin(a, b *url.URL) bool {
	if !strings.EqualFold(a.Scheme, b.Scheme) {
		return false
	}
	// Avoid folding distinct Unicode hostnames or IPv6 zone identifiers.
	x, y := a.Hostname(), b.Hostname()
	if x != y && (!isASCII(x) || !isASCII(y) || strings.Contains(x, "%") || !strings.EqualFold(x, y)) {
		return false
	}
	port := func(u *url.URL) string {
		if p := u.Port(); p != "" {
			return strings.TrimLeft(p, "0")
		}
		if strings.EqualFold(u.Scheme, "https") {
			return "443"
		}
		return "80"
	}
	return port(a) == port(b)
}

func sameOrigin(a, b *url.URL) bool {
	return strings.EqualFold(a.Scheme, b.Scheme) && strings.EqualFold(a.Host, b.Host)
}

// usableHeaderValue: printable ASCII only, as the Qt updater sends.
func usableHeaderValue(v string) bool {
	if strings.TrimSpace(v) == "" {
		return false
	}
	for i := 0; i < len(v); i++ {
		if v[i] < 0x20 || v[i] > 0x7e {
			return false
		}
	}
	return true
}

func looksLikeWebPage(body []byte) bool {
	head := bytes.ToLower(bytes.TrimSpace(body[:min(len(body), 64)]))
	return bytes.HasPrefix(head, []byte("<!doctype html")) || bytes.HasPrefix(head, []byte("<html"))
}

var userInfoField = regexp.MustCompile(`(?i)\b(upload|download|total|expire)\s*=\s*(\d+)`)

// ParseUserInfo reads Subscription-Userinfo (Configs::ParseSubUserInfo): traffic without a total is an unlimited quota;
// an expiry in milliseconds becomes seconds.
func ParseUserInfo(header string, info *Info) bool {
	seen := false
	for _, m := range userInfoField.FindAllStringSubmatch(header, -1) {
		value, err := strconv.ParseInt(m[2], 10, 64)
		if err != nil {
			continue
		}
		seen = true
		switch strings.ToLower(m[1]) {
		case "upload":
			info.Upload, info.HasQuota = value, true
		case "download":
			info.Download, info.HasQuota = value, true
		case "total":
			info.Total, info.HasQuota = value, true
		default:
			if value > 1_000_000_000_000 {
				value /= 1000
			}
			info.Expire = value
		}
	}
	return seen
}

// Scan only complete leading comments in the first 16 KiB of input.
// Never decode a prefix independently of the accepted whole body.
func metadataComments(body []byte, text string, encoded bool, interval func(int), userInfo func(Info)) {
	const limit = 16 << 10
	end := limit
	if encoded && len(body) > limit {
		// The decoder already validated the alphabet. Count only complete
		// groups of four encoded bytes, excluding whitespace and padding.
		n := 0
		for _, b := range body[:limit] {
			if b > ' ' && b < 0x80 && b != '=' {
				n++
			}
		}
		end = n / 4 * 3
	}
	if len(text) > end {
		text = text[:strings.LastIndexAny(text[:end], "\r\n")+1]
	}
	for _, line := range strings.FieldsFunc(text, func(r rune) bool { return r == '\r' || r == '\n' }) {
		line = strings.TrimLeft(line, " \t\r\v\f\u00a0\ufeff")
		if line == "" {
			continue
		}
		switch {
		case strings.HasPrefix(line, "#"):
			line = line[1:]
		case strings.HasPrefix(line, "//"):
			line = line[2:]
		default:
			return
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		switch {
		case interval != nil && strings.EqualFold(key, "profile-update-interval"):
			if hours := ParseInterval(value); hours > 0 {
				interval(hours)
				interval = nil
			}
		case userInfo != nil && strings.EqualFold(key, "subscription-userinfo"):
			var info Info
			if ParseUserInfo(value, &info) {
				userInfo(info)
				userInfo = nil
			}
		}
		if interval == nil && userInfo == nil {
			return
		}
	}
}

// ParseInterval reads profile-update-interval: hours, with h/d/s suffixes tolerated, from 1 hour to 366 days.
func ParseInterval(raw string) int {
	s := strings.ToLower(strings.Trim(strings.TrimSpace(raw), `"'`))
	unit := int64(3600)
	switch {
	case strings.HasSuffix(s, "h"):
		s = s[:len(s)-1]
	case strings.HasSuffix(s, "d"):
		s, unit = s[:len(s)-1], 86400
	case strings.HasSuffix(s, "s"):
		s, unit = s[:len(s)-1], 1
	}
	value, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil || value <= 0 {
		return 0
	}
	const maxHours = 24 * 366
	hours := min(value, maxHours*3600) * unit / 3600
	return int(max(1, min(hours, maxHours)))
}

// decodeHeaderValue reads "base64:..." values (Profile-Title, Announce).
func decodeHeaderValue(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) >= 7 && strings.EqualFold(s[:7], "base64:") {
		data, err := decodeBase64(s[7:])
		if err != nil {
			return ""
		}
		return strings.ToValidUTF8(strings.TrimSpace(string(data)), "\uFFFD")
	}
	return s
}

// maxAnnounce bounds an announcement as the Qt notices do.
const maxAnnounce = 2000

func parseInfo(h http.Header, repeatedUserInfo bool) (Info, bool) {
	var info Info
	// Keep the first valid field as a unit. Even expire=0 suppresses the
	// body fallback. Legacy callers read only the first header as before.
	var userInfoSeen bool
	for _, value := range h.Values("Subscription-Userinfo") {
		userInfoSeen = ParseUserInfo(value, &info)
		if userInfoSeen || !repeatedUserInfo {
			break
		}
	}
	interval := h.Get("Profile-Update-Interval")
	if interval == "" {
		interval = h.Get("X-Profile-Update-Interval")
	}
	info.IntervalHours = ParseInterval(interval)
	info.Title = cleanName(decodeHeaderValue(h.Get("Profile-Title")))
	announce := []rune(strings.TrimSpace(decodeHeaderValue(h.Get("Announce"))))
	if len(announce) > maxAnnounce {
		announce = announce[:maxAnnounce]
	}
	info.Announce = string(announce)
	info.WebPageURL = ProviderURL(h.Get("Profile-Web-Page-Url"))
	info.SupportURL = ProviderURL(h.Get("Support-Url"))
	info.DeviceLimit = deviceFlag(h, "X-Hwid-Max-Devices-Reached") || deviceFlag(h, "X-Hwid-Limit")
	return info, userInfoSeen
}

// ErrNoServer: the subscription has no server Crown can run.
var ErrNoServer = errors.New("subscription: no usable shadowsocks server")

// FetchTest reads one subscription from a local test stand (#300) and returns its first usable Shadowsocks server. It is
// only for a stand the user confirmed: the URL must point at a loopback address, and a redirect may only stay on the
// same scheme, host and port. A refused answer (403, a device limit, placeholders only, a broken or unsupported body)
// is an error.
func FetchTest(ctx context.Context, rawURL string) (Server, error) {
	u, err := parseHTTP(rawURL)
	if err != nil {
		return Server{}, err
	}
	if !isLoopbackHost(u.Hostname()) {
		return Server{}, &FetchError{Kind: FailNotLocal}
	}
	f := &Fetcher{
		AllowRedirect: func(_, to *url.URL) bool { return sameOrigin(u, to) },
		Timeout:       15 * time.Second,
		MaxBytes:      4 << 20,
		MaxRedirects:  5,
	}
	answer, err := f.Fetch(ctx, Request{URL: rawURL})
	if err != nil {
		return Server{}, err
	}
	if answer.Info.DeviceLimit {
		return Server{}, ErrNoServer
	}
	group := answer.Info.Title
	if group == "" {
		group = answer.Host
	}
	for _, e := range answer.Entries {
		if e.Usable() {
			s := *e.Server
			s.Group = group
			return s, nil
		}
	}
	return Server{}, ErrNoServer
}
