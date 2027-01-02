package importplan

import (
	"encoding/base64"
	jsonv2 "encoding/json/v2"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"

	"ThroneCore/crown/launchplan"
	"ThroneCore/crown/subscription"
)

// Normalize the field spellings shared by wg-quick, Amnezia and Qt links.
// Refuse conflicting singleton values rather than choosing an arbitrary key.
type wgFields map[string]string

// Amnezia exports can carry the interface MTU beside the INI.
func withMTU(text, mtu string) string {
	n, err := strconv.ParseUint(mtu, 10, 16)
	if err != nil {
		return ""
	}
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for i, line := range lines {
		body, _, _ := strings.Cut(line, "#")
		key, _, _ := strings.Cut(body, "=")
		switch strings.ToLower(strings.TrimSpace(key)) {
		case "mtu":
			return text
		case "[interface]":
			lines[i] += "\nMTU = " + strconv.FormatUint(n, 10)
		}
	}
	return strings.Join(lines, "\n")
}

func (f wgFields) put(key, value string) bool {
	key = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(key), "_", ""))
	value = strings.TrimSpace(value)
	switch key {
	case "pk":
		key = "privatekey"
	case "peerpublickey", "peerpk", "pub", "peerpub":
		key = "publickey"
	case "psk":
		key = "presharedkey"
	case "keepalive", "persistentkeepaliveinterval":
		key = "persistentkeepalive"
	case "localaddress", "ip":
		key = "address"
		value = strings.ReplaceAll(value, "-", ",")
	case "preup", "postup", "predown", "postdown":
		return false
	}
	if key == "" || value == "" || !validText(value) || strings.ContainsAny(value, "\r\n") {
		return false
	}
	if old, exists := f[key]; exists {
		switch key {
		case "address":
			// Limit repeated concatenation even for compressed QR payloads.
			if len(old)+len(value) > 8192 {
				return false
			}
			value = old + "," + value
		case "allowedips", "dns":
			// Kept verbatim in the original file, never applied locally.
		default:
			return false
		}
	}
	f[key] = value
	return true
}

func wireGuardFile(text string) ([]subscription.Entry, string) {
	const bad = subscription.ReasonMalformed
	if !validText(text) {
		return nil, bad
	}
	f := wgFields{}
	section := ""
	for _, raw := range strings.Split(strings.ReplaceAll(text, "\r", "\n"), "\n") {
		line, _, _ := strings.Cut(raw, "#")
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, ";") {
			continue
		}
		switch strings.ToLower(line) {
		case "[interface]":
			if section != "" {
				return nil, bad
			}
			section = "interface"
		case "[peer]":
			if section != "interface" {
				return nil, bad
			}
			section = "peer"
		default:
			key, value, ok := strings.Cut(line, "=")
			if section == "" || !ok || strings.Contains(line, "://") || !f.put(key, value) {
				return nil, bad
			}
		}
	}
	if section != "peer" || !f.valid() {
		return nil, bad
	}
	// Keep the full original config in a Qt-readable vpn:// envelope. The
	// own-server deduplicator strips a trailing #fragment from share links.
	// An INI comment must never hide a changed endpoint or key from it.
	raw := "vpn://" + base64.RawURLEncoding.EncodeToString([]byte(text))
	if len(raw) > subscription.MaxTextBytes {
		return nil, subscription.ReasonTooLarge
	}
	return []subscription.Entry{{Scheme: "vpn", Raw: raw, Name: "WireGuard", Reason: subscription.ReasonCheckedOnly}}, ""
}

func wireGuardLink(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || strings.HasSuffix(u.Host, ":") || (u.Path != "" && u.Path != "/") {
		return false
	}
	port := u.Port()
	if port == "" {
		port = "51820"
	}
	f := wgFields{"endpoint": net.JoinHostPort(u.Hostname(), port)}
	if u.User != nil {
		if _, ok := u.User.Password(); ok || !f.put("private_key", u.User.Username()) {
			return false
		}
	}
	// '+' in base64 is literal in these links.
	for _, part := range strings.Split(u.RawQuery, "&") {
		key, value, ok := strings.Cut(part, "=")
		v, err := url.PathUnescape(value)
		if !ok || err != nil || !f.put(key, v) {
			return false
		}
	}
	return f.valid()
}

func reservedBytes(s string) []byte {
	if s == "" {
		return nil
	}
	if !strings.Contains(s, ",") {
		return decode(s)
	}
	var b []byte
	for _, part := range strings.Split(s, ",") {
		n, err := strconv.ParseUint(strings.TrimSpace(part), 10, 8)
		if err != nil {
			return nil
		}
		b = append(b, byte(n))
	}
	return b
}

// Validate the mandatory profile and the options represented by launchplan.
// Keep the original data for storage only. Checked never authorizes launch.
func (f wgFields) valid() bool {
	host, port, err := net.SplitHostPort(f["endpoint"])
	if err != nil {
		return false
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		return false
	}
	wg := launchplan.WireGuardServer{Host: host, Port: uint16(n), PrivateKey: f["privatekey"],
		PeerPublicKey: f["publickey"], PreSharedKey: f["presharedkey"], Reserved: reservedBytes(f["reserved"])}
	if f["reserved"] != "" && len(wg.Reserved) != 3 {
		return false
	}
	for _, addr := range strings.Split(f["address"], ",") {
		addr = strings.TrimSpace(addr)
		if ip, err := netip.ParseAddr(addr); err == nil {
			addr = netip.PrefixFrom(ip, ip.BitLen()).String()
		}
		wg.Address = append(wg.Address, addr)
	}
	if mtu := f["mtu"]; mtu != "" {
		n, err := strconv.ParseUint(mtu, 10, 32)
		if err != nil {
			return false
		}
		wg.MTU = uint32(n)
	}
	a := launchplan.AmneziaWG{H1: f["h1"], H2: f["h2"], H3: f["h3"], H4: f["h4"]}
	for k, dst := range map[string]*int{"persistentkeepalive": &wg.PersistentKeepalive, "workers": &wg.Workers,
		"jc": &a.Jc, "jmin": &a.Jmin, "jmax": &a.Jmax, "s1": &a.S1, "s2": &a.S2, "s3": &a.S3, "s4": &a.S4} {
		if s := f[k]; s != "" {
			v, err := strconv.ParseUint(s, 10, 31)
			if err != nil {
				return false
			}
			*dst = int(v)
		}
	}
	if a != (launchplan.AmneziaWG{}) {
		wg.Amnezia = &a
	}
	_, err = launchplan.Checked(wg, launchplan.Settings{LocalPort: 2080})
	return err == nil
}

// Validate the same core fields in a sing-box endpoint, an older outbound
// or a Clash proxy. Preserve the complete record in Entry.Raw.
func wireGuardRecord(raw string) bool {
	var root object
	if jsonv2.Unmarshal([]byte(raw), &root) != nil {
		return false
	}
	peer := root
	if p := root["peers"]; p != nil {
		var peers []object
		if jsonv2.Unmarshal(p, &peers) != nil || len(peers) != 1 {
			return false
		}
		peer = peers[0]
	}
	host := wgValue(peer, "server")
	if root["peers"] != nil && host == "" {
		host = wgValue(peer, "address")
	}
	port := wgValue(peer, "port", "server_port")
	f := wgFields{
		"endpoint":            net.JoinHostPort(host, port),
		"privatekey":          wgValue(root, "private_key", "private-key"),
		"publickey":           wgValue(peer, "public_key", "peer_public_key", "public-key"),
		"presharedkey":        wgValue(peer, "pre_shared_key", "preshared_key", "pre-shared-key"),
		"address":             wgValue(root, "address", "local_address", "ip"),
		"mtu":                 wgValue(root, "mtu"),
		"workers":             wgValue(root, "workers", "worker_count"),
		"reserved":            wgValue(peer, "reserved"),
		"persistentkeepalive": wgValue(peer, "persistent_keepalive_interval", "persistent-keepalive", "keepalive"),
	}
	if v6 := wgValue(root, "ipv6"); v6 != "" {
		if f["address"] == "" {
			f["address"] = v6
		} else {
			f["address"] += "," + v6
		}
	}
	awg := root
	for _, key := range []string{"amnezia_wg", "amnezia-wg-option", "awg", "amnezia"} {
		if v := root[key]; v != nil {
			awg = nil
			if jsonv2.Unmarshal(v, &awg) != nil {
				return false
			}
			break
		}
	}
	for _, k := range []string{"jc", "jmin", "jmax", "s1", "s2", "s3", "s4", "h1", "h2", "h3", "h4"} {
		f[k] = wgValue(awg, k)
	}
	return f.valid()
}

// Qt accepts listable address and reserved fields and numeric strings.
func wgValue(row object, keys ...string) string {
	for _, key := range keys {
		value := row[key]
		if len(value) == 0 {
			continue
		}
		if value[0] == '"' {
			var s string
			if jsonv2.Unmarshal(value, &s) == nil {
				return strings.TrimSpace(s)
			}
		}
		if value[0] == '[' && (key == "address" || key == "local_address" || key == "reserved") {
			var items []string
			if jsonv2.Unmarshal(value, &items) == nil {
				return strings.Join(items, ",")
			}
			if key == "reserved" {
				return strings.Trim(string(value), "[]")
			}
		}
		return string(value)
	}
	return ""
}
