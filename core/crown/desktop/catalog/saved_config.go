package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"maps"
	"net/netip"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"ThroneCore/crown/desktop/connection"
)

type savedObject map[string]any
type savedPlan struct{ route, dns savedObject }

type savedDNS struct {
	Remote  string `json:"remote_dns"`
	Remote4 bool   `json:"remote_dns_disable_ipv6"`
	Direct  string `json:"direct_dns"`
	Direct4 bool   `json:"direct_dns_disable_ipv6"`
	Final   string `json:"dns_final_out"`
	Routing bool   `json:"enable_dns_routing"`
	Fake    bool   `json:"fake_dns"`
	Fake4   bool   `json:"fakeip_disable_ipv6"`
}

func (d savedDNS) valid() bool {
	if d.Fake || d.Fake4 || d.Final != "direct" && d.Final != "remote" {
		return false
	}
	switch d.Direct {
	case "localhost", "8.8.8.8", "1.1.1.1", "9.9.9.9":
	default:
		return false
	}
	switch d.Remote {
	case "https://8.8.8.8/dns-query", "https://1.1.1.1/dns-query", "https://9.9.9.9/dns-query":
		return true
	}
	return false
}

func routeDNS(raw string) (savedDNS, string) {
	var d savedDNS
	var fields map[string]any
	if jsonv2.Unmarshal([]byte(raw), &fields) != nil || len(fields) != 8 {
		return d, "incomplete"
	}
	for _, v := range fields {
		if v == nil {
			return d, "incomplete"
		}
	}
	if jsonv2.Unmarshal([]byte(raw), &d, jsonv2.RejectUnknownMembers(true)) != nil || !d.valid() {
		return d, "unsafe"
	}
	return d, ""
}

func (d savedDNS) config(sites map[string]savedObject) savedObject {
	direct := savedObject{"tag": "dns-direct", "type": "local", "domain_resolver": "dns-local"}
	if d.Direct != "localhost" {
		direct["type"], direct["server"] = "udp", d.Direct
	}
	remote := savedObject{"type": "https", "tag": "dns-remote", "domain_resolver": "dns-local", "detour": "proxy",
		"server": strings.TrimSuffix(strings.TrimPrefix(d.Remote, "https://"), "/dns-query"), "path": "/dns-query"}
	rules := []savedObject{
		{"domain": "localhost", "action": "predefined", "query_type": "A", "rcode": "NOERROR", "answer": []string{"*. IN A 127.0.0.1"}},
		{"domain": "localhost", "action": "predefined", "query_type": "AAAA", "rcode": "NXDOMAIN"},
	}
	add := func(selector savedObject, role string) {
		if role == "direct" && d.Direct4 || role == "remote" && d.Remote4 {
			guard := maps.Clone(selector)
			guard["action"], guard["query_type"] = "predefined", []string{"AAAA"}
			rules = append(rules, guard)
		}
		selector["action"], selector["server"] = "route", "dns-"+role
		rules = append(rules, selector)
	}
	if d.Routing && len(sites["direct"]) > 0 {
		add(sites["direct"], "direct")
	}
	if d.Routing && d.Final == "direct" && len(sites["proxy"]) > 0 {
		add(sites["proxy"], "remote")
	}
	add(savedObject{}, d.Final)
	return savedObject{"servers": []savedObject{remote, direct, {"type": "local", "tag": "dns-local"}}, "rules": rules, "cache_capacity": 65536}
}

func binaryFlag(v any) bool { return v == int64(0) || v == int64(1) }

func compileSaved(p savedRow, rows []savedRow, global savedDNS) (SavedItem, *savedPlan, string) {
	item := SavedItem{DNS: p["custom_dns"] == int64(1), Rules: []SavedRule{}}
	if p["is_raw"] != int64(0) || p["raw_route"] != "" || p["prevent_modifications"] != int64(0) || p["is_remote"] != int64(0) ||
		p["remote_url"] != "" || p["auto_update"] != int64(0) || p["remote_last_update"] != int64(0) || p["source_gid"] != int64(-1) ||
		p["remote_rules"] != nil && p["remote_rules"] != "[]" || p["endpoint_profile_ids"] != "[]" || p["inner_hop_endpoint_ids"] != "[]" ||
		!binaryFlag(p["custom_dns"]) {
		return item, nil, "unsupported"
	}
	if _, ok := p["name"].(string); !ok {
		return item, nil, "unsafe"
	}
	for _, key := range []string{"display_order", "created_at", "updated_at"} {
		if _, ok := p[key].(int64); !ok {
			return item, nil, "unsafe"
		}
	}
	final, ok := p["default_outbound_id"].(int64)
	if !ok || final > -1 || final < -3 {
		return item, nil, "unsupported"
	}
	item.Final = []string{"", "proxy", "direct", "block"}[-final]
	d := global
	if item.DNS || p["dns_json"] != "" {
		raw, _ := p["dns_json"].(string)
		own, reason := routeDNS(raw)
		if reason != "" {
			return item, nil, reason
		}
		if item.DNS {
			d = own
		}
	}
	resolver := savedObject{"server": "dns-direct"}
	if d.Direct4 {
		resolver["strategy"] = "ipv4_only"
	}
	sites := map[string]savedObject{"direct": {}, "proxy": {}}
	rules := []savedObject{{"action": "sniff"}, {"action": "hijack-dns", "protocol": "dns"}}
	for _, row := range rows {
		info, rule, reason := savedRule(row)
		if reason != "" {
			return item, nil, reason
		}
		item.Rules = append(item.Rules, info)
		if info.Disabled {
			continue
		}
		rules = append(rules, rule)
		// Qt never derives DNS destinations from an app or inverted rule.
		if info.Invert || info.Action == "block" || rule["process_name"] != nil || rule["process_path"] != nil {
			continue
		}
		for k, value := range rule {
			if strings.HasPrefix(k, "domain") {
				values, _ := sites[info.Action][k].([]string)
				sites[info.Action][k] = append(values, value.([]string)...)
			}
		}
	}
	target := item.Final
	if target == "block" {
		rules = append(rules, savedObject{"action": "reject"})
		target = "direct"
	}
	route := savedObject{"final": target, "rules": rules, "find_process": true, "default_domain_resolver": resolver}
	return item, &savedPlan{route, d.config(sites)}, ""
}

func savedRule(row savedRow) (SavedRule, savedObject, string) {
	r := SavedRule{Disabled: row["disabled"] == int64(1), Invert: row["invert"] == int64(1)}
	kind, ok := row["type"].(int64)
	if !ok || kind < 0 || kind > 9 || !binaryFlag(row["disabled"]) || !binaryFlag(row["invert"]) || !binaryFlag(row["no_drop"]) {
		return r, nil, "unsupported"
	}
	out := savedObject{}
	for k, v := range row {
		switch k {
		case "route_profile_id", "rule_order", "type", "disabled", "invert", "outbound_id", "action", "no_drop", "reject_method":
		case "name":
			if _, ok := v.(string); !ok {
				return r, nil, "unsafe"
			}
		case "source_ip_is_private", "ip_is_private", "tls_fragment", "tls_record_fragment", "sniff_override_dest":
			if v != int64(0) {
				return r, nil, "unsupported"
			}
		default:
			if v == nil {
				continue
			}
			raw, ok := v.(string)
			if !ok {
				return r, nil, "unsafe"
			}
			if !strings.HasSuffix(k, "_json") {
				if raw != "" {
					return r, nil, "unsupported"
				}
				continue
			}
			var values []string
			if jsonv2.Unmarshal([]byte(raw), &values) != nil || values == nil || len(values) > 256 {
				return r, nil, "unsafe"
			}
			if len(values) == 0 {
				continue
			}
			key := strings.TrimSuffix(k, "_json")
			for _, s := range values {
				if !savedMatch(key, s) {
					return r, nil, "unsupported"
				}
			}
			if kind > 0 {
				family := (kind - 1) / 3
				if family == 0 && !strings.HasPrefix(key, "domain") && key != "ip_cidr" ||
					family == 1 && key != "process_name" || family == 2 && key != "process_path" {
					return r, nil, "unsafe"
				}
			}
			if key == "port" || key == "source_port" {
				ports := make([]int, len(values))
				for i, value := range values {
					ports[i], _ = strconv.Atoi(value)
				}
				out[key] = ports
			} else {
				out[key] = values
			}
			r.Kind = key
		}
	}
	if len(out) == 0 {
		return r, nil, "incomplete"
	}
	if len(out) > 1 {
		r.Kind = "combined"
	}
	if r.Invert {
		out["invert"] = true
	}
	id := row["outbound_id"]
	switch {
	case row["action"] == "route" && (id == int64(-1) || id == int64(-2)):
		if row["no_drop"] != int64(0) || row["reject_method"] != nil && row["reject_method"] != "" {
			return r, nil, "unsafe"
		}
		r.Action = "proxy"
		if id == int64(-2) {
			r.Action = "direct"
		}
		out["action"], out["outbound"] = "route", r.Action
	case row["action"] == "route" && id == int64(-3) || row["action"] == "reject" && (id == int64(-2) || id == int64(-3)):
		r.Action, out["action"] = "block", "reject"
		switch method := row["reject_method"]; method {
		case nil, "":
		case "default", "drop", "reply":
			out["method"] = method
		default:
			return r, nil, "unsafe"
		}
		if row["no_drop"] == int64(1) {
			if out["method"] == "drop" {
				return r, nil, "unsafe"
			}
			out["no_drop"] = true
		}
	default:
		return r, nil, "unsupported"
	}
	if kind != 0 && []string{"proxy", "direct", "block"}[(kind-1)%3] != r.Action {
		return r, nil, "unsafe"
	}
	return r, out, ""
}

func savedMatch(key, s string) bool {
	if s == "" || len(s) > 1024 || strings.TrimSpace(s) != s || strings.IndexFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) >= 0 {
		return false
	}
	switch key {
	case "domain":
		return domain(s)
	case "domain_suffix":
		return domain(strings.TrimPrefix(s, "."))
	case "domain_keyword":
		return !strings.ContainsAny(s, " /:@")
	case "domain_regex":
		_, err := regexp.Compile(s)
		return err == nil
	case "ip_cidr", "source_ip_cidr":
		if ip, err := netip.ParseAddr(s); err == nil {
			return ip.Zone() == ""
		}
		p, err := netip.ParsePrefix(s)
		return err == nil && p == p.Masked()
	case "process_name":
		return !strings.ContainsAny(s, `/\`) && s != "." && s != ".."
	case "process_path":
		return program(s) && filepath.IsAbs(s) && filepath.Clean(s) == s
	case "port", "source_port":
		n, err := strconv.ParseUint(s, 10, 16)
		return err == nil && n > 0 && strconv.FormatUint(n, 10) == s
	}
	return false
}

// Request always rebuilds from the current transaction. A retained UI
// summary or compiled plan can never be used to authorize another server.
func (s *SavedRoutes) Request(ctx context.Context, tx *sql.Tx, v View, prefs []byte, system bool, probe string) (connection.Request, error) {
	if s == nil || s.Reason != "" || tx == nil || !domain(probe) {
		return connection.Request{}, ErrUnsupported
	}
	current := ReadSavedRoutes(ctx, tx, v)
	if current == nil || current.plan == nil || current.Digest != s.Digest {
		return connection.Request{}, ErrChanged
	}
	return v.listenerRequest(ctx, tx, prefs, system, current.plan, probe)
}

func (plan *savedPlan) compose(raw []byte, probe string) ([]byte, error) {
	var top map[string]json.RawMessage
	var out []json.RawMessage
	if jsonv2.Unmarshal(raw, &top) != nil || top["endpoints"] != nil || jsonv2.Unmarshal(top["outbounds"], &out) != nil || len(out) != 1 ||
		string(top["route"]) != `{"final":"proxy","default_domain_resolver":{"server":"dns-local"}}` ||
		string(top["dns"]) != `{"servers":[{"type":"local","tag":"dns-local"}],"final":"dns-local"}` {
		return nil, ErrUnsupported
	}
	var tag struct {
		Tag string `json:"tag"`
	}
	if jsonv2.Unmarshal(out[0], &tag) != nil || tag.Tag != "proxy" {
		return nil, ErrUnsupported
	}
	// The existing connection check must always travel through the proxy.
	pin := savedObject{"domain": []string{probe}, "port": 443, "action": "route", "outbound": "proxy"}
	plan.route["rules"] = append([]savedObject{pin}, plan.route["rules"].([]savedObject)...)
	top["route"], _ = json.Marshal(plan.route)
	top["dns"], _ = json.Marshal(plan.dns)
	top["outbounds"], _ = json.Marshal(append(out, json.RawMessage(`{"type":"direct","tag":"direct"}`)))
	b, err := json.Marshal(top)
	if err != nil || len(b) > (4<<20)-64 {
		return nil, ErrUnsupported
	}
	return b, nil
}
