package subscription

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v2"

	"ThroneCore/crown/launchplan"
)

// Outbound types of a sing-box document that are no server: they are skipped as comments are.
var singBoxNonServers = map[string]bool{"direct": true, "block": true, "dns": true, "selector": true, "urltest": true}

// parseDocument reads a whole sing-box JSON or Clash YAML document. ok is false when the text is neither: the caller
// then keeps it as one entry with ReasonFormat.
func parseDocument(text string) ([]Entry, bool) {
	if strings.HasPrefix(text, "{") || strings.HasPrefix(text, "[") {
		var doc any
		if err := json.Unmarshal([]byte(text), &doc); err != nil {
			return nil, false
		}
		return singBoxEntries(doc)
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

// singBoxEntries reads {"outbounds": [...]}, a bare list of outbounds or one outbound. An Xray document ("protocol"
// instead of "type") is not read.
func singBoxEntries(doc any) ([]Entry, bool) {
	var list []any
	switch d := doc.(type) {
	case []any:
		list = d
	case map[string]any:
		if outbounds, ok := d["outbounds"].([]any); ok {
			list = outbounds
		} else if _, ok := d["type"]; ok {
			list = []any{d}
		}
	}
	var out []Entry
	recognized := false
	for _, item := range list {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		kind, _ := m["type"].(string)
		if kind == "" {
			continue
		}
		recognized = true
		if singBoxNonServers[kind] {
			continue
		}
		raw, err := json.Marshal(m)
		if err != nil {
			continue
		}
		out = append(out, documentEntry("sing-box", string(raw)))
		if len(out) == maxEntries {
			break
		}
	}
	return out, recognized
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

func newFields(raw string) (*fields, error) {
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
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
		p.server = launchplan.SOCKSServer{Host: p.host, Port: port, Version: f.str("version"),
			Username: f.str("username"), Password: f.str("password"), Network: network}
	case "http":
		p.server = launchplan.HTTPServer{Host: p.host, Port: port, Username: f.str("username"),
			Password: f.str("password"), Path: f.str("path"), TLS: tls}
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
	return check(p)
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
