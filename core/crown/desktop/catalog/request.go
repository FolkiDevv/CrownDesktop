package catalog

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"runtime"
	"strconv"
	"strings"

	"ThroneCore/crown/desktop/connection"
	"ThroneCore/crown/desktop/routing"
	"ThroneCore/crown/launchplan"
	services "ThroneCore/crown/routing"
)

var (
	ErrChanged     = errors.New("catalog: selection or profile changed since the last snapshot")
	ErrUnsupported = errors.New("catalog: the selected connection settings cannot be applied")
)

// ProxyRequest resolves the fixed server shown in the view against the
// owner's current validated copy. Never use a remembered profile, a managed
// selector's first member or a fallback to Auto in place of that server.
// The result contains credentials and is for the connection manager only.
func (v View) ProxyRequest(ctx context.Context, tx *sql.Tx, crown []byte) (connection.Request, error) {
	return v.ListenerRequest(ctx, tx, crown, false)
}

// ListenerRequest also permits the same validated local listener as the
// system proxy when the parent has supplied recovery for that mode.
// A caller without the system adapter must use ProxyRequest.
func (v View) ListenerRequest(ctx context.Context, tx *sql.Tx, crown []byte, allowSystem bool) (connection.Request, error) {
	return v.listenerRequest(ctx, tx, crown, allowSystem, nil, "")
}

// QtChoicePort checks a detached, fixed-server Qt edit. The original Qt
// client retains its DNS listener. Never expose a Go request for this edit.
func (v View) QtChoicePort(ctx context.Context, tx *sql.Tx, crown []byte) (uint16, error) {
	var port uint16
	_, err := v.validateListener(ctx, tx, crown, false, nil, "", &port)
	return port, err
}

func (v View) listenerRequest(ctx context.Context, tx *sql.Tx, crown []byte, allowSystem bool, plan *savedPlan, probe string) (connection.Request, error) {
	return v.validateListener(ctx, tx, crown, allowSystem, plan, probe, nil)
}

func (v View) validateListener(ctx context.Context, tx *sql.Tx, crown []byte, allowSystem bool, plan *savedPlan, probe string, qtChoice *uint16) (connection.Request, error) {
	var zero connection.Request
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	if tx == nil {
		return zero, ErrSnapshot
	}
	p, st, err := readPreferences(crown)
	if err != nil {
		return zero, err
	}
	if plan != nil && (p.Group > 0 || p.Smart > 0 || p.Whitelist > 0 || len(p.Own) > 0 || len(p.Services) > 0 || len(p.Profiles) > 0) {
		return zero, ErrUnsupported
	}
	selected := v.Selection
	if selected.Stored.Kind != routing.ChoiceServer || selected.Lost != "" || selected.Effective != selected.Stored {
		return zero, routing.ErrNoTarget
	}
	if st.Choice != selected.Stored.Encode() || st.Mode != v.State.Mode {
		return zero, ErrChanged
	}
	mode := connection.Mode(p.Method)
	qtAuto := qtChoice != nil && mode == connection.ModeProxyOnly && v.Mode == routing.ModeAuto && st.Mode == routing.ModeAuto
	if (mode != connection.ModeProxyOnly && (!allowSystem || mode != connection.ModeSystemProxy)) ||
		!qtAuto && (v.Mode != routing.ModeCustom || st.Mode != routing.ModeCustom) {
		return zero, ErrUnsupported
	}
	server, ok := v.Servers.Find(selected.Stored.Server)
	if !ok || server.Key == "" || server.ID <= 0 {
		return zero, routing.ErrNoTarget
	}

	// Resolve by stable ID, including current membership. Rebuilding the
	// whole catalog would parse every unrelated server again for each start.
	var gid, front, landing, route int64
	var kind string
	var raw []byte
	err = tx.QueryRowContext(ctx, `SELECT p.gid,p.type,p.outbound_json,
 g.front_proxy_id,g.landing_proxy_id,g.route_id
 FROM profiles p JOIN groups g ON g.id=p.gid
 JOIN groups_order tabs ON tabs.group_id=g.id
 WHERE p.id=? AND g.archive=0 AND typeof(p.type)='text'
 AND typeof(p.outbound_json)='text' AND json_type(g.profiles_json)='array'
 AND (SELECT count(*) FROM json_each(g.profiles_json)
      WHERE type='integer' AND value=p.id)=1`, server.ID).Scan(&gid, &kind, &raw, &front, &landing, &route)
	if errors.Is(err, sql.ErrNoRows) {
		return zero, ErrChanged
	}
	if err != nil {
		return zero, snapshotError(ctx)
	}
	canonical, known := launchplan.Canonical(kind)
	if !known || canonical != server.Type || gid != server.Group || p.Group > 0 && gid == int64(p.Group) {
		return zero, ErrChanged
	}
	if front >= 0 || landing >= 0 {
		return zero, ErrUnsupported
	}
	routes, err := readRoutes(ctx, tx, p, route)
	if err != nil {
		return zero, snapshotError(ctx)
	}
	if routes != v.Routes {
		return zero, ErrChanged
	}
	if routing.CurrentMode(routes, st.Mode) != v.Mode {
		return zero, ErrUnsupported
	}
	if qtAuto {
		if !qtAutoRoute(ctx, tx, crown, p, routes) {
			return zero, ErrUnsupported
		}
	} else if plan == nil {
		if err := plainRoute(ctx, tx, routes.Effective()); err != nil {
			return zero, err
		}
	}
	port, err := checkedPort(ctx, tx, plan != nil, qtChoice != nil)
	if err != nil {
		return zero, err
	}

	entry := qtEntry(raw)
	a := entry.Check()
	if !a.Available() || a.Type != server.Type || a.Key != server.Key {
		return zero, ErrChanged
	}
	config, err := entry.Plan(launchplan.Settings{LocalPort: port, Stats: true})
	if err != nil {
		return zero, ErrUnsupported
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	if plan != nil {
		config, err = plan.compose(config, probe)
		if err != nil {
			return zero, err
		}
	}
	req := connection.Request{ProfileID: server.ID, Interactive: true, Mode: mode,
		Listener: connection.Listener{Host: "127.0.0.1", Port: port}, Config: config}
	if err := req.Validate(); err != nil {
		return zero, ErrUnsupported
	}
	if qtChoice != nil {
		*qtChoice = port
		return zero, nil
	}
	return req, nil
}

// TrafficModes::select(Auto) installs Smart. Compare its entire ordered
// body with the rules Go composes on this OS. An ID or a stored template
// digest alone says nothing about edits in the classic interface.
func qtAutoRoute(ctx context.Context, tx *sql.Tx, crown []byte, p preferences, routes routing.RouteState) bool {
	id := int64(p.Smart)
	if id <= 1 || routes != (routing.RouteState{GlobalRoute: id, SmartRoute: id}) ||
		columns(ctx, tx, "route_profiles") != sortedNames(strings.Fields(profileColumns)) ||
		columns(ctx, tx, "route_rules") != sortedNames(strings.Fields(ruleColumns)) {
		return false
	}
	var fields map[string]jsontext.Value
	if json.Unmarshal(crown, &fields) != nil || p.Choice != routing.ParseChoice(p.Choice).Encode() ||
		string(fields["server_choice"]) != `"`+p.Choice+`"` {
		return false
	}
	for key := range fields {
		switch key {
		case "routing_services", "routing_smart_template", "managed_route_smart":
		default:
			if strings.HasPrefix(key, "routing_") || strings.HasPrefix(key, "managed_route_") ||
				strings.HasPrefix(key, "smart_route_") || key == "simple_routing" {
				return false
			}
		}
	}
	list := services.Bundled().ForOS(runtime.GOOS)
	if !qtServiceList(fields["routing_services"], list) || !qtAutoSettings(ctx, tx, id) {
		return false
	}
	budget := 256 << 10
	profiles, ok := savedRows(ctx, tx, "SELECT * FROM route_profiles ORDER BY id", 2, &budget)
	if !ok || len(profiles) != 2 || profiles[0]["id"] != int64(1) || profiles[1]["id"] != id {
		return false
	}
	for _, profile := range profiles {
		_, _, reason := compileSaved(profile, nil, savedDNS{})
		if reason != "" || profile["default_outbound_id"] != int64(-1) || profile["custom_dns"] != int64(0) ||
			profile["dns_json"] != "" || profile["remote_rules"] != "[]" || profile["name"] == "" {
			return false
		}
	}

	// The first two rules and the four local list names come from
	// res/crown/routes/Bypass_Russia, as in routePolicy.compose.
	want := []savedObject{
		{"action": "hijack-dns", "protocol": "dns"},
		{"action": "route", "ip_is_private": true, "outbound": "direct"},
	}
	base := routing.BaseRule{ComposedRule: routing.ComposedRule{Direction: services.Direct, Match: routing.MatchRuleSet,
		Values: []string{"geoip-ru", "geosite-ru", "geosite-category-ru", "geosite-ru-available-only-inside"}}}
	input := routing.ComposeInput{Mode: routing.ModeAuto, GOOS: runtime.GOOS, Services: list, Base: []routing.BaseRule{base}}
	for _, rule := range routing.Compose(input) {
		if rule.Match != routing.MatchRuleSet && rule.Match != routing.MatchProcessName {
			return false
		}
		values := rule.Values
		for _, set := range rule.RuleSets {
			name := set.ListName()
			if name == "" {
				name = set.URL()
			}
			values = append(values, name)
		}
		if len(values) == 0 {
			return false
		}
		out := "direct"
		if rule.Direction == services.VPN {
			out = "proxy"
		} else if rule.Direction != services.Direct {
			return false
		}
		want = append(want, savedObject{"action": "route", "outbound": out, string(rule.Match): values})
	}
	rows, ok := savedRows(ctx, tx, "SELECT * FROM route_rules ORDER BY rule_order", len(want), &budget)
	if !ok || len(rows) != len(want) {
		return false
	}
	for i, row := range rows {
		if !qtAutoRule(row, id, int64(i), want[i]) {
			return false
		}
		want[i]["name"], want[i]["type"] = row["name"], "custom"
	}
	// ManagedRoutes::Fingerprint includes localized display names. Bind
	// them to the template without assuming a particular UI language.
	raw, err := json.Marshal(savedObject{"name": profiles[1]["name"], "default": -1, "raw": false,
		"rawRoute": "", "rules": want, "dns": nil}, json.Deterministic(true))
	var digest string
	sum := sha256.Sum256(raw)
	return err == nil && json.Unmarshal(fields["routing_smart_template"], &digest) == nil && digest == hex.EncodeToString(sum[:])
}

// Match every RoutesRepo column, even disabled conditions and fields
// ignored by the current action. Qt writes empty lists and strings explicitly.
func qtAutoRule(row savedRow, id, order int64, rule savedObject) bool {
	name, ok := row["name"].(string)
	if !ok || name == "" {
		return false
	}
	expected := savedRow{"name": name, "route_profile_id": id, "rule_order": order, "action": rule["action"], "outbound_id": int64(-2)}
	if rule["outbound"] == "proxy" {
		expected["outbound_id"] = int64(-1)
	}
	if rule["ip_is_private"] == true {
		expected["ip_is_private"] = int64(1)
	}
	if rule["protocol"] != nil {
		expected["protocol"] = rule["protocol"]
	}
	for key, got := range row {
		want, set := expected[key]
		if !set {
			switch key {
			case "type", "source_ip_is_private", "ip_is_private", "invert", "no_drop", "sniff_override_dest", "tls_fragment", "tls_record_fragment", "disabled":
				want = int64(0)
			case "rule_set_json", "process_name_json":
				values, _ := rule[strings.TrimSuffix(key, "_json")].([]string)
				raw, err := json.Marshal(values)
				if err != nil {
					return false
				}
				want = string(raw)
			default:
				want = ""
				if strings.HasSuffix(key, "_json") {
					want = "[]"
				}
			}
		}
		if got != want {
			return false
		}
	}
	return true
}

// Compare the cache in Routing::ServiceListToJson format with the
// bundled RPC response for this OS. A version match alone is insufficient.
func qtServiceList(raw jsontext.Value, list services.List) bool {
	var groups, items []savedObject
	for _, g := range list.Groups {
		groups = append(groups, savedObject{"id": g.ID, "title": g.Title, "subtitle": g.Subtitle})
	}
	for _, s := range list.Services {
		var rules []savedObject
		for _, r := range s.Rules {
			sets := []savedObject{}
			for _, set := range r.RuleSets {
				sets = append(sets, savedObject{"listName": set.ListName(), "url": set.URL()})
			}
			item := savedObject{"ruleSets": sets, "processNames": r.Processes.For(runtime.GOOS)}
			if r.Fixed != "" {
				item["fixed"] = r.Fixed
			}
			rules = append(rules, item)
		}
		items = append(items, savedObject{"id": s.ID, "group": s.Group, "title": s.Title,
			"subtitle": s.Subtitle, "default": s.Default, "rules": rules})
	}
	want, err := json.Marshal(savedObject{"version": list.Version, "groups": groups, "services": items}, json.Deterministic(true))
	return err == nil && raw.Canonicalize() == nil && bytes.Equal(raw, want)
}

// checkedPort checks the local listeners and live switches separately.
// Do not accept another group's override, even one pointing to Smart.
func qtAutoSettings(ctx context.Context, tx *sql.Tx, id int64) bool {
	var overrides bool
	if tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM groups WHERE
 route_id IS NOT -1 OR front_proxy_id IS NOT -1 OR landing_proxy_id IS NOT -1 OR import_sub_route IS NOT 0)`).Scan(&overrides) != nil || overrides {
		return false
	}
	defaults := map[string]string{
		"current_route_id": strconv.FormatInt(id, 10), "remember_enable": "false",
		"route_auto_update": "-1440", "adblock_enable": "false", "ruleset_mirror": "1",
		"direct_dns_disable_ipv6": "false", "remote_dns_disable_ipv6": "false", "fakeip_disable_ipv6": "false",
		"dns_final_out": "remote", "dns_cache_capacity": "65536", "dns_disable_cache": "false",
		"dns_disable_expire": "false", "dns_persist_cache": "false", "dns_reverse_mapping": "false",
		"dns_optimistic": "false", "dns_use_hosts": "false", "dns_predefined_enable": "true",
		"dns_predefined_rules": `["127.0.0.1 localhost"]`, "dns_optimistic_timeout": "", "dns_query_timeout": "",
		"domain_strategy": "", "outbound_domain_strategy": "", "core_box_underlying_dns": "", "dns_object": "",
	}
	budget := 1 << 20
	rows, ok := savedRows(ctx, tx, "SELECT key,value FROM settings", 512, &budget)
	seen := map[string]bool{}
	for _, row := range rows {
		k, keyOK := row["key"].(string)
		v, valueOK := row["value"].(string)
		if !keyOK || !valueOK || seen[k] {
			return false
		}
		seen[k] = true
		if expected, known := defaults[k]; known {
			if v != expected {
				return false
			}
		} else if strings.HasPrefix(k, "dns_") || strings.HasPrefix(k, "route_") && k != "route_auto_update_last" ||
			k == "remote_dns_strategy" || k == "direct_dns_strategy" {
			return false
		}
	}
	return ok && seen["current_route_id"]
}

// Only the unmodified proxy final is representable by launchplan.Plan.
// An empty rule list alone does not rule out a different final or DNS.
func plainRoute(ctx context.Context, tx *sql.Tx, id int64) error {
	if id <= 0 {
		return ErrUnsupported
	}
	var allowed bool
	err := tx.QueryRowContext(ctx, `SELECT default_outbound_id=-1 AND is_raw=0 AND is_remote=0
 AND custom_dns=0 AND trim(endpoint_profile_ids) IN ('','[]')
 AND trim(inner_hop_endpoint_ids) IN ('','[]')
 AND NOT EXISTS(SELECT 1 FROM route_rules WHERE route_profile_id=r.id AND disabled=0)
 FROM route_profiles r WHERE r.id=?`, id).Scan(&allowed)
	if err != nil {
		return snapshotError(ctx)
	}
	if !allowed {
		return ErrUnsupported
	}
	return nil
}

// The locally generated plan uses the system resolver for the server,
// a fixed unauthenticated loopback listener and no other inbounds. These
// checks supplement storage preflight for the server actually selected.
func proxyPort(ctx context.Context, tx *sql.Tx) (uint16, error) {
	return checkedPort(ctx, tx, false, false)
}

func checkedPort(ctx context.Context, tx *sql.Tx, saved, qtChoice bool) (uint16, error) {
	// SQLite allows a BLOB or NULL even in a TEXT PRIMARY KEY. Include
	// malformed keys explicitly so a text lookup cannot bypass a restriction.
	rows, err := tx.QueryContext(ctx, `SELECT key,value FROM settings WHERE typeof(key)<>'text' OR key IN (
 'inbound_socks_port','inbound_address','inbound_auth','random_inbound_port','disable_mixed_inbound',
 'kill_switch','tun_mode_enabled','system_proxy_enabled','remote_api_enable','core_box_clash_api',
 'core_dns_in_port','core_dns_in_lan','use_dns_object','direct_dns','remote_dns','enable_dns_routing',
 'custom_inbound','custom_route','exit_through','enable_warp','enable_ntp','fakedns')`)
	if err != nil {
		return 0, snapshotError(ctx)
	}
	defer rows.Close()
	port := uint16(2080)
	var legacyWarp, exitSet, qtDNS, localDNS bool
	for rows.Next() {
		var k, v any
		if rows.Scan(&k, &v) != nil {
			return 0, snapshotError(ctx)
		}
		key, keyOK := k.(string)
		value, valueOK := v.(string)
		if !keyOK || !valueOK {
			return 0, ErrSnapshot
		}
		// The complete saved DNS decoder has already validated these fields.
		if saved && (key == "remote_dns" || key == "direct_dns" || key == "enable_dns_routing") {
			continue
		}
		// SettingsValues persists this pair for the default loopback DNS
		// service. Require the exact spelling even for a selection-only edit.
		if qtChoice && key == "core_dns_in_port" && value == "5533" {
			qtDNS = true
			continue
		}
		if key == "core_dns_in_lan" {
			localDNS = value == "false"
		}
		value = strings.TrimSpace(value)
		switch key {
		case "inbound_socks_port":
			n, err := strconv.ParseUint(value, 10, 16)
			if err != nil || n == 0 {
				return 0, ErrSettings
			}
			port = uint16(n)
		case "inbound_address":
			if value != "127.0.0.1" {
				return 0, ErrUnsupported
			}
		case "direct_dns":
			if value != "localhost" {
				return 0, ErrUnsupported
			}
		case "remote_dns":
			if value != "https://8.8.8.8/dns-query" {
				return 0, ErrUnsupported
			}
		case "enable_dns_routing":
			if value != "1" && value != "true" {
				return 0, ErrUnsupported
			}
		case "core_box_clash_api", "core_dns_in_port":
			n, err := strconv.ParseInt(value, 10, 32)
			if err != nil || n > 0 {
				return 0, ErrUnsupported
			}
		case "custom_inbound", "custom_route":
			if value == "" {
				continue
			}
			var obj map[string][]any
			field := "inbounds"
			if key == "custom_route" {
				field = "rules"
			}
			if json.Unmarshal([]byte(value), &obj) != nil || obj == nil {
				return 0, ErrUnsupported
			}
			for k, v := range obj {
				if k != field || v == nil || len(v) > 0 {
					return 0, ErrUnsupported
				}
			}
		case "exit_through":
			exitSet = true
			if value != "server" {
				return 0, ErrUnsupported
			}
		case "enable_warp":
			switch value {
			case "1", "true":
				legacyWarp = true
			case "0", "false", "":
			default:
				return 0, ErrUnsupported
			}
		default:
			if value != "0" && value != "false" && value != "" {
				return 0, ErrUnsupported
			}
		}
	}
	if rows.Err() != nil {
		return 0, snapshotError(ctx)
	}
	if qtDNS && (!localDNS || port == 5533) {
		return 0, ErrUnsupported
	}
	if legacyWarp && !exitSet {
		return 0, ErrUnsupported
	}
	return port, nil
}
