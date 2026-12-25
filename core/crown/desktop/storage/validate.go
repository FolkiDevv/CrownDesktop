package storage

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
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

// Support says which profile types the Go side can run. An active profile outside it blocks a transfer.
type Support struct {
	ProfileTypes map[string]bool
}

// DefaultSupport lists the outbound types the Go core runs without an external program.
func DefaultSupport() Support {
	types := map[string]bool{}
	for _, t := range []string{"socks", "http", "shadowsocks", "vmess", "vless", "trojan", "hysteria", "hysteria2",
		"tuic", "wireguard", "anytls", "shadowtls", "ssh", "naive", "chain"} {
		types[t] = true
	}
	return Support{ProfileTypes: types}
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
	typ  string
	gid  int64
	list []int64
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
			rows.Scan(&id, &typ, &gid, &outbound)
			p := profileRow{typ: typ.String, gid: gid}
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
		rows.Close()
	}
	for id, p := range profiles {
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
	if v, ok := r.Settings["remember_id"]; ok {
		if id, err := strconv.ParseInt(v, 10, 64); err == nil && id >= 0 {
			r.ActiveProfile = id
			r.checkActive(profiles, support, id, map[int64]bool{})
		}
	}
	if v, ok := r.Settings["current_route_id"]; ok && len(routes) > 0 {
		if id, err := strconv.ParseInt(v, 10, 64); err == nil && id >= 0 && !routes[id] {
			r.add(Blocker, "active_route", "the active routing profile %d does not exist", id)
		}
	}
	return nil
}

func (r *DBReport) checkActive(profiles map[int64]profileRow, support Support, id int64, seen map[int64]bool) {
	if seen[id] {
		r.add(Blocker, "active_cycle", "the active profile's chain loops through profile %d", id)
		return
	}
	seen[id] = true
	p, ok := profiles[id]
	if !ok {
		r.add(Blocker, "active_missing", "the active dependency profile %d does not exist", id)
		return
	}
	if !support.ProfileTypes[p.typ] {
		r.add(Blocker, "active_unsupported", "the active dependency profile %d has type %q, which Go does not run", id, p.typ)
		return
	}
	for _, m := range p.list {
		r.checkActive(profiles, support, m, seen)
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
