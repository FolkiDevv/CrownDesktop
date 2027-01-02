package subscription

import (
	"errors"
	"strconv"
	"strings"

	"ThroneCore/crown/launchplan"
)

// ReasonOption: the link carries an option Crown cannot honour (an unknown key, a transport the core lacks, a pinned
// certificate, ECH). The option is never dropped: the record stays, but does not run.
const ReasonOption = "unsupported-option"

// checkPort is the local port a parsed profile is checked against. Port 1 is a placeholder's port, so no parsed server
// can be the check's own listener.
const checkPort = 1

// errOption marks an option the parser does not take; its text is the option's name, never its value.
type errOption string

func (e errOption) Error() string { return "unsupported option " + string(e) }

// LaunchServer gives the typed server of a runnable entry: the profile that core/crown/launchplan builds a plan for.
// It parses the raw text again and builds the plan (Check), so it works on records read back from disk and never on
// fields stored beside the text.
func (e Entry) LaunchServer() (launchplan.Server, error) {
	server, a := resolve(e)
	if !a.Available() {
		return nil, a.err()
	}
	return server, nil
}

// Launchable says whether a plan can be built for the entry: a usable Shadowsocks server, or a typed profile of another
// type that passed launchplan's checks.
func (e Entry) Launchable() bool { return e.Reason == "" && (e.Server != nil || e.Type != "") }

// parsed is a typed profile read from a link or a document.
type parsed struct {
	server launchplan.Server
	typeID string
	name   string
	host   string
	port   uint16
	reason string
	detail string
}

// parseTyped reads one share link or one document record (scheme "sing-box" or "clash") of a type launchplan builds.
func parseTyped(scheme, raw string) parsed {
	switch scheme {
	case "sing-box":
		return parseSingBoxOutbound(raw)
	case "clash":
		return parseClashProxy(raw)
	}
	var p parsed
	var err error
	switch scheme {
	case "socks", "socks4", "socks4a", "socks5":
		p, err = parseSOCKSLink(scheme, raw)
	case "http", "https":
		p, err = parseHTTPLink(scheme, raw)
	case "trojan":
		p, err = parseTrojanLink(raw)
	case "vless":
		p, err = parseVLESSLink(raw)
	case "vmess":
		p, err = parseVMessLink(raw)
	case "hysteria2", "hy2":
		p, err = parseHysteria2Link(raw)
	case "tuic":
		p, err = parseTUICLink(raw)
	default:
		return parsed{reason: ReasonProtocol}
	}
	if err != nil {
		return failed(p, err)
	}
	return check(p)
}

// failed turns a parse error into a reason; the detail names an option, never a value.
func failed(p parsed, err error) parsed {
	p.server = nil
	var opt errOption
	if errors.As(err, &opt) {
		p.reason, p.detail = ReasonOption, string(opt)
		return p
	}
	p.reason = ReasonMalformed
	return p
}

// check gives the reason a parsed server cannot run: a placeholder, a documentation address, or launchplan's refusal.
func check(p parsed) parsed {
	checked, _ := checkPlan(p)
	return checked
}

// checkPlan also returns the exact bytes used for option readback.
func checkPlan(p parsed) (parsed, []byte) {
	if p.server == nil {
		p.reason = ReasonMalformed
		return p, nil
	}
	row, _ := launchplan.Lookup(p.server.TypeID())
	p.typeID = row.ID
	switch {
	case IsPlaceholder(p.host, int(p.port)):
		p.reason = ReasonPlaceholder
		return p, nil
	case unroutable(p.host):
		p.reason = ReasonUnroutable
		return p, nil
	}
	plan, err := launchplan.ProxyOnly(p.server, checkPort)
	if err != nil {
		p.reason, p.detail = planReason(p.typeID, err)
	}
	return p, plan
}

// planReason maps launchplan's refusal to a reason and a detail "code:field". The message may quote a value, so it is
// left out. A type whose plan launchplan only checks (LaunchChecked) gets ReasonCheckedOnly: it is ported, its launch
// is not approved.
func planReason(typeID string, err error) (string, string) {
	var pe *launchplan.Error
	if !errors.As(err, &pe) {
		return ReasonMalformed, ""
	}
	detail := string(pe.Code)
	if pe.Field != "" {
		detail += ":" + pe.Field
	}
	if pe.Code == launchplan.CodeNotPorted && typeID != "" && launchplan.CanCheck(typeID) == nil {
		return ReasonCheckedOnly, detail
	}
	switch pe.Code {
	case launchplan.CodeNotPorted, launchplan.CodeUnknownType, launchplan.CodeRefused:
		return ReasonProtocol, detail
	case launchplan.CodeMethod:
		return ReasonMethod, detail
	case launchplan.CodeOption, launchplan.CodeConflict:
		return ReasonOption, detail
	}
	return ReasonMalformed, detail
}

// linkParts is a share link split the way QUrl splits it: user info, host, port, query (kept in order, with '+' as
// it is) and the decoded fragment. Go's url.Parse refuses some links QUrl takes (a port list), and its query decoder
// turns '+' into a space, which breaks base64 passwords.
type linkParts struct {
	user, password string
	hasPassword    bool
	host           string
	port           uint16
	portText       string
	path           string
	query          *query
	name           string
}

func splitLink(raw string) (linkParts, error) {
	var lp linkParts
	_, rest, ok := strings.Cut(raw, "://")
	if !ok {
		return lp, errors.New("no scheme")
	}
	if hash := strings.IndexByte(rest, '#'); hash >= 0 {
		lp.name = cleanName(percentDecode(rest[hash+1:]))
		rest = rest[:hash]
	}
	rawQuery := ""
	if q := strings.IndexByte(rest, '?'); q >= 0 {
		rawQuery, rest = rest[q+1:], rest[:q]
	}
	if slash := strings.IndexByte(rest, '/'); slash >= 0 {
		lp.path, rest = rest[slash:], rest[:slash]
	}
	if at := strings.LastIndexByte(rest, '@'); at >= 0 {
		userInfo := rest[:at]
		rest = rest[at+1:]
		user, password, has := strings.Cut(userInfo, ":")
		lp.user, lp.password, lp.hasPassword = percentDecode(user), percentDecode(password), has
	}
	if strings.HasSuffix(rest, ":") {
		return lp, errors.New("empty port")
	}
	host, port := rest, ""
	if strings.HasPrefix(rest, "[") {
		end := strings.IndexByte(rest, ']')
		if end < 0 {
			return lp, errors.New("bad host")
		}
		host = rest[1:end]
		port = strings.TrimPrefix(rest[end+1:], ":")
	} else if colon := strings.LastIndexByte(rest, ':'); colon >= 0 {
		host, port = rest[:colon], rest[colon+1:]
	}
	host = strings.ToLower(percentDecode(host))
	if host == "" || strings.ContainsAny(host, " /\\@?#%") {
		return lp, errors.New("bad host")
	}
	lp.host, lp.portText = host, port
	if port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil {
			return lp, errors.New("bad port")
		}
		lp.port = uint16(n)
	}
	q, err := parseQuery(rawQuery)
	if err != nil {
		return lp, err
	}
	lp.query = q
	return lp, nil
}

// query is a link's query: each key read is marked, and a key nobody read refuses the link.
type query struct {
	values map[string]string
	used   map[string]bool
}

func parseQuery(raw string) (*query, error) {
	q := &query{values: map[string]string{}, used: map[string]bool{}}
	for _, item := range strings.Split(raw, "&") {
		if item == "" {
			continue
		}
		key, value, _ := strings.Cut(item, "=")
		key = percentDecode(key)
		if _, dup := q.values[key]; dup {
			return nil, errOption(key)
		}
		q.values[key] = percentDecode(value)
	}
	return q, nil
}

func (q *query) get(key string) string {
	q.used[key] = true
	return q.values[key]
}

func (q *query) has(key string) bool {
	_, ok := q.values[key]
	q.used[key] = true
	return ok
}

// flag is a "1"/"true" switch.
func (q *query) flag(keys ...string) bool {
	on := false
	for _, k := range keys {
		if q.has(k) {
			v := strings.ToLower(strings.TrimSpace(q.values[k]))
			on = v == "1" || v == "true"
		}
	}
	return on
}

// ignore marks keys that change nothing when they hold one of the given values ("" always counts).
func (q *query) ignore(key string, harmless ...string) {
	v, ok := q.values[key]
	if !ok {
		return
	}
	v = strings.ToLower(strings.TrimSpace(v))
	if v == "" {
		q.used[key] = true
		return
	}
	for _, h := range harmless {
		if v == h {
			q.used[key] = true
			return
		}
	}
}

// rest refuses the link if a key was not read: an option Crown does not know is never dropped.
func (q *query) rest() error {
	for key := range q.values {
		if !q.used[key] {
			return errOption(key)
		}
	}
	return nil
}

// linkTLS reads the TLS keys of a link (TLS::ParseFromLink). on is TLS by default; force makes it required (QUIC).
func linkTLS(q *query, on, force bool) (*launchplan.TLS, error) {
	security := strings.ToLower(strings.TrimSpace(q.get("security")))
	switch security {
	case "":
	case "tls", "true", "1", "reality":
		on = true
	case "none", "false", "0":
		on = force
	default:
		return nil, errOption("security")
	}
	t := &launchplan.TLS{
		ServerName:  strings.TrimSpace(q.get("sni")),
		DisableSNI:  q.flag("disable_sni"),
		Insecure:    q.flag("allowInsecure", "allow_insecure", "insecure"),
		Fingerprint: strings.ToLower(strings.TrimSpace(q.get("fp"))),
		MinVersion:  strings.TrimSpace(q.get("tls_min_version")),
		MaxVersion:  strings.TrimSpace(q.get("tls_max_version")),
	}
	if peer := strings.TrimSpace(q.get("peer")); peer != "" {
		t.ServerName = peer
	}
	if alpn := q.get("alpn"); alpn != "" {
		for _, a := range strings.Split(alpn, ",") {
			if a = strings.TrimSpace(a); a != "" {
				t.ALPN = append(t.ALPN, a)
			}
		}
	}
	q.has("spx") // REALITY's spider path: the core has no such option and it changes no check
	if q.has("pbk") {
		if strings.TrimSpace(q.values["pqv"]) != "" {
			return nil, errOption("pqv")
		}
		q.ignore("pqv")
		t.Reality = &launchplan.Reality{PublicKey: strings.TrimSpace(q.values["pbk"]), ShortID: strings.TrimSpace(q.get("sid"))}
		on = true
	} else if security == "reality" {
		return nil, errOption("pbk")
	} else {
		q.ignore("sid")
	}
	if !on {
		return nil, nil
	}
	return t, nil
}

// linkTransport reads the V2Ray transport keys (Transport::ParseFromLink) for Trojan, VLESS and VMess.
func linkTransport(q *query) (launchplan.Transport, error) {
	var t launchplan.Transport
	kind := strings.ToLower(strings.TrimSpace(q.get("type")))
	switch kind {
	case "", "tcp", "raw":
		kind = ""
	case "ws", "websocket":
		kind = "ws"
	case "h2", "http":
		kind = "http"
	case "grpc", "gun":
		kind = "grpc"
	case "httpupgrade", "quic":
	default:
		return t, errOption("type")
	}
	q.ignore("headerType", "none")
	t.Type = kind
	t.Host = q.get("host")
	t.Path = q.get("path")
	t.ServiceName = q.get("serviceName")
	if kind == "grpc" {
		q.ignore("mode", "gun")
	}
	if v := q.get("max_early_data"); v != "" {
		n, err := strconv.ParseUint(v, 10, 32)
		if err != nil {
			return t, errOption("max_early_data")
		}
		t.MaxEarlyData = uint32(n)
	}
	t.EarlyDataHeaderName = q.get("early_data_header_name")
	takeEarlyData(&t)
	wsHostHeader(&t)
	if kind == "" && (t.Host != "" || t.Path != "" || t.ServiceName != "") {
		return t, errOption("path")
	}
	return t, nil
}

// wsHostHeader moves the host of a WebSocket link into the Host header: the core's ws transport has no host field.
func wsHostHeader(t *launchplan.Transport) {
	if t.Type != "ws" || t.Host == "" {
		return
	}
	if t.Headers == nil {
		t.Headers = map[string]string{}
	}
	t.Headers["Host"] = t.Host
	t.Host = ""
}

// takeEarlyData moves "?ed=N" of a WebSocket path into the early-data fields (Transport::TakeWsEarlyData).
func takeEarlyData(t *launchplan.Transport) {
	if t.Type != "ws" && t.Type != "httpupgrade" {
		return
	}
	path, rawQuery, ok := strings.Cut(t.Path, "?")
	if !ok {
		return
	}
	ed, rest := "", []string{}
	for _, item := range strings.Split(rawQuery, "&") {
		if v, isEd := strings.CutPrefix(item, "ed="); isEd {
			ed = v
			continue
		}
		rest = append(rest, item)
	}
	n, err := strconv.ParseUint(ed, 10, 32)
	if ed == "" || err != nil {
		return
	}
	t.MaxEarlyData = uint32(n)
	if t.EarlyDataHeaderName == "" {
		t.EarlyDataHeaderName = "Sec-WebSocket-Protocol"
	}
	t.Path = path
	if len(rest) > 0 {
		t.Path += "?" + strings.Join(rest, "&")
	}
}

func parseSOCKSLink(scheme, raw string) (parsed, error) {
	lp, err := splitLink(raw)
	p := parsed{name: lp.name, host: lp.host, port: lp.port}
	if err != nil {
		return p, err
	}
	s := launchplan.SOCKSServer{Host: lp.host, Port: lp.port, Username: lp.user, Password: lp.password}
	if !lp.hasPassword && lp.user != "" {
		if data, err := decodeBase64(lp.user); err == nil {
			if user, password, ok := strings.Cut(string(data), ":"); ok {
				s.Username, s.Password = user, password
			}
		}
	}
	switch scheme {
	case "socks4":
		s.Version = "4"
	case "socks4a":
		s.Version = "4a"
	}
	if lp.query.has("version") {
		s.Version = strings.ToLower(strings.TrimSpace(lp.query.values["version"]))
	}
	if s.Version == "5" {
		s.Version = ""
	}
	// Qt treats positive int32 values as a switch, leaving the UoT version at its default.
	uot := strings.TrimSpace(lp.query.get("uot"))
	n, err := strconv.ParseInt(uot, 10, 32)
	s.UDPOverTCP = strings.EqualFold(uot, "true") || (err == nil && n > 0)
	lp.query.ignore("gateway", "0", "false")
	if err := lp.query.rest(); err != nil {
		return p, err
	}
	if lp.portText == "" {
		s.Port = 1080
	}
	p.port, p.server = s.Port, s
	return p, nil
}

func parseHTTPLink(scheme, raw string) (parsed, error) {
	lp, err := splitLink(raw)
	p := parsed{name: lp.name, host: lp.host, port: lp.port}
	if err != nil {
		return p, err
	}
	if lp.path != "" && lp.path != "/" {
		return p, errOption("path")
	}
	s := launchplan.HTTPServer{Host: lp.host, Port: lp.port, Username: lp.user, Password: lp.password}
	if !lp.hasPassword && lp.user != "" {
		if data, err := decodeBase64(lp.user); err == nil {
			if user, password, ok := strings.Cut(string(data), ":"); ok {
				s.Username, s.Password = user, password
			}
		}
	}
	if s.Username == "" && s.Password != "" {
		s.Username = s.Password
	}
	s.Path = lp.query.get("path")
	if raw := lp.query.get("headers"); raw != "" {
		items := strings.Split(raw, ",")
		if len(items)%2 != 0 {
			return p, errOption("headers")
		}
		s.Headers = map[string]string{}
		for i := 0; i < len(items); i += 2 {
			s.Headers[percentDecode(items[i])] = percentDecode(items[i+1])
		}
	}
	tls, err := linkTLS(lp.query, scheme == "https", false)
	if err != nil {
		return p, err
	}
	s.TLS = tls
	if err := lp.query.rest(); err != nil {
		return p, err
	}
	if lp.portText == "" {
		s.Port = 80
		if s.TLS != nil {
			s.Port = 443
		}
	}
	p.port, p.server = s.Port, s
	return p, nil
}

func parseTrojanLink(raw string) (parsed, error) {
	lp, err := splitLink(raw)
	p := parsed{name: lp.name, host: lp.host, port: lp.port}
	if err != nil {
		return p, err
	}
	password := lp.user
	if lp.hasPassword {
		password += ":" + lp.password
	}
	q := lp.query
	tls, err := linkTLS(q, true, false)
	if err != nil {
		return p, err
	}
	transport, err := linkTransport(q)
	if err != nil {
		return p, err
	}
	if ws := strings.ToLower(q.get("ws")); !q.has("type") && (ws == "1" || ws == "true") {
		transport.Type, transport.Path = "ws", q.get("wspath")
		if !q.has("host") && tls != nil {
			transport.Host = tls.ServerName
		}
		takeEarlyData(&transport)
		wsHostHeader(&transport)
	} else {
		q.ignore("ws", "0", "false")
	}
	if err := q.rest(); err != nil {
		return p, err
	}
	s := launchplan.TrojanServer{Host: lp.host, Port: lp.port, Password: password,
		Stream: launchplan.Stream{TLS: tls, Transport: transport}}
	if lp.portText == "" {
		s.Port = 443
	}
	p.port, p.server = s.Port, s
	return p, nil
}

func parseVLESSLink(raw string) (parsed, error) {
	lp, err := splitLink(raw)
	p := parsed{name: lp.name, host: lp.host, port: lp.port}
	if err != nil {
		return p, err
	}
	q := lp.query
	q.ignore("encryption", "none")
	flow := strings.ToLower(strings.TrimSpace(q.get("flow")))
	packetEncoding := q.get("packetEncoding")
	if packetEncoding == "" {
		packetEncoding = "xudp"
	}
	tls, err := linkTLS(q, false, false)
	if err != nil {
		return p, err
	}
	transport, err := linkTransport(q)
	if err != nil {
		return p, err
	}
	if err := q.rest(); err != nil {
		return p, err
	}
	s := launchplan.VLESSServer{Host: lp.host, Port: lp.port, UUID: strings.ToLower(lp.user), Flow: flow,
		PacketEncoding: packetEncoding, Stream: launchplan.Stream{TLS: tls, Transport: transport}}
	if lp.portText == "" {
		s.Port = 443
	}
	p.port, p.server = s.Port, s
	return p, nil
}

func parseHysteria2Link(raw string) (parsed, error) {
	// A port list ("443,1000-2000") is no port QUrl or Go reads: cut it out of the authority first.
	ports := []string(nil)
	scheme, rest, _ := strings.Cut(raw, "://")
	end := strings.IndexAny(rest, "/?#")
	if end < 0 {
		end = len(rest)
	}
	authority := rest[:end]
	if colon := strings.LastIndexByte(authority, ':'); colon > strings.LastIndexByte(authority, ']') &&
		colon > strings.LastIndexByte(authority, '@') {
		list := authority[colon+1:]
		if strings.ContainsAny(list, ",-") {
			for _, item := range strings.Split(list, ",") {
				ports = append(ports, strings.ReplaceAll(strings.TrimSpace(item), "-", ":"))
			}
			main, _, isRange := strings.Cut(ports[0], ":")
			if !isRange {
				ports = ports[1:]
			}
			authority = authority[:colon+1] + main
		}
	}
	lp, err := splitLink(scheme + "://" + authority + rest[end:])
	p := parsed{name: lp.name, host: lp.host, port: lp.port}
	if err != nil {
		return p, err
	}
	q := lp.query
	password := lp.user
	if lp.hasPassword {
		password += ":" + lp.password
	}
	s := launchplan.Hysteria2Server{Host: lp.host, Port: lp.port, Password: password, ServerPorts: ports}
	if mport := q.get("mport"); mport != "" {
		for _, item := range strings.Split(mport, ",") {
			s.ServerPorts = append(s.ServerPorts, strings.ReplaceAll(strings.TrimSpace(item), "-", ":"))
		}
	}
	switch obfs := strings.ToLower(strings.TrimSpace(q.get("obfs"))); obfs {
	case "", "salamander", "none":
		s.ObfsPassword = q.get("obfs-password")
		if obfs == "none" && s.ObfsPassword != "" {
			return p, errOption("obfs")
		}
	default:
		return p, errOption("obfs")
	}
	s.HopInterval = strings.TrimSpace(q.get("hop_interval"))
	tls, err := linkTLS(q, true, true)
	if err != nil {
		return p, err
	}
	s.TLS = tls
	if err := q.rest(); err != nil {
		return p, err
	}
	if lp.portText == "" {
		s.Port = 443
	}
	p.port, p.server = s.Port, s
	return p, nil
}

func parseTUICLink(raw string) (parsed, error) {
	lp, err := splitLink(raw)
	p := parsed{name: lp.name, host: lp.host, port: lp.port}
	if err != nil {
		return p, err
	}
	q := lp.query
	s := launchplan.TUICServer{Host: lp.host, Port: lp.port, UUID: strings.ToLower(lp.user), Password: lp.password,
		CongestionControl: strings.ToLower(strings.TrimSpace(q.get("congestion_control"))),
		UDPRelayMode:      strings.ToLower(strings.TrimSpace(q.get("udp_relay_mode"))),
		UDPOverStream:     q.flag("udp_over_stream"),
		ZeroRTTHandshake:  q.flag("zero_rtt_handshake", "reduce_rtt"),
		Heartbeat:         strings.TrimSpace(q.get("heartbeat")),
	}
	tls, err := linkTLS(q, true, true)
	if err != nil {
		return p, err
	}
	s.TLS = tls
	if err := q.rest(); err != nil {
		return p, err
	}
	if lp.portText == "" {
		s.Port = 443
	}
	p.port, p.server = s.Port, s
	return p, nil
}

// parseVMessLink reads the V2RayN form (vmess://base64 of a JSON object) and the standard URL form.
func parseVMessLink(raw string) (parsed, error) {
	payload := raw[strings.Index(raw, "://")+3:]
	if hash := strings.IndexByte(payload, '#'); hash >= 0 {
		payload = payload[:hash]
	}
	if data, err := decodeBase64(percentDecode(payload)); err == nil && strings.HasPrefix(strings.TrimSpace(string(data)), "{") {
		return parseVMessJSON(data)
	}
	lp, err := splitLink(raw)
	p := parsed{name: lp.name, host: lp.host, port: lp.port}
	if err != nil {
		return p, err
	}
	q := lp.query
	security := q.get("encryption")
	tls, err := linkTLS(q, false, false)
	if err != nil {
		return p, err
	}
	transport, err := linkTransport(q)
	if err != nil {
		return p, err
	}
	if err := q.rest(); err != nil {
		return p, err
	}
	s := launchplan.VMessServer{Host: lp.host, Port: lp.port, UUID: strings.ToLower(lp.user), Security: security,
		Stream: launchplan.Stream{TLS: tls, Transport: transport}}
	if lp.portText == "" {
		s.Port = 443
	}
	p.port, p.server = s.Port, s
	return p, nil
}

func parseVMessJSON(data []byte) (parsed, error) {
	f, err := newFields(string(data))
	if err != nil {
		return parsed{}, err
	}
	p := parsed{name: cleanName(f.str("ps")), host: strings.ToLower(strings.TrimSpace(f.str("add")))}
	port, err := f.port("port")
	if err != nil {
		return p, err
	}
	p.port = port
	aid, err := f.num("aid")
	if err != nil {
		return p, err
	}
	security := strings.ToLower(strings.TrimSpace(f.str("scy")))
	uuid := strings.ToLower(strings.TrimSpace(f.str("id")))
	f.ignore("v", "test")
	for _, k := range []string{"throneExtra", "fm", "finalmask", "pqv", "ech", "vcn"} {
		f.ignoreIf(k)
	}
	// The JSON fields map onto the link keys, so TLS and the transport are read by the same code.
	q := &query{values: map[string]string{}, used: map[string]bool{}}
	put := func(key, value string) {
		if value != "" {
			q.values[key] = value
		}
	}
	net, kind := strings.ToLower(f.str("net")), strings.ToLower(f.str("type"))
	if (net == "" || net == "tcp" || net == "raw") && kind == "http" {
		return p, errOption("type")
	}
	if kind != "" && kind != "none" && net != "tcp" && net != "" && net != "raw" && net != "grpc" {
		return p, errOption("type")
	}
	put("type", net)
	put("host", f.str("host"))
	if net == "grpc" {
		put("serviceName", f.str("path"))
		f.ignoreIf("type", "gun", "multi", "none")
	} else {
		put("path", f.str("path"))
	}
	switch tlsMode := strings.ToLower(strings.TrimSpace(f.str("tls"))); tlsMode {
	case "", "none":
	case "tls", "reality":
		put("security", tlsMode)
	default:
		return p, errOption("tls")
	}
	for _, k := range []string{"sni", "alpn", "fp", "pbk", "sid", "spx"} {
		put(k, f.str(k))
	}
	if f.boolean("allowInsecure") || f.boolean("insecure") {
		put("allowInsecure", "1")
	}
	if err := f.rest(); err != nil {
		return p, err
	}
	tls, err := linkTLS(q, false, false)
	if err != nil {
		return p, err
	}
	transport, err := linkTransport(q)
	if err != nil {
		return p, err
	}
	if err := q.rest(); err != nil {
		return p, err
	}
	p.server = launchplan.VMessServer{Host: p.host, Port: port, UUID: uuid,
		Security: security, AlterID: aid, Stream: launchplan.Stream{TLS: tls, Transport: transport}}
	return p, nil
}
