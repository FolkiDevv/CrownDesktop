package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"ThroneCore/crown/desktop/catalog"
	"ThroneCore/crown/desktop/otp"
	"ThroneCore/crown/desktop/routing"
	"ThroneCore/crown/launchplan"
	"ThroneCore/crown/subscription"
)

// Severity of a finding.
type Severity string

const (
	// Blocker stops a transfer before any data or network change.
	Blocker Severity = "blocker"
	// Warning is reported; the data is preserved as it is.
	Warning Severity = "warning"
)

// Finding is one problem in the data.
type Finding struct {
	Severity Severity
	Code     string
	Detail   string
}

// qtTables are the tables of crown.db the Qt client creates (src/database). A table outside this list is newer
// data Go preserves untouched.
var qtTables = map[string]bool{
	"settings": true, "groups": true, "groups_order": true, "sub_country_verdicts": true, "profiles": true,
	"route_profiles": true, "route_rules": true, "entity_ids": true, "otp_profiles": true, "ip_lists": true,
	"ip_list_entries": true, "ip_scans": true, "markers": true,
}

// entityCounters maps each entity_ids counter to the table whose ids it hands out.
var entityCounters = [][2]string{
	{"profile_last_id", "profiles"}, {"group_last_id", "groups"}, {"route_profile_last_id", "route_profiles"},
	{"otp_profile_last_id", "otp_profiles"}, {"ip_list_last_id", "ip_lists"}, {"ip_scan_last_id", "ip_scans"},
}

// DBReport is what a read of a crown.db copy found.
type DBReport struct {
	Integrity string
	Tables    map[string][]string // table -> columns
	Counts    map[string]int64
	// UnknownTables exist in the database but not in Qt's schema known here: newer data, preserved.
	UnknownTables []string
	Settings      map[string]string
	Findings      []Finding
	// ActiveProfile is the profile Qt starts (settings remember_id), or -1.
	ActiveProfile int64
}

// Blocked reports whether any finding is a blocker.
func (r *DBReport) Blocked() bool {
	for _, f := range r.Findings {
		if f.Severity == Blocker {
			return true
		}
	}
	return false
}

func (r *DBReport) add(s Severity, code, format string, args ...any) {
	r.Findings = append(r.Findings, Finding{s, code, fmt.Sprintf(format, args...)})
}

// Support says what the Go side can run in place of Qt. Anything active outside it blocks a transfer: Qt keeps
// running until Go reproduces the same behaviour.
type Support struct {
	// ProfileTypes are the registry IDs (launchplan) Go builds as an outbound. Aliases resolve through the registry.
	ProfileTypes map[string]bool
	// CheckOutbound is an optional additional provider of plan validation
	// for fixtures. By default use the same parser as the server catalog.
	CheckOutbound func(string, string) bool
	// Chains: Go builds local chains and group front and landing proxies; their members are checked one by one.
	Chains bool
	// Routes: Go applies structured routing profiles (rules, group overrides, endpoint profiles).
	Routes bool
	// Only the detached picker can supply this exact Auto preference file.
	// Never expose this exception to archive restore or database replacement.
	qtAuto []byte
	// TUN and KillSwitch: Go reproduces the TUN mode and the kill switch.
	TUN, KillSwitch, SystemProxy bool
}

// DefaultSupport is what the Go core runs today, read from the launchplan registry: the types it builds a plan
// for, and nothing it does not build yet (chains, routes, TUN, the kill switch).
func DefaultSupport() Support {
	types := map[string]bool{}
	for _, t := range launchplan.Types() {
		if launchplan.CanLaunch(t.ID) == nil {
			types[t.ID] = true
		}
	}
	return Support{ProfileTypes: types, Chains: launchplan.CanLaunch("chain") == nil}
}

// runs reports whether Go builds the type as an outbound of its own.
func (s Support) runs(typ string) bool {
	id, ok := launchplan.Canonical(typ)
	return ok && s.ProfileTypes[id]
}

// A supported type does not imply support for a particular record. Only
// accept the same type and options that actually reach the Go plan.
func (s Support) canReproduce(typ, raw string) bool {
	id, ok := launchplan.Canonical(typ)
	if !ok || launchplan.CanLaunch(id) != nil {
		return false
	}
	if s.CheckOutbound != nil {
		return s.CheckOutbound(id, raw)
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal([]byte(raw), &fields) != nil || fields == nil {
		return false
	}
	// The importer can choose a resolver for a new server. Dropping an
	// explicit resolver from an installed profile changes its behaviour.
	if _, present := fields["domain_resolver"]; present {
		return false
	}
	a := (subscription.Entry{Scheme: "sing-box", Raw: raw}).Check()
	return a.Available() && a.Type == id
}

// ValidateDatabase reads a database Go owns (a snapshot copy) and checks integrity, counts, IDs and references.
func ValidateDatabase(path string, support Support) (*DBReport, error) {
	db, err := openSQLite(path)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	if _, err := db.Exec("PRAGMA query_only = ON"); err != nil {
		return nil, err
	}
	r := &DBReport{Tables: map[string][]string{}, Counts: map[string]int64{}, Settings: map[string]string{}, ActiveProfile: -1}

	var problems []string
	rows, err := db.Query("PRAGMA integrity_check")
	if err != nil {
		return nil, err
	}
	for rows.Next() && len(problems) < 3 {
		var s string
		rows.Scan(&s)
		problems = append(problems, s)
	}
	rows.Close()
	r.Integrity = strings.Join(problems, "; ")
	if r.Integrity != "ok" {
		r.add(Blocker, "integrity", "integrity check: %s", r.Integrity)
		return r, nil
	}

	names, err := queryStrings(db, "SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' ORDER BY name")
	if err != nil {
		return nil, err
	}
	for _, t := range names {
		cols, err := queryStrings(db, "SELECT name FROM pragma_table_info(?)", t)
		if err != nil {
			return nil, err
		}
		r.Tables[t] = cols
		var n int64
		if err := db.QueryRow("SELECT COUNT(*) FROM " + quoteIdent(t)).Scan(&n); err != nil {
			return nil, err
		}
		r.Counts[t] = n
		if !qtTables[t] {
			r.UnknownTables = append(r.UnknownTables, t)
		}
	}
	for _, t := range r.UnknownTables {
		r.add(Warning, "unknown_table", "table %s is not known to this version and is kept as it is", t)
	}

	if r.has("settings", "key") && r.has("settings", "value") {
		rows, err := db.Query("SELECT key, value FROM settings")
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var k, v sql.NullString
			rows.Scan(&k, &v)
			r.Settings[k.String] = v.String
		}
		rows.Close()
	}
	if err := r.checkIDs(db); err != nil {
		return nil, err
	}
	if err := r.checkReferences(db, support); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *DBReport) has(table, column string) bool {
	for _, c := range r.Tables[table] {
		if c == column {
			return true
		}
	}
	return false
}

func (r *DBReport) ids(db *sql.DB, table string) (map[int64]bool, error) {
	set := map[int64]bool{}
	if !r.has(table, "id") {
		return set, nil
	}
	rows, err := db.Query("SELECT id FROM " + quoteIdent(table))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		rows.Scan(&id)
		set[id] = true
	}
	return set, rows.Err()
}

// checkIDs: each entity_ids counter must be at least the largest id of its table, or a new row would reuse an id.
func (r *DBReport) checkIDs(db *sql.DB) error {
	if _, ok := r.Tables["entity_ids"]; !ok {
		return nil
	}
	if r.Counts["entity_ids"] > 1 {
		r.add(Warning, "entity_ids_rows", "entity_ids holds %d rows", r.Counts["entity_ids"])
	}
	for _, c := range entityCounters {
		if !r.has("entity_ids", c[0]) || !r.has(c[1], "id") {
			continue
		}
		var counter, maxID int64
		db.QueryRow("SELECT COALESCE(MAX(" + quoteIdent(c[0]) + "),0) FROM entity_ids").Scan(&counter)
		db.QueryRow("SELECT COALESCE(MAX(id),0) FROM " + quoteIdent(c[1])).Scan(&maxID)
		if counter < maxID {
			r.add(Warning, "entity_ids_behind", "%s is %d but %s holds id %d", c[0], counter, c[1], maxID)
		}
	}
	return nil
}

type profileRow struct {
	typ       string
	gid       int64
	list      []int64
	outbound  string
	brokenOTP bool
}

// Only inspect the saved binding. Never issue an OTP, update the counter
// or assume an endpoint is launchable because the sign-in data is valid.
func checkBindings(db *sql.DB, profiles map[int64]profileRow) error {
	var tx *sql.Tx
	for id, p := range profiles {
		if typ, _ := launchplan.Canonical(p.typ); typ != "openvpn" {
			continue
		}
		if tx == nil {
			var err error
			tx, err = db.Begin()
			if err != nil {
				return err
			}
			defer tx.Rollback()
		}
		err := otp.CheckOpenVPN(context.Background(), tx, id)
		if err != nil && !errors.Is(err, otp.ErrUnbound) {
			p.brokenOTP = true
			profiles[id] = p
		}
	}
	return nil
}

func (r *DBReport) checkReferences(db *sql.DB, support Support) error {
	groups, err := r.ids(db, "groups")
	if err != nil {
		return err
	}
	routes, err := r.ids(db, "route_profiles")
	if err != nil {
		return err
	}
	profiles := map[int64]profileRow{}
	if r.has("profiles", "outbound_json") {
		rows, err := db.Query("SELECT id, type, gid, outbound_json FROM profiles")
		if err != nil {
			return err
		}
		for rows.Next() {
			var id, gid int64
			var typ, outbound sql.NullString
			if err := rows.Scan(&id, &typ, &gid, &outbound); err != nil {
				rows.Close()
				return err
			}
			p := profileRow{typ: typ.String, gid: gid, outbound: outbound.String}
			var ob struct {
				List []int64 `json:"list"`
			}
			if json.Unmarshal([]byte(outbound.String), &ob) == nil {
				p.list = ob.List
			} else {
				r.add(Warning, "profile_json", "profile %d: outbound_json is not JSON", id)
			}
			profiles[id] = p
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
	}
	if err := checkBindings(db, profiles); err != nil {
		return err
	}
	for id, p := range profiles {
		if p.brokenOTP {
			r.add(Warning, "profile_otp", "the saved sign-in data of profile %d cannot be used", id)
		}
		if !groups[p.gid] {
			r.add(Warning, "profile_group", "profile %d names group %d, which does not exist", id, p.gid)
		}
		for _, m := range p.list {
			if _, ok := profiles[m]; !ok {
				r.add(Warning, "chain_member", "chain profile %d names profile %d, which does not exist", id, m)
			}
		}
	}
	if r.has("groups", "profiles_json") {
		rows, err := db.Query("SELECT id, profiles_json, route_id FROM groups")
		if err != nil {
			return err
		}
		for rows.Next() {
			var id, routeID int64
			var pj sql.NullString
			rows.Scan(&id, &pj, &routeID)
			var list []int64
			if json.Unmarshal([]byte(pj.String), &list) != nil {
				r.add(Warning, "group_json", "group %d: profiles_json is not a list of ids", id)
			}
			for _, m := range list {
				if _, ok := profiles[m]; !ok {
					r.add(Warning, "group_member", "group %d lists profile %d, which does not exist", id, m)
				}
			}
			if routeID >= 0 && !routes[routeID] {
				r.add(Warning, "group_route", "group %d overrides routing with profile %d, which does not exist", id, routeID)
			}
		}
		rows.Close()
	}
	if r.has("groups_order", "group_id") {
		order, _ := queryStrings(db, "SELECT group_id FROM groups_order")
		for _, s := range order {
			if id, _ := strconv.ParseInt(s, 10, 64); !groups[id] {
				r.add(Warning, "group_order", "groups_order names group %s, which does not exist", s)
			}
		}
	}
	if r.has("route_rules", "route_profile_id") {
		ids, _ := queryStrings(db, "SELECT DISTINCT route_profile_id FROM route_rules")
		for _, s := range ids {
			if id, _ := strconv.ParseInt(s, 10, 64); !routes[id] {
				r.add(Warning, "route_rule", "route rules name routing profile %s, which does not exist", s)
			}
		}
	}

	// The active profile and what it depends on must be runnable by Go before anything changes.
	active := -1
	if v, ok := r.Settings["remember_id"]; ok {
		if id, err := strconv.ParseInt(v, 10, 64); err == nil && id >= 0 {
			r.ActiveProfile = id
			active = int(id)
			r.checkActive(profiles, support, id, true, map[int64]bool{})
		} else if err != nil {
			r.add(Blocker, "active_unreadable", "the active profile setting is not a number")
		}
	}
	// Qt defaults to routing profile 1 when the setting is absent.
	routeID := int64(1)
	if v, ok := r.Settings["current_route_id"]; ok {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			r.add(Blocker, "active_route", "the active routing profile setting is not a number")
		}
		routeID = id
	}
	if active >= 0 {
		if p, ok := profiles[int64(active)]; ok && r.has("groups", "front_proxy_id") {
			var front, landing, groupRoute int64 = -1, -1, -1
			if err := db.QueryRow("SELECT front_proxy_id, landing_proxy_id, route_id FROM groups WHERE id = ?", p.gid).Scan(&front, &landing, &groupRoute); err != nil {
				r.add(Blocker, "active_group", "the active group %d cannot be read", p.gid)
			}
			for _, dep := range []int64{front, landing} {
				if dep < 0 {
					continue
				}
				if !support.Chains {
					r.add(Blocker, "active_group_chain", "the active group %d sends traffic through profile %d, a chain Go does not build", p.gid, dep)
					continue
				}
				r.checkActive(profiles, support, dep, false, map[int64]bool{})
			}
			// A group's routing profile takes priority over the global one (approved in #295).
			if groupRoute >= 0 {
				routeID = groupRoute
			}
		}
	}
	if routeID >= 0 && !routes[routeID] && (active >= 0 || len(routes) > 0 || r.Settings["current_route_id"] != "") {
		r.add(Blocker, "active_route", "the active routing profile %d does not exist", routeID)
	}
	if support.qtAuto != nil && !validQtAuto(context.Background(), db, support.qtAuto, routeID) {
		r.add(Blocker, "active_route_auto", "the managed Auto route or fixed server cannot be reproduced")
	}
	if routeID >= 0 && routes[routeID] {
		if err := r.checkActiveRoute(db, profiles, support, routeID); err != nil {
			return err
		}
	}
	r.checkActiveSettings(db, support)
	return nil
}

// Use the very same catalog and plan checks as the edit, including on a
// read-only preflight where there may be no remembered profile.
func validQtAuto(ctx context.Context, db *sql.DB, prefs []byte, routeID int64) bool {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return false
	}
	defer tx.Rollback()
	v, err := catalog.FromQt(ctx, tx, prefs, nil)
	if err != nil || v.Mode != routing.ModeAuto || v.Routes.Effective() != routeID {
		return false
	}
	port, err := v.QtChoicePort(ctx, tx, prefs)
	return err == nil && port != 0
}

// Without route support only a plain proxy final passes. The detached
// picker separately proves every rule of the managed Auto profile.
func (r *DBReport) checkActiveRoute(db *sql.DB, profiles map[int64]profileRow, support Support, id int64) error {
	if !r.has("route_profiles", "default_outbound_id") {
		r.add(Blocker, "active_route", "the active routing profile %d cannot be read", id)
		return nil
	}
	var def, raw, remote, autoUpdate, customDNS int64
	var endpoints, inner sql.NullString
	err := db.QueryRow(`SELECT default_outbound_id, is_raw, is_remote, auto_update, custom_dns, endpoint_profile_ids,
		inner_hop_endpoint_ids FROM route_profiles WHERE id = ?`, id).Scan(&def, &raw, &remote, &autoUpdate, &customDNS, &endpoints, &inner)
	if err != nil {
		r.add(Blocker, "active_route", "the active routing profile %d cannot be read: %v", id, err)
		return nil
	}
	var rules []int64
	if r.has("route_rules", "outbound_id") {
		q := "SELECT outbound_id FROM route_rules WHERE route_profile_id = ?"
		if r.has("route_rules", "disabled") {
			q += " AND disabled = 0"
		}
		rows, err := db.Query(q, id)
		if err != nil {
			return err
		}
		for rows.Next() {
			var o int64
			if err := rows.Scan(&o); err != nil {
				rows.Close()
				return err
			}
			rules = append(rules, o)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
	}
	if raw != 0 {
		r.add(Blocker, "active_route_raw", "the active routing profile %d is raw JSON, which Go does not apply", id)
		return nil
	}
	if remote != 0 && autoUpdate != 0 {
		r.add(Blocker, "active_route_update", "the active routing profile %d updates itself from a remote source", id)
	}
	if !support.Routes {
		if (len(rules) > 0 && support.qtAuto == nil) || def != -1 || customDNS != 0 || !emptyIDs(endpoints.String) || !emptyIDs(inner.String) {
			r.add(Blocker, "active_route_unsupported", "the active routing profile %d has rules Go does not apply yet", id)
		}
		return nil
	}
	deps := append([]int64{def}, rules...)
	for _, field := range []sql.NullString{endpoints, inner} {
		var list []int64
		if field.String != "" && json.Unmarshal([]byte(field.String), &list) != nil {
			r.add(Blocker, "active_route_endpoint", "the active routing profile %d names endpoints that cannot be read", id)
		}
		deps = append(deps, list...)
	}
	for _, o := range deps {
		switch {
		case o >= 0:
			r.checkActive(profiles, support, o, false, map[int64]bool{})
		case o < -3:
			// -1 proxy, -2 direct, -3 block: anything else is an outbound this version does not know.
			r.add(Blocker, "active_route_outbound", "the active routing profile %d names outbound %d, which is unknown", id, o)
		}
	}
	return nil
}

// settingBlockers are the settings that change behaviour Go cannot reproduce (docs/design/migration/scope-settings.md).
// Each check gets the stored text; an unreadable value is a blocker as well: fail closed.
func (r *DBReport) checkActiveSettings(db *sql.DB, support Support) {
	flag := func(key, code, detail string, allowed bool) {
		v, ok := r.Settings[key]
		if !ok {
			return
		}
		on, known := parseQtBool(v)
		if !known {
			r.add(Blocker, code, "%s cannot be read", key)
		} else if on && !allowed {
			r.add(Blocker, code, "%s", detail)
		}
	}
	flag("use_dns_object", "dns_object", "a custom DNS JSON is in use", false)
	flag("remote_api_enable", "remote_api", "the remote HTTP API is on", false)
	flag("kill_switch", "kill_switch", "the kill switch is on and Go does not reproduce it yet", support.KillSwitch)
	flag("tun_mode_enabled", "tun", "the TUN mode is on and Go does not reproduce it yet", support.TUN)
	flag("system_proxy_enabled", "system_proxy", "the system proxy is enabled", support.SystemProxy)
	flag("core_dns_in_lan", "lan_dns", "DNS is shared with the LAN", false)
	// Qt upgrades enable_warp only if exit_through is absent. Even an
	// explicitly empty exit takes precedence over the retired switch.
	exit, explicit := r.Settings["exit_through"]
	legacy := r.Settings["enable_warp"]
	if exit == "warp" || !explicit && (legacy == "true" || legacy == "1") {
		r.add(Blocker, "exit_through", "the WARP exit is not supported")
	}
	if v := strings.TrimSpace(r.Settings["custom_inbound"]); v != "" {
		var object map[string]json.RawMessage
		var entries []json.RawMessage
		if json.Unmarshal([]byte(v), &object) != nil || object == nil ||
			(object["inbounds"] != nil && (json.Unmarshal(object["inbounds"], &entries) != nil || len(entries) != 0)) {
			r.add(Blocker, "custom_inbound", "the custom inbound settings cannot be reproduced")
		}
	}
	positive := func(key, code, detail string) bool {
		v, ok := r.Settings[key]
		if !ok {
			return false
		}
		n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		if err != nil {
			r.add(Blocker, code, "%s cannot be read", key)
			return false
		}
		if n > 0 && detail != "" {
			r.add(Blocker, code, "%s", detail)
		}
		return n > 0
	}
	positive("core_box_clash_api", "clash_api", "the Clash API of the core is published")
	if positive("route_auto_update", "route_auto_update", "") && r.has("route_profiles", "is_remote") {
		var n int
		db.QueryRow("SELECT COUNT(*) FROM route_profiles WHERE is_remote != 0").Scan(&n)
		if n > 0 {
			r.add(Blocker, "route_auto_update", "routing profiles update themselves on a schedule")
		}
	}
	if v, ok := r.Settings["custom_route"]; ok && strings.TrimSpace(v) != "" {
		var global map[string]json.RawMessage
		if json.Unmarshal([]byte(v), &global) != nil {
			r.add(Blocker, "custom_route", "the global JSON rules cannot be read")
		} else {
			for k, raw := range global {
				var list []json.RawMessage
				if k != "rules" || json.Unmarshal(raw, &list) != nil || len(list) > 0 {
					r.add(Blocker, "custom_route", "global JSON rules override routing")
					break
				}
			}
		}
	}
}

// parseQtBool reads a bool as the settings table stores it.
func parseQtBool(v string) (on, known bool) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "true", "1":
		return true, true
	case "false", "0", "":
		return false, true
	}
	return false, false
}

func emptyIDs(raw string) bool {
	if raw == "" {
		return true
	}
	var ids []int64
	return json.Unmarshal([]byte(raw), &ids) == nil && ids != nil && len(ids) == 0
}

// checkActive: a profile the active connection depends on must exist and run under Go. root is the profile
// selected itself: a direct profile may be part of a supported route or chain, never the selection.
func (r *DBReport) checkActive(profiles map[int64]profileRow, support Support, id int64, root bool, seen map[int64]bool) {
	if seen[id] {
		r.add(Blocker, "active_cycle", "the active profile's chain loops through profile %d", id)
		return
	}
	seen[id] = true
	defer delete(seen, id)
	p, ok := profiles[id]
	if !ok {
		r.add(Blocker, "active_missing", "the active dependency profile %d does not exist", id)
		return
	}
	typ, _ := launchplan.Canonical(p.typ)
	if p.brokenOTP {
		r.add(Blocker, "active_otp", "the saved sign-in data of active profile %d cannot be used", id)
	}
	switch {
	case typ == "chain":
		if !support.Chains {
			r.add(Blocker, "active_unsupported", "the active dependency profile %d is a chain, which Go does not build yet", id)
			return
		}
		if len(p.list) == 0 {
			r.add(Blocker, "active_unsupported", "the active chain %d has no members", id)
		}
		for _, m := range p.list {
			r.checkActive(profiles, support, m, false, seen)
		}
	case typ == "direct":
		if root {
			r.add(Blocker, "active_direct", "the active profile %d sends traffic around the VPN", id)
		}
	case !support.runs(p.typ):
		r.add(Blocker, "active_unsupported", "the active dependency profile %d has type %q, which Go does not run", id, p.typ)
	case !support.canReproduce(p.typ, p.outbound):
		r.add(Blocker, "active_plan", "the settings of the active dependency profile %d cannot be reproduced", id)
	}
}

func queryStrings(db *sql.DB, q string, args ...any) ([]string, error) {
	rows, err := db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s sql.NullString
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s.String)
	}
	return out, rows.Err()
}

func quoteIdent(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
