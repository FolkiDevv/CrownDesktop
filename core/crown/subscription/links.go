package subscription

import (
	"bytes"
	"net"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"ThroneCore/crown/launchplan"
)

// maxEntries bounds the lines of one body.
const maxEntries = 10000

// knownSchemes are the share links of the compatibility matrix (docs/design/migration/scope-protocols.md) that this
// package does not read yet: they stay as entries with their raw text and a reason, so an update keeps them.
var knownSchemes = map[string]bool{
	"socks": true, "socks4": true, "socks4a": true, "socks5": true, "http": true, "https": true,
	"trojan": true, "vmess": true, "vless": true, "hysteria": true, "hysteria2": true, "hy2": true,
	"hysteria2+realm": true, "hy2+realm": true, "hysteria2+realm+http": true, "hy2+realm+http": true,
	"tuic": true, "naive+https": true, "naive+quic": true, "tt": true, "anytls": true, "mieru": true, "mierus": true,
	"snell": true, "shadowtls": true, "awg": true, "amneziawg": true, "wg": true, "wireguard": true, "masque": true,
	"ssh": true, "dnst": true, "slipnet": true, "slipnet-enc": true, "slipnet-bundle-enc": true, "masterdns": true,
	"stormdns": true,
}

// typedSchemes are the links read into a launchplan server; the other known schemes are kept with ReasonProtocol.
var typedSchemes = map[string]bool{
	"socks": true, "socks4": true, "socks4a": true, "socks5": true, "http": true, "https": true, "trojan": true,
	"vmess": true, "vless": true, "hysteria2": true, "hy2": true, "tuic": true,
}

// Entry is one line of a subscription or an import text. Raw is the line as it came: it may hold a password, so it is
// stored but never logged. Server is set for a usable Shadowsocks line; Reason says why any other line is not usable.
type Entry struct {
	Raw    string  `json:"raw"`
	Scheme string  `json:"scheme"`
	Name   string  `json:"name,omitempty"`
	Server *Server `json:"server,omitempty"`
	Reason string  `json:"reason,omitempty"`
	// Type is the launchplan registry row of a runnable entry; empty when Reason is set.
	Type string `json:"type,omitempty"`
	// Address is host:port of a parsed server, for the list and for reconcile. It holds no secret.
	Address string `json:"address,omitempty"`
	// Detail names the option or check behind Reason ("security", "option:flow"); never a value.
	Detail string `json:"detail,omitempty"`
}

// Usable says whether Crown can connect through the entry.
func (e Entry) Usable() bool { return e.Server != nil && e.Reason == "" }

// Placeholder says whether the entry is a panel's placeholder: its name is a message, not a server.
func (e Entry) Placeholder() bool { return e.Reason == ReasonPlaceholder }

// ParseBody reads a subscription body or an import text: a list of share links, plain or as one base64 blob. Lines that
// are no link (comments, metadata) are skipped. Clash YAML and sing-box JSON can contain URLs in other fields.
func ParseBody(body []byte) []Entry {
	return parseBody(body, false)
}

// Local classification must not salvage part of a damaged document.
func parseBody(body []byte, local bool) []Entry {
	text, _ := decodeBody(body)
	return parseEntries(text, local)
}

func parseEntries(text string, local bool) []Entry {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return nil
	}
	if looksLikeDocument(trimmed) {
		if entries, ok := parseDocument(trimmed, local); ok {
			return entries
		}
		if !strings.Contains(trimmed, "://") {
			return []Entry{{Raw: trimmed, Scheme: "document", Reason: ReasonFormat}}
		}
	}
	var out []Entry
	for _, line := range strings.FieldsFunc(text, func(r rune) bool { return r == '\n' || r == '\r' }) {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "//") {
			continue
		}
		scheme, _, ok := strings.Cut(line, "://")
		if !ok || scheme == "" || strings.ContainsAny(scheme, " \t") {
			continue
		}
		out = append(out, parseLink(line))
		if len(out) == maxEntries {
			break
		}
	}
	return out
}

// decodeBody reports whether the existing whole-body base64 check succeeded.
func decodeBody(body []byte) (string, bool) {
	// Invalid bytes in JSON must reach the per-outbound check unchanged.
	if isJSONDocument(bytes.TrimSpace(body)) {
		return string(body), false
	}
	if !utf8.Valid(body) {
		body = bytes.ToValidUTF8(body, []byte("\uFFFD"))
	}
	text := string(body)
	compact := strings.Map(func(r rune) rune {
		if r == ' ' || r == '\n' || r == '\r' || r == '\t' {
			return -1
		}
		return r
	}, text)
	if compact == "" || strings.Contains(compact, "://") {
		return text, false
	}
	if data, err := decodeBase64(compact); err == nil && utf8.Valid(data) && bytes.Contains(data, []byte("://")) {
		return string(data), true
	}
	return text, false
}

func isJSONDocument(data []byte) bool {
	return len(data) > 0 && (data[0] == '{' || data[0] == '[')
}

func looksLikeDocument(text string) bool {
	return strings.HasPrefix(text, "{") || strings.HasPrefix(text, "[") || strings.Contains(text, "proxies:") ||
		strings.Contains(text, "outbounds")
}

func parseLink(line string) Entry {
	entry, _ := parseLinkServer(line)
	return entry
}

// parseLinkServer is parseLink with the launchplan server the link was parsed into (nil when it was not).
func parseLinkServer(line string) (Entry, launchplan.Server) {
	scheme, body, ok := strings.Cut(line, "://")
	scheme = strings.ToLower(scheme)
	entry := Entry{Raw: line, Scheme: scheme}
	if !ok {
		entry.Reason = ReasonMalformed
		return entry, nil
	}
	if hash := strings.LastIndexByte(line, '#'); hash >= 0 {
		entry.Name = cleanName(percentDecode(line[hash+1:]))
	}
	var server launchplan.Server
	switch {
	case scheme == "ss":
		entry.Server, entry.Reason = parseShadowsocks(body)
		if ss := entry.Server; ss != nil {
			entry.Name = ss.Name
			entry.Address = ss.Address()
			server = launchplan.ShadowsocksServer{Host: ss.Host, Port: ss.Port, Method: ss.Method, Password: ss.Password}
			if reason, detail := shadowsocksOptions(linkQuery(line)); reason != "" {
				entry.Reason, entry.Detail = reason, detail
			}
		}
		if entry.Reason == "" {
			entry.Type = "shadowsocks"
		}
	case scheme == "warp":
		entry.Reason = ReasonWarp
	case typedSchemes[scheme]:
		p := parseTyped(scheme, line)
		if p.name != "" {
			entry.Name = p.name
		}
		if p.host != "" {
			entry.Address = joinAddress(p.host, p.port)
		}
		entry.Reason, entry.Detail = p.reason, p.detail
		if p.reason == "" {
			entry.Type = p.typeID
		}
		server = p.server
	case knownSchemes[scheme]:
		entry.Reason = ReasonProtocol
	default:
		entry.Reason = ReasonUnknownScheme
	}
	return entry, server
}

// parseShadowsocks reads SIP002 (ss://base64(method:password)@host:port or a percent-encoded method:password for the
// 2022 ciphers) and the old form ss://base64(method:password@host:port). A parsed server can still come with a reason:
// a placeholder or an address that is never routed; the server is kept for the names it carries.
func parseShadowsocks(body string) (*Server, string) {
	name := ""
	if hash := strings.LastIndexByte(body, '#'); hash >= 0 {
		name = cleanName(percentDecode(body[hash+1:]))
		body = body[:hash]
	}
	body, _, _ = strings.Cut(body, "?")
	body = strings.TrimSuffix(body, "/")
	if !strings.Contains(body, "@") {
		data, err := decodeBase64(percentDecode(body))
		if err != nil || !utf8.Valid(data) {
			return nil, ReasonMalformed
		}
		body = string(data)
	}
	at := strings.LastIndexByte(body, '@')
	if at <= 0 {
		return nil, ReasonMalformed
	}
	userInfo, hostPort := body[:at], body[at+1:]
	method, password, ok := strings.Cut(percentDecode(userInfo), ":")
	if !ok {
		data, err := decodeBase64(percentDecode(userInfo))
		if err != nil || !utf8.Valid(data) {
			return nil, ReasonMalformed
		}
		method, password, ok = strings.Cut(string(data), ":")
		if !ok {
			return nil, ReasonMalformed
		}
	}
	host, portText, err := net.SplitHostPort(hostPort)
	if err != nil || host == "" || strings.ContainsAny(host, " /\\@") {
		return nil, ReasonMalformed
	}
	port, err := strconv.ParseUint(portText, 10, 16)
	if err != nil {
		return nil, ReasonMalformed
	}
	method = strings.ToLower(strings.TrimSpace(method))
	server := &Server{Host: strings.ToLower(host), Port: uint16(port), Method: method, Password: password, Name: name}
	switch {
	case IsPlaceholder(server.Host, int(port)):
		return server, ReasonPlaceholder
	case unroutable(server.Host):
		return server, ReasonUnroutable
	case password == "":
		return server, ReasonMalformed
	case !SupportedMethod(method):
		return server, ReasonMethod
	}
	return server, ""
}

// The Shadowsocks plan can only represent a plain stream, without TLS, plugins or UDP over TCP.
func shadowsocksOptions(raw string) (reason, detail string) {
	if raw == "" {
		return "", ""
	}
	values, err := url.ParseQuery(raw)
	if err != nil {
		return ReasonMalformed, ""
	}
	q := query{values: map[string]string{}, used: map[string]bool{}}
	for key, items := range values {
		if len(items) != 1 {
			return ReasonOption, key
		}
		q.values[key] = items[0]
	}
	if q.get("plugin") != "" {
		return ReasonPlugin, ""
	}
	q.has("outline")
	q.ignore("type", "tcp", "raw")
	q.ignore("security", "none")
	q.ignore("headerType", "none")
	q.ignore("uot", "0", "false")
	if err := q.rest(); err != nil {
		return ReasonOption, string(err.(errOption))
	}
	return "", ""
}
