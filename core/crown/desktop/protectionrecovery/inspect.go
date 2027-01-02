package protectionrecovery

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

const tunName = "throne-tun"
const (
	ipTool  = "/usr/sbin/ip"
	nftTool = "/usr/sbin/nft"
	dnsTool = "/usr/bin/resolvectl"
)

type object = map[string]any
type readTool func(string, ...string) ([]byte, error)

func decode(data []byte, out any) bool {
	if !jsontext.Value(data).IsValid() {
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	return dec.Decode(out) == nil
}

func fingerprint(v any) digest {
	b, err := json.Marshal(v)
	if err != nil {
		return digest{}
	}
	return hash(b)
}

func numeric(v any) string {
	switch n := v.(type) {
	case json.Number:
		return n.String()
	case string:
		return n
	}
	return ""
}

// Collect hashes of everything outside our scope too. A changed baseline is
// a restore conflict, never instructions to write somebody else's settings.
func inspectTools(read readTool, p Plan, guardPID int, rules [8]digest, otherRules digest) (snapshot, error) {
	s := snapshot{Rules: rules}
	foreign := []any{otherRules}
	b, err := read(ipTool, "-j", "-d", "addr", "show")
	var links []object
	if err != nil || !decode(b, &links) || len(links) == 0 {
		return s, errUnsafe
	}
	for _, l := range links {
		name, ok := l["ifname"].(string)
		if !ok || name == "" {
			return s, errUnsafe
		}
		addresses, ok := l["addr_info"].([]any)
		if !ok {
			return s, errUnsafe
		}
		var addrs []string
		for _, a := range addresses {
			row, ok := a.(object)
			if !ok || numeric(row["prefixlen"]) == "" || numeric(row["local"]) == "" {
				return s, errUnsafe
			}
			// Expiry counts are not configuration.
			delete(row, "preferred_life_time")
			delete(row, "valid_life_time")
			addr := numeric(row["local"])
			if name != tunName && (strings.HasPrefix(addr, "172.19.0.") || strings.HasPrefix(addr, "fdfe:dcba:9876::")) {
				return s, errUnsafe
			}
			if row["scope"] != "link" {
				addrs = append(addrs, addr+"/"+numeric(row["prefixlen"]))
			}
		}
		if name != tunName {
			foreign = append(foreign, l)
			continue
		}
		index, err := strconv.Atoi(numeric(l["ifindex"]))
		info, _ := l["linkinfo"].(object)
		flags, _ := l["flags"].([]any)
		want := []string{"172.19.0.1/24"}
		if p.IPv6 {
			want = append(want, "fdfe:dcba:9876::1/96")
		}
		slices.Sort(addrs)
		if err != nil || index <= 0 || s.Link != 0 || info["info_kind"] != "tun" || !slices.Contains(flags, any("UP")) ||
			numeric(l["mtu"]) != strconv.Itoa(int(p.MTU)) || !slices.Equal(addrs, want) {
			return s, errUnsafe
		}
		s.Link = index
	}
	var tunRoutes []any
	for _, family := range []string{"-4", "-6"} {
		data, err := read(ipTool, "-j", "-N", family, "route", "show", "table", "all")
		var routes []object
		if err != nil || !decode(data, &routes) || routes == nil {
			return s, errUnsafe
		}
		for _, row := range routes {
			if row == nil || row["dst"] == nil {
				return s, errUnsafe
			}
			if row["dev"] == tunName {
				if s.Link == 0 {
					return s, errUnsafe
				}
				tunRoutes = append(tunRoutes, []any{family, row})
			} else {
				if numeric(row["table"]) == "2022" {
					return s, errUnsafe
				}
				foreign = append(foreign, []any{family, row})
			}
		}
	}
	if len(tunRoutes) > 0 {
		s.Routes = fingerprint(tunRoutes)
	}
	for _, key := range []string{"dns", "domain", "default-route"} {
		data, err := read(dnsTool, key)
		if err != nil || len(data) == 0 {
			return s, errUnsafe
		}
		found := false
		for line := range strings.Lines(string(data)) {
			if !strings.Contains(line, "("+tunName+")") {
				foreign = append(foreign, line)
				continue
			}
			prefix := fmt.Sprintf("Link %d (%s):", s.Link, tunName)
			if s.Link == 0 || found || !strings.HasPrefix(line, prefix) {
				return s, errUnsafe
			}
			found = true
			value := strings.TrimSpace(strings.TrimPrefix(line, prefix))
			expected := map[string]string{"dns": "172.19.0.2", "domain": "~.", "default-route": "yes"}[key]
			if p.IPv6 && key == "dns" {
				expected += " fdfe:dcba:9876::2"
			}
			if value != expected {
				return s, errUnsafe
			}
		}
		if found != (s.Link != 0) {
			return s, errUnsafe
		}
	}
	s.DNS = s.Link != 0
	nft, err := read(nftTool, "-j", "-a", "-n", "-s", "list", "ruleset")
	if err != nil {
		return s, errUnsafe
	}
	external, err := firewall(nft, guardPID, &s)
	if err != nil {
		return s, errUnsafe
	}
	s.Foreign = fingerprint(append(foreign, external))
	return s, nil
}

func firewall(data []byte, guardPID int, s *snapshot) (digest, error) {
	var doc struct {
		Entries []object `json:"nftables"`
	}
	if !decode(data, &doc) || doc.Entries == nil {
		return digest{}, errUnsafe
	}
	var external []object
	expected := "throne-guard-" + strconv.Itoa(guardPID)
	var exact, shape [2][]object
	for _, entry := range doc.Entries {
		if len(entry) != 1 {
			return digest{}, errUnsafe
		}
		for kind, v := range entry {
			row, ok := v.(object)
			if !ok {
				return digest{}, errUnsafe
			}
			if kind == "metainfo" {
				continue
			}
			name, _ := row["table"].(string)
			if kind == "table" {
				name, _ = row["name"].(string)
			}
			if name == "" || row["family"] == nil {
				return digest{}, errUnsafe
			}
			index := 0
			switch {
			case name == "sing-box":
			case guardPID > 1 && name == expected:
				index = 1
			case strings.HasPrefix(name, "throne-guard-") || strings.HasPrefix(name, "sing-box") || name == "fw4" || name == "docker-bridges":
				return digest{}, errUnsafe
			default:
				external = append(external, entry)
				continue
			}
			if row["family"] != "inet" {
				return digest{}, errUnsafe
			}
			dst := &s.Redirect
			if index == 1 {
				dst = &s.Guard
			}
			if kind == "table" {
				h, err := strconv.ParseUint(numeric(row["handle"]), 10, 64)
				if err != nil || h == 0 || dst.Handle != 0 {
					return digest{}, errUnsafe
				}
				dst.Handle = h
			}
			if dst.Handle == 0 {
				return digest{}, errUnsafe
			}
			exact[index] = append(exact[index], entry)
			normalized := object{}
			for k, v := range row {
				if k == "handle" {
					continue
				}
				if index == 1 && (k == "table" || kind == "table" && k == "name") {
					v = "throne-guard"
				}
				normalized[k] = v
			}
			shape[index] = append(shape[index], object{kind: normalized})
		}
	}
	for i, dst := range []*table{&s.Redirect, &s.Guard} {
		if dst.Handle == 0 {
			continue
		}
		if len(exact[i]) < 3 {
			return digest{}, errUnsafe
		}
		dst.Exact = fingerprint(exact[i])
		if i == 0 {
			ports, err := redirectPorts(shape[i])
			if err != nil {
				return digest{}, errUnsafe
			}
			dst.Ports = ports
		}
		dst.Shape = fingerprint(shape[i])
	}
	return fingerprint(external), nil
}

// sing-tun allocates redirect listener ports at start. The qualified shape
// includes their relationships, while the journal keeps the exact values.
// Only port operands are normalised, never marks, verdicts or arbitrary data.
func redirectPorts(rows []object) ([2]uint16, error) {
	var ports [2]uint16
	var expressions []object
	for _, row := range rows {
		rule, _ := row["rule"].(object)
		exprs, _ := rule["expr"].([]any)
		for _, raw := range exprs {
			expr, _ := raw.(object)
			expressions = append(expressions, expr)
			redir, ok := expr["redirect"].(object)
			if !ok {
				continue
			}
			n, err := strconv.ParseUint(numeric(redir["port"]), 10, 16)
			if err != nil || n < 1024 {
				return ports, errUnsafe
			}
			port := uint16(n)
			if ports[0] == 0 {
				ports[0] = port
			} else if port != ports[0] {
				if ports[1] != 0 && ports[1] != port {
					return ports, errUnsafe
				}
				ports[1] = port
			}
		}
	}
	if ports[0] == 0 {
		return ports, errUnsafe
	}
	for _, expr := range expressions {
		target, key := expr["redirect"], "port"
		if m, ok := expr["match"].(object); ok {
			left, _ := m["left"].(object)
			payload, _ := left["payload"].(object)
			if payload["field"] != "dport" {
				continue
			}
			target, key = m, "right"
		}
		if field, ok := target.(object); ok {
			for i, port := range ports {
				if port != 0 && numeric(field[key]) == strconv.Itoa(int(port)) {
					field[key] = "listener-" + strconv.Itoa(i)
				}
			}
		}
	}
	return ports, nil
}
