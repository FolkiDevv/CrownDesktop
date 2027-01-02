package subscription

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"gopkg.in/yaml.v2"

	"ThroneCore/crown/launchplan"
)

// Outbound types of a sing-box document that are no server: they are skipped as comments are.
var singBoxNonServers = map[string]bool{"direct": true, "block": true, "dns": true, "selector": true, "urltest": true}

// parseDocument reads a whole sing-box JSON or Clash YAML document. ok is false when the text is neither: the caller
// then keeps it as one entry with ReasonFormat.
func parseDocument(text string, local bool) ([]Entry, bool) {
	if strings.HasPrefix(text, "{") || strings.HasPrefix(text, "[") {
		// A malformed envelope must never fall back to scanning embedded links.
		return singBoxEntries(text, local), true
	}
	var doc struct {
		Proxies []any `yaml:"proxies"`
	}
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil || len(doc.Proxies) == 0 {
		return nil, false
	}
	var out []Entry
	for _, item := range doc.Proxies {
		m, ok := plain(item).(map[string]any)
		if !ok {
			continue
		}
		raw, err := json.Marshal(m)
		if err != nil {
			continue
		}
		out = append(out, documentEntry("clash", string(raw)))
		if len(out) == maxEntries {
			break
		}
	}
	return out, len(out) > 0
}

// Keep original bytes for each outbound. Decoding the envelope into a map
// first would silently select the last of two competing outbounds arrays.
// Ignore unrelated metadata, even if its keys repeat or its strings are broken.
func singBoxRows(text string) ([]json.RawMessage, bool) {
	raw := json.RawMessage(text)
	if raw[0] == '{' {
		if !json.Valid(raw) {
			return nil, false
		}
		dec := json.NewDecoder(strings.NewReader(text))
		if _, err := dec.Token(); err != nil {
			return nil, false
		}
		var list json.RawMessage
		var single bool
		for dec.More() {
			key, err := dec.Token()
			if err != nil {
				return nil, false
			}
			var value json.RawMessage
			if dec.Decode(&value) != nil {
				return nil, false
			}
			name, ok := key.(string)
			if !ok {
				return nil, false
			}
			switch name {
			case "outbounds":
				if list != nil {
					return nil, false
				}
				list = value
			case "type":
				single = true
			default:
				if strings.EqualFold(name, "outbounds") || strings.EqualFold(name, "type") {
					return nil, false
				}
			}
		}
		if list == nil {
			return []json.RawMessage{raw}, single
		}
		if single {
			return nil, false
		}
		raw = list
	}
	var rows []json.RawMessage
	if json.Unmarshal(raw, &rows) != nil {
		return nil, false
	}
	return rows, true
}

func invalidDocument(raw string) Entry {
	return Entry{Raw: raw, Scheme: "document", Reason: ReasonFormat}
}

// singBoxEntries reads an outbounds envelope, a bare array or one outbound.
// Only unambiguous rows may be canonicalized and reparsed as sing-box.
func singBoxEntries(text string, local bool) []Entry {
	rows, ok := singBoxRows(text)
	if !ok || local && !jsontext.Value(text).IsValid() {
		return []Entry{invalidDocument(text)}
	}
	var out []Entry
	recognized := false
	for _, row := range rows {
		m, err := decodeRecord(row)
		if err != nil {
			continue
		}
		kind, _ := m["type"].(string)
		if kind == "" {
			continue
		}
		recognized = true
		if !jsontext.Value(row).IsValid() {
			// Scheme document stays disabled even if JSON storage repairs UTF-8.
			out = append(out, invalidDocument(string(row)))
		} else if !singBoxNonServers[kind] {
			raw, err := json.Marshal(m)
			if err != nil {
				continue
			}
			out = append(out, documentEntry("sing-box", string(raw)))
		}
		if len(out) == maxEntries {
			break
		}
	}
	if !recognized {
		return []Entry{invalidDocument(text)}
	}
	return out
}

// documentEntry turns one record of a document into an entry. A Shadowsocks record also fills Server, so the first
// path (#300) and FetchTest read it as they read an ss:// link.
func documentEntry(scheme, raw string) Entry {
	e, _ := documentEntryServer(scheme, raw)
	return e
}

// documentEntryServer is documentEntry with the launchplan server the record was parsed into (nil when it was not).
func documentEntryServer(scheme, raw string) (Entry, launchplan.Server) {
	e := Entry{Raw: raw, Scheme: scheme}
	p := parseTyped(scheme, raw)
	e.Name, e.Reason, e.Detail = p.name, p.reason, p.detail
	if p.host != "" {
		e.Address = joinAddress(p.host, p.port)
	}
	if ss, ok := p.server.(launchplan.ShadowsocksServer); ok {
		e.Server = &Server{Host: ss.Host, Port: ss.Port, Method: ss.Method, Password: ss.Password, Name: p.name}
		if e.Reason == "" && !SupportedMethod(ss.Method) {
			e.Reason = ReasonMethod
		}
	}
	if e.Reason == "" {
		e.Type = p.typeID
	}
	return e, p.server
}

// plain turns YAML maps (map[interface{}]interface{}) into JSON-friendly maps.
func plain(v any) any {
	switch t := v.(type) {
	case map[any]any:
		m := make(map[string]any, len(t))
		for k, val := range t {
			m[fmt.Sprint(k)] = plain(val)
		}
		return m
	case []any:
		for i := range t {
			t[i] = plain(t[i])
		}
		return t
	}
	return v
}

// fields reads a document record; a key nobody read refuses it, as query does for links.
type fields struct {
	m    map[string]any
	used map[string]bool
}

func (f *fields) str(key string) string {
	f.used[key] = true
	switch v := f.m[key].(type) {
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case int:
		return strconv.Itoa(v)
	case bool:
		return strconv.FormatBool(v)
	}
	return ""
}

func (f *fields) boolean(key string) bool {
	v := strings.ToLower(f.str(key))
	return v == "true" || v == "1"
}

func (f *fields) num(key string) (int, error) {
	v := f.str(key)
	if v == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, errOption(key)
	}
	return n, nil
}

func (f *fields) port(key string) (uint16, error) {
	n, err := f.num(key)
	if err != nil || n < 0 || n > 65535 {
		return 0, errOption(key)
	}
	return uint16(n), nil
}

func (f *fields) sub(key string) *fields {
	f.used[key] = true
	m, _ := f.m[key].(map[string]any)
	if m == nil {
		return nil
	}
	return &fields{m: m, used: map[string]bool{}}
}

func (f *fields) list(key string) []string {
	f.used[key] = true
	switch v := f.m[key].(type) {
	case string:
		if v == "" {
			return nil
		}
		return strings.Split(v, ",")
	case []any:
		var out []string
		for _, item := range v {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// ignore marks keys that never change how the server is reached.
func (f *fields) ignore(keys ...string) {
	for _, k := range keys {
		f.used[k] = true
	}
}

// ignoreIf marks a key when its value is empty or harmless.
func (f *fields) ignoreIf(key string, harmless ...string) {
	v, ok := f.m[key]
	if !ok {
		return
	}
	text := strings.ToLower(fmt.Sprint(v))
	if v == nil || text == "" || text == "false" {
		f.used[key] = true
		return
	}
	for _, h := range harmless {
		if text == h {
			f.used[key] = true
		}
	}
}

func (f *fields) rest() error {
	if f == nil {
		return nil
	}
	keys := make([]string, 0, len(f.m))
	for k := range f.m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if !f.used[k] {
			return errOption(k)
		}
	}
	return nil
}

// Preserve the SOCKS UoT version both before canonicalizing Entry.Raw and
// when reading it back. A fractional value can round to 1 or 2 in float64.
func decodeRecord(raw []byte) (map[string]any, error) {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	if _, object := m["udp_over_tcp"].(map[string]any); m["type"] == "socks" && object {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		var exact map[string]any
		if err := dec.Decode(&exact); err != nil {
			return nil, err
		}
		m["udp_over_tcp"] = exact["udp_over_tcp"]
	}
	return m, nil
}

func newFields(raw string) (*fields, error) {
	m, err := decodeRecord([]byte(raw))
	if err != nil {
		return nil, err
	}
	return &fields{m: m, used: map[string]bool{}}, nil
}

// parseSingBoxOutbound reads one sing-box outbound of the types launchplan builds.
func parseSingBoxOutbound(raw string) parsed {
	f, err := newFields(raw)
	if err != nil {
		return parsed{reason: ReasonMalformed}
	}
	kind := f.str("type")
	p := parsed{name: cleanName(f.str("tag")), host: strings.ToLower(f.str("server"))}
	port, err := f.port("server_port")
	if err != nil {
		return failed(p, err)
	}
	p.port = port
	f.ignore("domain_resolver")
	// str returns "" for lists, which would turn a network restriction into both networks.
	network, ok := f.m["network"].(string)
	if (!ok && f.m["network"] != nil) || (network != "" && (kind == "shadowsocks" || kind == "http")) {
		return failed(p, errOption("network"))
	}
	f.ignore("network")
	tlsFields := f.sub("tls")
	if tlsFields == nil && f.m["tls"] != nil && f.m["tls"] != false {
		return failed(p, errOption("tls"))
	}
	tls, err := singBoxTLS(tlsFields)
	if err != nil {
		return failed(p, err)
	}
	if tls != nil && (kind == "shadowsocks" || kind == "socks") {
		return failed(p, errOption("tls"))
	}
	switch kind {
	case "shadowsocks":
		f.ignoreIf("plugin")
		p.server = launchplan.ShadowsocksServer{Host: p.host, Port: port,
			Method: launchplan.NormalizeShadowsocksMethod(f.str("method")), Password: f.str("password")}
	case "socks":
		s := launchplan.SOCKSServer{Host: p.host, Port: port, Version: f.str("version"),
			Username: f.str("username"), Password: f.str("password"), Network: network}
		s.UDPOverTCP, s.UoTVersion, err = singBoxUoT(f, raw)
		if err != nil {
			return failed(p, err)
		}
		p.server = s
	case "http":
		s := launchplan.HTTPServer{Host: p.host, Port: port, Username: f.str("username"),
			Password: f.str("password"), Path: f.str("path"), TLS: tls}
		if _, present := f.m["headers"]; present {
			// Saved rows also reach this parser directly, outside ParseBody.
			if _, override := f.m["domain_resolver"]; override {
				return failed(p, errOption("domain_resolver"))
			}
			s.Headers = connectHeaders(f.sub("headers"))
			if s.Headers == nil || !jsontext.Value(raw).IsValid() {
				return failed(p, errOption("headers"))
			}
		}
		p.server = s
	case "trojan", "vmess", "vless":
		transport, terr := singBoxTransport(f.sub("transport"))
		if terr != nil {
			return failed(p, terr)
		}
		stream := launchplan.Stream{Network: network, TLS: tls, Transport: transport}
		switch kind {
		case "trojan":
			p.server = launchplan.TrojanServer{Host: p.host, Port: port, Password: f.str("password"), Stream: stream}
		case "vmess":
			aid, aerr := f.num("alter_id")
			if aerr != nil {
				return failed(p, aerr)
			}
			p.server = launchplan.VMessServer{Host: p.host, Port: port, UUID: f.str("uuid"), Security: f.str("security"),
				AlterID: aid, GlobalPadding: f.boolean("global_padding"), AuthenticatedLength: f.boolean("authenticated_length"),
				PacketEncoding: f.str("packet_encoding"), Stream: stream}
		default:
			p.server = launchplan.VLESSServer{Host: p.host, Port: port, UUID: f.str("uuid"), Flow: f.str("flow"),
				PacketEncoding: f.str("packet_encoding"), Stream: stream}
		}
	case "hysteria2":
		s := launchplan.Hysteria2Server{Host: p.host, Port: port, ServerPorts: f.list("server_ports"),
			HopInterval: f.str("hop_interval"), Password: f.str("password"), Network: network, TLS: tls}
		var nerr error
		if s.UpMbps, nerr = f.num("up_mbps"); nerr != nil {
			return failed(p, nerr)
		}
		if s.DownMbps, nerr = f.num("down_mbps"); nerr != nil {
			return failed(p, nerr)
		}
		if obfs := f.sub("obfs"); obfs != nil {
			if t := obfs.str("type"); t != "salamander" {
				return failed(p, errOption("obfs"))
			}
			s.ObfsPassword = obfs.str("password")
			if err := obfs.rest(); err != nil {
				return failed(p, errOption("obfs"))
			}
		}
		p.server = s
	case "tuic":
		p.server = launchplan.TUICServer{Host: p.host, Port: port, UUID: f.str("uuid"), Password: f.str("password"),
			CongestionControl: f.str("congestion_control"), UDPRelayMode: f.str("udp_relay_mode"),
			UDPOverStream: f.boolean("udp_over_stream"), ZeroRTTHandshake: f.boolean("zero_rtt_handshake"),
			Heartbeat: f.str("heartbeat"), Network: network, TLS: tls}
	default:
		p.reason = ReasonProtocol
		return p
	}
	if err := f.rest(); err != nil {
		return failed(p, err)
	}
	checked, plan := checkPlan(p)
	if s, ok := p.server.(launchplan.HTTPServer); ok && s.Headers != nil {
		// The planner can identify an offending field by its private name.
		// Never forward that name, even when only a size limit was exceeded.
		if strings.Contains(checked.detail, ":headers.") {
			return failed(p, errOption("headers"))
		}
		if checked.reason == "" && !matchesHTTPPlan(f.m, plan) {
			return failed(p, errOption("headers"))
		}
	}
	return checked
}

func singBoxUoT(f *fields, raw string) (bool, int, error) {
	value, present := f.m["udp_over_tcp"]
	if !present {
		return false, 0, nil
	}
	// Saved rows can reach this parser without singBoxEntries.
	if !jsontext.Value(raw).IsValid() {
		return false, 0, errOption("udp_over_tcp")
	}
	if enabled, ok := value.(bool); ok {
		f.ignore("udp_over_tcp")
		return enabled, 0, nil
	}
	u := f.sub("udp_over_tcp")
	if u == nil || u.m["enabled"] != true {
		return false, 0, errOption("udp_over_tcp")
	}
	u.ignore("enabled", "version")
	if err := u.rest(); err != nil {
		return false, 0, errOption("udp_over_tcp")
	}
	n, _ := u.m["version"].(json.Number)
	version, err := n.Int64()
	if err != nil || (version != 1 && version != 2) {
		return false, 0, errOption("udp_over_tcp.version")
	}
	return true, int(version), nil
}

// Compare the full native record, including sibling options that the
// permissive field readers might otherwise coerce or silently omit. The
// plan substitutes its own tag and the parser lowercases the server name.
func matchesHTTPPlan(input map[string]any, plan []byte) bool {
	var cfg struct{ Outbounds []map[string]any }
	if json.Unmarshal(plan, &cfg) != nil || len(cfg.Outbounds) != 1 {
		return false
	}
	out := cfg.Outbounds[0]
	host, ok := input["server"].(string)
	if !ok || out["server"] != strings.ToLower(host) {
		return false
	}
	out["server"] = host
	if tag, present := input["tag"]; present {
		label, ok := tag.(string)
		if !ok {
			return false
		}
		out["tag"] = label
	} else {
		delete(out, "tag")
	}
	return reflect.DeepEqual(input, out)
}

// connectHeaders accepts exactly one string per HTTP field. Keep spelling
// for the plan, but reject names that collide on the wire. The transport
// owns the authority, authentication, hop-by-hop fields and request framing.
// launchplan checks token syntax and size limits.
func connectHeaders(h *fields) map[string]string {
	if h == nil || len(h.m) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(h.m))
	out := make(map[string]string, len(h.m))
	for k, item := range h.m {
		v, ok := item.(string)
		name := strings.ToLower(k)
		if !ok || seen[name] || v == "" || strings.TrimSpace(v) != v || strings.ContainsFunc(v, unicode.IsControl) {
			return nil
		}
		switch name {
		case "host", "authorization", "proxy-authorization", "proxy-authenticate", "connection", "proxy-connection",
			"keep-alive", "upgrade", "http2-settings", "content-length", "transfer-encoding", "te", "trailer", "expect":
			return nil
		}
		seen[name] = true
		out[k] = v
	}
	return out
}

func singBoxTLS(f *fields) (*launchplan.TLS, error) {
	if f == nil || !f.boolean("enabled") {
		return nil, nil
	}
	t := &launchplan.TLS{ServerName: f.str("server_name"), DisableSNI: f.boolean("disable_sni"),
		Insecure: f.boolean("insecure"), ALPN: f.list("alpn"), MinVersion: f.str("min_version"),
		MaxVersion: f.str("max_version")}
	if u := f.sub("utls"); u != nil {
		if u.boolean("enabled") {
			t.Fingerprint = u.str("fingerprint")
		}
		u.ignore("fingerprint")
		if err := u.rest(); err != nil {
			return nil, errOption("tls.utls")
		}
	}
	if r := f.sub("reality"); r != nil {
		if r.boolean("enabled") {
			t.Reality = &launchplan.Reality{PublicKey: r.str("public_key"), ShortID: r.str("short_id")}
		}
		r.ignore("public_key", "short_id")
		if err := r.rest(); err != nil {
			return nil, errOption("tls.reality")
		}
	}
	if err := f.rest(); err != nil {
		return nil, errOption("tls." + string(err.(errOption)))
	}
	return t, nil
}

func singBoxTransport(f *fields) (launchplan.Transport, error) {
	var t launchplan.Transport
	if f == nil {
		return t, nil
	}
	t.Type = f.str("type")
	t.Path = f.str("path")
	t.ServiceName = f.str("service_name")
	if hosts := f.list("host"); len(hosts) > 0 {
		t.Host = strings.Join(hosts, ",")
	}
	ed, err := f.num("max_early_data")
	if err != nil || ed < 0 {
		return t, errOption("transport.max_early_data")
	}
	t.MaxEarlyData = uint32(ed)
	t.EarlyDataHeaderName = f.str("early_data_header_name")
	if h := f.sub("headers"); h != nil {
		t.Headers = map[string]string{}
		for k, value := range h.m {
			// sing-box accepts a list per header, but the launch plan holds one value.
			if list, ok := value.([]any); ok {
				if len(list) != 1 {
					return t, errOption("transport.headers")
				}
				value = list[0]
			}
			v, ok := value.(string)
			if !ok {
				return t, errOption("transport.headers")
			}
			t.Headers[k] = v
		}
	}
	if err := f.rest(); err != nil {
		return t, errOption("transport." + string(err.(errOption)))
	}
	return t, nil
}

// parseClashProxy reads one proxy of a Clash (mihomo) document of the types launchplan builds.
func parseClashProxy(raw string) parsed {
	f, err := newFields(raw)
	if err != nil {
		return parsed{reason: ReasonMalformed}
	}
	kind := strings.ToLower(f.str("type"))
	p := parsed{name: cleanName(f.str("name")), host: strings.ToLower(f.str("server"))}
	port, err := f.port("port")
	if err != nil {
		return failed(p, err)
	}
	p.port = port
	f.ignoreIf("tfo")
	f.ignoreIf("ip-version", "dual")
	f.ignoreIf("interface-name")
	f.ignoreIf("routing-mark", "0")
	// Only explicit udp: false restricts a Clash proxy to TCP.
	network := ""
	if f.m["udp"] != nil {
		switch strings.ToLower(f.str("udp")) {
		case "false", "0":
			if kind == "ss" {
				return failed(p, errOption("udp"))
			}
			network = "tcp"
		case "true", "1":
			if kind == "http" {
				return failed(p, errOption("udp"))
			}
		default:
			return failed(p, errOption("udp"))
		}
	}
	var tls *launchplan.TLS
	if kind == "ss" || kind == "socks5" {
		if f.boolean("tls") {
			return failed(p, errOption("tls"))
		}
	} else if kind != "http" || f.boolean("tls") {
		tls, err = clashTLS(f, kind == "trojan" || kind == "hysteria2" || kind == "tuic" || f.boolean("tls"))
		if err != nil {
			return failed(p, err)
		}
	}
	f.ignore("tls")
	switch kind {
	case "ss":
		if plugin := f.str("plugin"); plugin != "" {
			p.reason = ReasonPlugin
			return p
		}
		f.ignore("plugin-opts", "udp-over-tcp-version")
		f.ignoreIf("udp-over-tcp", "0")
		p.server = launchplan.ShadowsocksServer{Host: p.host, Port: port,
			Method: launchplan.NormalizeShadowsocksMethod(f.str("cipher")), Password: f.str("password")}
	case "socks5":
		p.server = launchplan.SOCKSServer{Host: p.host, Port: port, Username: f.str("username"), Password: f.str("password"), Network: network}
		f.ignoreIf("skip-cert-verify")
	case "http":
		p.server = launchplan.HTTPServer{Host: p.host, Port: port, Username: f.str("username"), Password: f.str("password"), TLS: tls}
		if tls == nil {
			f.ignoreIf("skip-cert-verify")
			f.ignoreIf("sni")
		}
	case "trojan", "vmess", "vless":
		transport, terr := clashTransport(f)
		if terr != nil {
			return failed(p, terr)
		}
		stream := launchplan.Stream{Network: network, TLS: tls, Transport: transport}
		switch kind {
		case "trojan":
			p.server = launchplan.TrojanServer{Host: p.host, Port: port, Password: f.str("password"), Stream: stream}
		case "vmess":
			aid, aerr := f.num("alterId")
			if aerr != nil {
				return failed(p, aerr)
			}
			p.server = launchplan.VMessServer{Host: p.host, Port: port, UUID: strings.ToLower(f.str("uuid")),
				Security: f.str("cipher"), AlterID: aid, PacketEncoding: "", Stream: stream}
		default:
			f.ignoreIf("encryption", "none")
			p.server = launchplan.VLESSServer{Host: p.host, Port: port, UUID: strings.ToLower(f.str("uuid")),
				Flow: f.str("flow"), PacketEncoding: "xudp", Stream: stream}
		}
	case "hysteria2":
		s := launchplan.Hysteria2Server{Host: p.host, Port: port, Password: f.str("password"), Network: network, TLS: tls}
		if ports := f.str("ports"); ports != "" {
			for _, item := range strings.Split(ports, ",") {
				s.ServerPorts = append(s.ServerPorts, strings.ReplaceAll(strings.TrimSpace(item), "-", ":"))
			}
		}
		switch obfs := f.str("obfs"); obfs {
		case "", "salamander":
			s.ObfsPassword = f.str("obfs-password")
		default:
			return failed(p, errOption("obfs"))
		}
		p.server = s
	case "tuic":
		p.server = launchplan.TUICServer{Host: p.host, Port: port, UUID: strings.ToLower(f.str("uuid")), Password: f.str("password"),
			CongestionControl: f.str("congestion-controller"), UDPRelayMode: f.str("udp-relay-mode"),
			ZeroRTTHandshake: f.boolean("reduce-rtt"), Heartbeat: clashHeartbeat(f.str("heartbeat-interval")), Network: network, TLS: tls}
	default:
		p.reason = ReasonProtocol
		return p
	}
	if err := f.rest(); err != nil {
		return failed(p, err)
	}
	return check(p)
}

// clashHeartbeat turns mihomo's milliseconds into a duration.
func clashHeartbeat(ms string) string {
	if ms == "" {
		return ""
	}
	return ms + "ms"
}

func clashTLS(f *fields, on bool) (*launchplan.TLS, error) {
	if !on {
		f.ignoreIf("skip-cert-verify")
		f.ignoreIf("servername")
		f.ignoreIf("sni")
		return nil, nil
	}
	t := &launchplan.TLS{Insecure: f.boolean("skip-cert-verify"), ALPN: f.list("alpn"),
		Fingerprint: f.str("client-fingerprint")}
	t.ServerName = f.str("servername")
	if sni := f.str("sni"); sni != "" {
		t.ServerName = sni
	}
	if r := f.sub("reality-opts"); r != nil {
		t.Reality = &launchplan.Reality{PublicKey: r.str("public-key"), ShortID: r.str("short-id")}
		r.ignoreIf("support-x25519mlkem768")
		if err := r.rest(); err != nil {
			return nil, errOption("reality-opts")
		}
	}
	return t, nil
}

func clashTransport(f *fields) (launchplan.Transport, error) {
	var t launchplan.Transport
	switch network := f.str("network"); network {
	case "", "tcp":
	case "ws":
		t.Type = "ws"
		if o := f.sub("ws-opts"); o != nil {
			t.Path = o.str("path")
			if h := o.sub("headers"); h != nil {
				t.Host = h.str("Host")
				if err := h.rest(); err != nil {
					return t, errOption("ws-opts.headers")
				}
			}
			ed, err := o.num("max-early-data")
			if err != nil || ed < 0 {
				return t, errOption("ws-opts.max-early-data")
			}
			t.MaxEarlyData = uint32(ed)
			t.EarlyDataHeaderName = o.str("early-data-header-name")
			if err := o.rest(); err != nil {
				return t, errOption("ws-opts")
			}
			wsHostHeader(&t)
		}
	case "grpc":
		t.Type = "grpc"
		if o := f.sub("grpc-opts"); o != nil {
			t.ServiceName = o.str("grpc-service-name")
			if err := o.rest(); err != nil {
				return t, errOption("grpc-opts")
			}
		}
	case "h2":
		t.Type = "http"
		if o := f.sub("h2-opts"); o != nil {
			t.Path = o.str("path")
			t.Host = strings.Join(o.list("host"), ",")
			if err := o.rest(); err != nil {
				return t, errOption("h2-opts")
			}
		}
	default:
		return t, errOption("network")
	}
	return t, nil
}

// joinAddress is host:port for the list and for reconcile.
func joinAddress(host string, port uint16) string {
	if strings.Contains(host, ":") {
		return "[" + host + "]:" + strconv.Itoa(int(port))
	}
	return host + ":" + strconv.Itoa(int(port))
}
