package catalog

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"ThroneCore/crown/desktop/routing"
)

// SavedRoutes belongs to one private snapshot. Only the summaries can cross
// the UI boundary, after the owner has replaced IDs with opaque keys.
type SavedRoutes struct {
	Reason          string
	Items           []SavedItem
	Digest, Content [32]byte
	plan            *savedPlan
}
type SavedItem struct {
	ID                 int64
	Group, Active, DNS bool
	Final              string
	Rules              []SavedRule
}
type SavedRule struct {
	Kind     string `json:"kind"`
	Action   string `json:"action"`
	Disabled bool   `json:"disabled"`
	Invert   bool   `json:"invert,omitempty"`
}

const profileColumns = `id name default_outbound_id is_raw raw_route prevent_modifications is_remote remote_url
auto_update remote_last_update endpoint_profile_ids inner_hop_endpoint_ids dns_json custom_dns source_gid
remote_rules display_order created_at updated_at`
const ruleColumns = `route_profile_id rule_order name type ip_version network protocol inbound_json
domain_json domain_suffix_json domain_keyword_json domain_regex_json source_ip_cidr_json source_ip_is_private
ip_cidr_json ip_is_private source_port_json source_port_range_json port_json port_range_json process_name_json
process_path_json process_path_regex_json rule_set_json invert outbound_id action reject_method no_drop
override_address override_port sniffers_json sniff_override_dest strategy wifi_ssid_json wifi_bssid_json
tls_spoof tls_spoof_method package_name_json tls_fragment tls_fragment_fallback_delay tls_record_fragment disabled`

type savedRow map[string]any

func columns(ctx context.Context, tx *sql.Tx, table string) string {
	rows, err := tx.QueryContext(ctx, "SELECT * FROM "+table+" LIMIT 0")
	if err != nil {
		return ""
	}
	defer rows.Close()
	names, err := rows.Columns()
	if err != nil {
		return ""
	}
	return sortedNames(names)
}

func sortedNames(names []string) string {
	slices.Sort(names)
	return strings.Join(names, "\x00")
}

// Queries are constants. Reject unrecognised columns, storage classes and
// over-budget snapshots rather than silently losing a condition or a row.
func savedRows(ctx context.Context, tx *sql.Tx, query string, limit int, budget *int) ([]savedRow, bool) {
	rows, err := tx.QueryContext(ctx, query)
	if err != nil {
		return nil, false
	}
	defer rows.Close()
	names, err := rows.Columns()
	if err != nil {
		return nil, false
	}
	values := make([]any, len(names))
	dest := make([]any, len(names))
	for i := range dest {
		dest[i] = &values[i]
	}
	var result []savedRow
	for rows.Next() {
		if len(result) >= limit || rows.Scan(dest...) != nil {
			return nil, false
		}
		row := savedRow{}
		for i, key := range names {
			switch val := values[i].(type) {
			case nil, int64:
			case string:
				*budget -= len(val)
				if *budget < 0 || !utf8.ValidString(val) || strings.ContainsRune(val, 0) {
					return nil, false
				}
			default:
				return nil, false
			}
			row[key] = values[i]
		}
		result = append(result, row)
	}
	return result, rows.Err() == nil
}

func refused(reason string) *SavedRoutes { return &SavedRoutes{Reason: reason} }

// ReadSavedRoutes reads the existing private owner's tables only. A nil
// result identifies exactly the old flags-only layout, never a rule body.
func ReadSavedRoutes(ctx context.Context, tx *sql.Tx, v View) *SavedRoutes {
	pc, rc := columns(ctx, tx, "route_profiles"), columns(ctx, tx, "route_rules")
	if pc == sortedNames(strings.Fields("id default_outbound_id is_raw is_remote custom_dns endpoint_profile_ids inner_hop_endpoint_ids")) &&
		rc == sortedNames(strings.Fields("route_profile_id disabled")) {
		return nil
	}
	if pc != sortedNames(strings.Fields(profileColumns)) || rc != sortedNames(strings.Fields(ruleColumns)) {
		return refused("incomplete")
	}
	if v.Selection.Effective.Kind != routing.ChoiceServer || v.Selection.Lost != "" || v.Routes.GlobalRoute <= 0 ||
		v.Routes.SmartRoute != 0 || v.Routes.WhitelistRoute != 0 || v.State.Mode != routing.ModeCustom || v.Mode != routing.ModeCustom ||
		len(v.State.Choices) != 0 || len(v.State.Own) != 0 {
		return refused("unsupported")
	}
	server, ok := v.Servers.Find(v.Selection.Effective.Server)
	if !ok {
		return refused("changed")
	}
	budget := 256 << 10
	profiles, ok := savedRows(ctx, tx, "SELECT * FROM route_profiles ORDER BY display_order,id", 8, &budget)
	if !ok {
		return refused("unsupported")
	}
	rules, ok := savedRows(ctx, tx, "SELECT * FROM route_rules ORDER BY route_profile_id,rule_order", 40, &budget)
	if !ok {
		return refused("unsupported")
	}
	settings, ok := savedRows(ctx, tx, "SELECT key,value FROM settings ORDER BY key", 64, &budget)
	if !ok {
		return refused("unsupported")
	}
	groups, ok := savedRows(ctx, tx, "SELECT id,route_id FROM groups WHERE route_id<>-1 OR route_id IS NULL ORDER BY id", 4096, &budget)
	if !ok {
		return refused("unsupported")
	}
	bound := map[int64]bool{}
	var groupRoute int64
	for _, g := range groups {
		id, ok := g["id"].(int64)
		rid, valid := g["route_id"].(int64)
		if !ok || !valid || id <= 0 || rid <= 0 {
			return refused("unsafe")
		}
		bound[rid] = true
		if id == server.Group {
			groupRoute = rid
		}
	}
	if groupRoute != v.Routes.GroupRoute.ID {
		return refused("changed")
	}
	global, ok := globalDNS(settings, v.Routes.GlobalRoute)
	if !ok {
		return refused("unsupported")
	}
	for _, setting := range settings {
		if setting["key"] == "current_route_id" {
			setting["value"] = ""
		}
	}
	raw, err := json.Marshal([]any{server.Group, server.ID, profiles, rules, settings, groups})
	if err != nil {
		return refused("unsafe")
	}
	saved := &SavedRoutes{Content: sha256.Sum256(raw)}
	saved.Digest = sha256.Sum256(strconv.AppendInt(raw, v.Routes.GlobalRoute, 10))
	byID := map[int64][]savedRow{}
	for _, rule := range rules {
		id, ok := rule["route_profile_id"].(int64)
		if !ok || id <= 0 || rule["rule_order"] != int64(len(byID[id])) {
			return refused("incomplete")
		}
		byID[id] = append(byID[id], rule)
	}
	seen := map[int64]bool{}
	for _, row := range profiles {
		id, ok := row["id"].(int64)
		if !ok || id <= 0 || id > 1<<31-1 || seen[id] {
			return refused("unsafe")
		}
		seen[id] = true
		item, plan, reason := compileSaved(row, byID[id], global)
		if reason != "" {
			return refused(reason)
		}
		item.ID, item.Active, item.Group = id, id == v.Routes.Effective(), bound[id]
		if item.Active {
			saved.plan = plan
		}
		saved.Items = append(saved.Items, item)
		delete(byID, id)
	}
	for id := range bound {
		if !seen[id] {
			return refused("incomplete")
		}
	}
	if saved.plan == nil || len(byID) != 0 || !seen[v.Routes.GlobalRoute] {
		return refused("incomplete")
	}
	return saved
}

func globalDNS(rows []savedRow, global int64) (savedDNS, bool) {
	d := savedDNS{Direct: "localhost", Remote: "https://8.8.8.8/dns-query", Final: "remote", Routing: true}
	seen := map[string]bool{}
	for _, r := range rows {
		k, kOK := r["key"].(string)
		v, vOK := r["value"].(string)
		if !kOK || !vOK || seen[k] {
			return d, false
		}
		seen[k] = true
		switch k {
		case "current_route_id":
			if v != strconv.FormatInt(global, 10) {
				return d, false
			}
		case "inbound_address", "inbound_socks_port": // checked again by proxyPort
		case "direct_dns":
			d.Direct = v
		case "remote_dns":
			d.Remote = v
		case "dns_final_out":
			d.Final = v
		case "direct_dns_disable_ipv6", "remote_dns_disable_ipv6", "enable_dns_routing":
			if v != "0" && v != "1" && v != "true" && v != "false" {
				return d, false
			}
			flag := v == "true" || v == "1"
			switch k {
			case "direct_dns_disable_ipv6":
				d.Direct4 = flag
			case "remote_dns_disable_ipv6":
				d.Remote4 = flag
			default:
				d.Routing = flag
			}
		case "fakedns", "fakeip_disable_ipv6", "use_dns_object", "dns_disable_cache", "adblock_enable":
			if v != "0" && v != "false" {
				return d, false
			}
		default:
			if !savedQtMetadata(k, v) {
				return d, false
			}
		}
	}
	return d, seen["current_route_id"] && d.valid()
}

// These Qt values stay in the snapshot digest. They never select a server,
// enable startup or subscriptions, or grant access to a system adapter.
func savedQtMetadata(key, value string) bool {
	switch key {
	case "current_group", "remember_id", "sub_auto_update":
		n, err := strconv.ParseInt(value, 10, 32)
		if err != nil || strconv.FormatInt(n, 10) != value {
			return false
		}
		switch key {
		case "current_group":
			return n >= -1
		case "remember_id":
			return n > 0 || n == -1 || n == -1919 // Qt NoProfileId
		case "sub_auto_update":
			// Qt stores minutes, negated when disabled.
			return n == 0 || n >= 30 && n <= 525600 || n <= -30 && n >= -525600
		}
	case "language":
		return len(value) == 1 && value[0] >= '0' && value[0] <= '5'
	case "remember_enable", "ui_animations":
		return value == "true" || value == "false"
	case "profile_table_style":
		return value == "0" || value == "1"
	case "system_proxy_enabled", "tun_mode_enabled":
		return value == "false"
	case "device_id":
		return value == "" || savedDeviceID.MatchString(value)
	}
	return false
}

// An opaque short identifier or Qt's brace-free UUID. Never expose it in the plan.
var savedDeviceID = regexp.MustCompile(`^([A-Za-z0-9]{1,32}|[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12})$`)
