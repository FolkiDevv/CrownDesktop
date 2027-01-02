package storage

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"ThroneCore/crown/launchplan"
)

// QtIconNames are the files Qt restores into icons/ (Configs::Information::iconNames and Connecting.png, as
// BackupArchive.cpp's RestoreIcons allows). Any other name in an archive is skipped.
var QtIconNames = []string{"Off.png", "Proxy.png", "Throne.png", "Tun.png", "Connecting.png"}

func qtIcon(name string) bool {
	for _, n := range QtIconNames {
		if n == name {
			return true
		}
	}
	return false
}

// ErrLinkEscape means a path inside the config directory goes through a link or a reparse point.
var ErrLinkEscape = errors.New("storage: a path goes through a link out of the config directory")

// checkNoLinks refuses a target whose directories or the file itself are a symbolic link, a junction or another
// reparse point: a write through it would land outside the config directory.
func checkNoLinks(configDir, rel string) error {
	cur := configDir
	parts := strings.Split(rel, "/")
	for i, p := range parts {
		cur = filepath.Join(cur, p)
		info, err := os.Lstat(cur)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		last := i == len(parts)-1
		if (!last && info.Mode().Type() != fs.ModeDir) || (last && !info.Mode().IsRegular()) {
			return fmt.Errorf("%w: %s", ErrLinkEscape, rel)
		}
	}
	return nil
}

// conserved is what a change through Go must leave as it was: rows of records Go does not run, tables this version
// does not know, and the device's identity and local settings.
type conserved struct {
	Unsupported map[string]string // profile id -> row hash
	Unknown     map[string]string // table -> content hash
	Device      map[string]string // device setting -> value
}

func takeConserved(path string, support Support) (*conserved, error) {
	db, err := openSQLite(path)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	c := &conserved{Unsupported: map[string]string{}, Unknown: map[string]string{}, Device: map[string]string{}}
	tables, err := queryStrings(db, "SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'")
	if err != nil {
		return nil, err
	}
	have := map[string]bool{}
	for _, t := range tables {
		have[t] = true
		if !qtTables[t] {
			if c.Unknown[t], err = hashRows(db, "SELECT * FROM "+quoteIdent(t)+" ORDER BY 1"); err != nil {
				return nil, err
			}
		}
	}
	if have["profiles"] {
		ids, err := conservedProfiles(db, support)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			if c.Unsupported[id], err = hashRows(db, "SELECT * FROM profiles WHERE id = ?", id); err != nil {
				return nil, err
			}
		}
	}
	if have["settings"] {
		for _, k := range DeviceSettingKeys {
			var v sql.NullString
			db.QueryRow("SELECT value FROM settings WHERE key = ?", k).Scan(&v)
			if v.Valid {
				c.Device[k] = v.String
			}
		}
	}
	return c, nil
}

// An unsupported option of a supported protocol also needs preservation.
// Read the ids before hashing the rows on the same single-connection DB.
func conservedProfiles(db *sql.DB, support Support) ([]string, error) {
	rows, err := db.Query("SELECT id, type, outbound_json FROM profiles")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		var typ, raw sql.NullString
		if err := rows.Scan(&id, &typ, &raw); err != nil {
			return nil, err
		}
		if !support.canReproduce(typ.String, raw.String) {
			ids = append(ids, id)
		}
	}
	return ids, rows.Err()
}

func hashRows(db *sql.DB, q string, args ...any) (string, error) {
	rows, err := db.Query(q, args...)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	cols, _ := rows.Columns()
	h := sha256.New()
	json.NewEncoder(h).Encode(cols)
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return "", err
		}
		json.NewEncoder(h).Encode(vals)
	}
	return hex.EncodeToString(h.Sum(nil)), rows.Err()
}

// ErrNotConserved means a change would drop or alter data Go must keep as it is.
var ErrNotConserved = errors.New("storage: the change would lose data this version keeps as it is")

// conservation says which kinds of conserved data a change may replace on purpose (a restore of chosen parts).
type conservation struct {
	profiles bool // the profiles part is replaced from an archive
}

func (before *conserved) check(after *conserved, allow conservation) error {
	if !allow.profiles {
		for id, h := range before.Unsupported {
			if after.Unsupported[id] != h {
				return fmt.Errorf("%w: profile %s, which Go does not run", ErrNotConserved, id)
			}
		}
	}
	for t, h := range before.Unknown {
		if after.Unknown[t] != h {
			return fmt.Errorf("%w: table %s", ErrNotConserved, t)
		}
	}
	for k, v := range before.Device {
		if after.Device[k] != v {
			return fmt.Errorf("%w: device setting %s", ErrNotConserved, k)
		}
	}
	return nil
}

// MergeCrownJSON lays update's top-level keys over current: keys Go does not set (unknown or newer fields) stay
// as they were. current may be missing; an unreadable current file is never overwritten.
func MergeCrownJSON(current, update []byte) ([]byte, error) {
	merged := map[string]json.RawMessage{}
	if current != nil {
		var err error
		merged, err = decodeCrownSettings(current)
		if err != nil {
			return nil, err
		}
	}
	up, err := decodeCrownSettings(update)
	if err != nil {
		return nil, err
	}
	for k, v := range up {
		merged[k] = v
	}
	return json.MarshalIndent(merged, "", "    ")
}

func firstBlocker(fs []Finding) string {
	for _, f := range fs {
		if f.Severity == Blocker {
			return f.Detail
		}
	}
	return ""
}

// returnValueChanges lists what the current database holds that Qt, as it was at the return point, cannot take
// back although the tables are the same: new columns, a newer schema version, profile types the Qt registry does
// not know, a changed device identity and ID counters behind their rows.
func returnValueChanges(rpDB string, cur *DBReport, curDB string) ([]string, bool, error) {
	var out []string
	old, err := openSQLite(rpDB)
	if err != nil {
		return nil, false, err
	}
	defer old.Close()
	now, err := openSQLite(curDB)
	if err != nil {
		return nil, false, err
	}
	defer now.Close()
	var vOld, vNow int64
	old.QueryRow("PRAGMA user_version").Scan(&vOld)
	now.QueryRow("PRAGMA user_version").Scan(&vNow)
	if vNow < vOld {
		out = append(out, fmt.Sprintf("schema version %d, older than %d", vNow, vOld))
	}
	if vNow > vOld {
		out = append(out, fmt.Sprintf("schema version %d, newer than %d", vNow, vOld))
	}
	for _, t := range sortedKeys(cur.Tables) {
		if !qtTables[t] {
			continue
		}
		had := map[string]bool{}
		cols, err := queryStrings(old, "SELECT name FROM pragma_table_info(?)", t)
		if err != nil {
			return nil, false, err
		}
		if len(cols) == 0 {
			continue // the table is new to this profile; Qt creates it itself
		}
		for _, c := range cols {
			had[c] = true
			if !cur.has(t, c) {
				out = append(out, "missing column "+t+"."+c)
			}
		}
		for _, c := range cur.Tables[t] {
			if !had[c] {
				out = append(out, "column "+t+"."+c)
			}
		}
	}
	if cur.has("profiles", "type") {
		rows, err := now.Query("SELECT id, type FROM profiles")
		if err != nil {
			return nil, false, err
		}
		type pt struct{ id, typ string }
		var unknown []pt
		for rows.Next() {
			var p pt
			rows.Scan(&p.id, &p.typ)
			if _, ok := launchplan.Lookup(p.typ); !ok {
				unknown = append(unknown, p)
			}
		}
		rows.Close()
		for _, p := range unknown {
			a, _ := hashRows(now, "SELECT * FROM profiles WHERE id = ?", p.id)
			b, _ := hashRows(old, "SELECT * FROM profiles WHERE id = ?", p.id)
			if a != b {
				out = append(out, fmt.Sprintf("profile %s of type %q, unknown to Qt", p.id, p.typ))
			}
		}
	}
	// A portable restore keeps the current device identity. A mismatch
	// therefore cannot be resolved by asking the user to restore a backup.
	readDevice := func(db *sql.DB) (sql.NullString, error) {
		var id sql.NullString
		err := db.QueryRow("SELECT value FROM settings WHERE key='device_id'").Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return id, nil
		}
		return id, err
	}
	before, err := readDevice(old)
	if err != nil {
		return nil, false, err
	}
	after, err := readDevice(now)
	if err != nil {
		return nil, false, err
	}
	changed := before != after
	if changed {
		out = append(out, "device setting device_id")
	}
	for _, f := range cur.Findings {
		if f.Code == "entity_ids_behind" || f.Code == "entity_ids_rows" {
			out = append(out, "ids: "+f.Detail)
		}
	}
	return out, changed, nil
}

// prepareReturnDatabase only operates on two private, single-file snapshots.
// Keep the Qt schema and portable rows, but never roll back device state,
// OTP credentials or an allocator. Never report database strings or secrets.
func prepareReturnDatabase(saved, current string) error {
	return prepareReturnDatabaseWithResume(saved, current, false)
}

// clearResume covers changes to connection settings outside SQLite.
func prepareReturnDatabaseWithResume(saved, current string, clearResume bool) error {
	old, err := os.Lstat(saved)
	if err != nil || !old.Mode().IsRegular() {
		return ErrConflict
	}
	now, err := os.Lstat(current)
	if err != nil || !now.Mode().IsRegular() || os.SameFile(old, now) {
		return ErrConflict
	}
	for _, path := range []string{saved, current} {
		for _, suffix := range []string{"-journal", "-wal", "-shm"} {
			if _, err := os.Lstat(path + suffix); !errors.Is(err, fs.ErrNotExist) {
				return ErrConflict
			}
		}
	}
	// Escape URI metacharacters in local paths, including Windows drive paths.
	uri := func(path, query string) string {
		abs, err := filepath.Abs(path)
		if err != nil {
			return ""
		}
		name := filepath.ToSlash(abs)
		if !strings.HasPrefix(name, "/") {
			name = "/" + name
		}
		return (&url.URL{Scheme: "file", Path: name, RawQuery: query}).String()
	}
	dst, src := uri(saved, "mode=rw"), uri(current, "mode=ro&immutable=1")
	if dst == "" || src == "" {
		return ErrConflict
	}
	db, err := openSQLite(dst)
	if err != nil {
		return ErrConflict
	}
	defer db.Close()
	if _, err := db.Exec("PRAGMA trusted_schema=OFF; PRAGMA secure_delete=ON"); err != nil {
		return ErrConflict
	}
	if _, err := db.Exec("ATTACH DATABASE ? AS fresh", src); err != nil {
		return ErrConflict
	}
	tx, err := db.Begin()
	if err != nil {
		return ErrConflict
	}
	defer tx.Rollback()
	if !returnSchema(tx, "main") || !returnSchema(tx, "fresh") || !returnCounters(tx) || !returnOTP(tx) || !returnSettings(tx, clearResume) {
		return ErrConflict
	}
	if tx.Commit() != nil {
		return ErrConflict
	}
	return db.Close()
}

// Only ordinary Qt tables may participate. In particular a trigger or
// cascading delete must not let one of these writes change unrelated data.
func returnSchema(tx *sql.Tx, schema string) bool {
	var ok bool
	return tx.QueryRow(`SELECT
  NOT EXISTS(SELECT 1 FROM `+schema+`.sqlite_schema WHERE type IN ('trigger','view'))
  AND NOT EXISTS(SELECT 1 FROM pragma_table_list WHERE schema=? AND type<>'table')
  AND NOT EXISTS(SELECT 1 FROM `+schema+`.sqlite_schema s,pragma_foreign_key_list(s.name,?) f
    WHERE s.type='table' AND f."table" COLLATE NOCASE IN ('settings','entity_ids','otp_profiles'))
  AND (SELECT count(*) FROM pragma_table_xinfo('settings',?))=2
  AND (SELECT count(*) FROM pragma_table_xinfo('settings',?) WHERE hidden=0 AND type='TEXT' AND
    ((name='key' AND pk=1) OR (name='value' AND pk=0)))=2
  AND NOT EXISTS(SELECT 1 FROM `+schema+`.settings WHERE typeof(key)<>'text' OR instr(key,char(0))<>0)
  AND (SELECT count(*) FROM `+schema+`.entity_ids)=1
  AND (SELECT count(*) FROM pragma_table_xinfo('entity_ids',?) WHERE hidden=0 AND type='INTEGER')=?
  AND (SELECT count(*) FROM pragma_table_xinfo('entity_ids',?))=?
  AND (SELECT count(*) FROM pragma_table_xinfo('profiles',?) WHERE hidden=0 AND name IN ('id','type','gid','outbound_json','endpoint_json','created_at'))=6`,
		schema, schema, schema, schema, schema, len(entityCounters), schema, len(entityCounters), schema).Scan(&ok) == nil && ok
}

func returnCounters(tx *sql.Tx) bool {
	for _, pair := range entityCounters {
		counter, table := pair[0], pair[1]
		var high int64
		for _, schema := range []string{"main", "fresh"} {
			// Reject text, fractional counters, duplicate IDs and values Qt's
			// signed ID allocator cannot increment. Some older snapshots omit
			// the OTP and IP tables but already contain their counters.
			var value int64
			if tx.QueryRow("SELECT "+counter+" FROM "+schema+".entity_ids WHERE typeof("+counter+")='integer' AND "+counter+">=0").Scan(&value) != nil {
				return false
			}
			high = max(high, value)
			var present bool
			if tx.QueryRow("SELECT EXISTS(SELECT 1 FROM "+schema+".sqlite_schema WHERE name=? COLLATE NOCASE)", table).Scan(&present) != nil {
				return false
			}
			if !present {
				if table == "profiles" || table == "groups" || table == "route_profiles" {
					return false
				}
				continue
			}
			var pk bool
			if tx.QueryRow("SELECT count(*)=1 AND max(name='id' AND type='INTEGER' AND hidden=0) FROM pragma_table_xinfo(?,?) WHERE pk>0", table, schema).Scan(&pk) != nil || !pk {
				return false
			}
			if tx.QueryRow("SELECT coalesce(max(id),0) FROM "+schema+"."+table).Scan(&value) != nil {
				return false
			}
			high = max(high, value)
		}
		if high >= math.MaxInt32 {
			return false
		}
		if _, err := tx.Exec("UPDATE OR ABORT main.entity_ids SET "+counter+"=?", high); err != nil {
			return false
		}
	}
	return true
}

// OTP IDs are local to the database. Do not copy a replacement over an
// existing ID, even if the corresponding profile is currently inactive.
func returnOTP(tx *sql.Tx) bool {
	var columns string
	for _, schema := range []string{"main", "fresh"} {
		var names string
		if tx.QueryRow(`SELECT coalesce(group_concat(name, ',' ORDER BY name),'') FROM pragma_table_xinfo('otp_profiles',?)`, schema).Scan(&names) != nil {
			return false
		}
		switch names {
		case "":
		case "algorithm,counter,digits,id,period,secret,type,updated_at",
			"algorithm,counter,created_at,digits,id,issuer,name,period,secret,type,updated_at",
			"algorithm,counter,created_at,digits,id,issuer,name,period,secret,sort_order,type,updated_at":
			var bad bool
			if tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_table_xinfo('otp_profiles',?)
      WHERE hidden<>0 OR type<>CASE WHEN name IN ('secret','issuer','name') THEN 'TEXT' ELSE 'INTEGER' END)`, schema).Scan(&bad) != nil || bad {
				return false
			}
			if tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM `+schema+`.otp_profiles
      WHERE typeof(id)<>'integer' OR id<0 OR typeof(secret)<>'text' OR typeof(counter)<>'integer' OR counter<0
      OR typeof(type)<>'integer' OR type NOT IN (0,1) OR typeof(algorithm)<>'integer'
      OR typeof(digits)<>'integer' OR typeof(period)<>'integer')`).Scan(&bad) != nil || bad {
				return false
			}
		default:
			return false
		}
		if schema == "fresh" && names != columns {
			return false
		}
		columns = names
	}
	if !returnBindings(tx, columns != "") {
		return false
	}
	if columns == "" {
		return true
	}
	identity := `a.secret COLLATE BINARY IS NOT b.secret OR a.algorithm IS NOT b.algorithm
    OR a.type IS NOT b.type OR a.period IS NOT b.period OR a.digits IS NOT b.digits OR b.counter<a.counter`
	if strings.Contains(columns, "created_at") {
		identity += " OR a.created_at IS NOT b.created_at"
	}
	var replaced bool
	if tx.QueryRow("SELECT EXISTS(SELECT 1 FROM main.otp_profiles a JOIN fresh.otp_profiles b USING(id) WHERE "+identity+")").Scan(&replaced) != nil || replaced {
		return false
	}
	if _, err := tx.Exec("DELETE FROM main.otp_profiles"); err != nil {
		return false
	}
	_, err := tx.Exec("INSERT OR ABORT INTO main.otp_profiles (" + columns + ") SELECT " + columns + " FROM fresh.otp_profiles")
	return err == nil
}

// Qt's OpenVPN and OpenConnect profiles may refer to OTP entry zero.
// Read type and payload as bytes, including values stored as SQLite BLOBs.
const sameReturnProfile = `a.type COLLATE BINARY IS b.type AND a.gid IS b.gid AND a.created_at IS b.created_at
 AND a.outbound_json COLLATE BINARY IS b.outbound_json AND a.endpoint_json COLLATE BINARY IS b.endpoint_json`

func returnBindings(tx *sql.Tx, haveOTP bool) bool {
	rows, err := tx.Query("SELECT a.type,a.outbound_json,b.id IS NOT NULL AND " + sameReturnProfile + " FROM main.profiles a LEFT JOIN fresh.profiles b USING(id)")
	if err != nil {
		return false
	}
	defer rows.Close()
	bound := map[int32]bool{}
	for rows.Next() {
		var typ string
		var raw []byte
		var same bool
		if rows.Scan(&typ, &raw, &same) != nil {
			return false
		}
		protocol, _ := launchplan.Canonical(typ)
		if protocol != "openvpn" && protocol != "openconnect" {
			continue
		}
		var outbound map[string]json.RawMessage
		if jsonv2.Unmarshal(raw, &outbound) != nil || outbound == nil {
			return false
		}
		ref, ok := outbound["otp_profile_id"]
		if !ok {
			continue
		}
		// Qt's toInt() would convert null or a malformed ID to entry zero.
		var id *int32
		if jsonv2.Unmarshal(ref, &id) != nil || id == nil {
			return false
		}
		if *id < 0 {
			continue
		}
		if !same || !haveOTP {
			return false
		}
		bound[*id] = true
	}
	if rows.Err() != nil {
		return false
	}
	for id := range bound {
		var exists bool
		if tx.QueryRow("SELECT EXISTS(SELECT 1 FROM main.otp_profiles JOIN fresh.otp_profiles USING(id) WHERE id=?)", id).Scan(&exists) != nil || !exists {
			return false
		}
	}
	return true
}

func returnSettings(tx *sql.Tx, clearResume bool) bool {
	for _, key := range DeviceSettingKeys {
		if _, err := tx.Exec("DELETE FROM main.settings WHERE key COLLATE BINARY=?", key); err != nil {
			return false
		}
		if _, err := tx.Exec("INSERT OR ABORT INTO main.settings(key,value) SELECT key,value FROM fresh.settings WHERE key COLLATE BINARY=?", key); err != nil {
			return false
		}
	}
	var value string
	err := tx.QueryRow("SELECT value FROM main.settings WHERE key='remember_enable'").Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return true
	}
	on, known := parseQtBool(value)
	if err != nil || !known {
		return false
	}
	if !on {
		return true
	}
	if !clearResume && sameResumePlan(tx) {
		return true
	}
	_, err = tx.Exec("UPDATE OR ABORT main.settings SET value='-1' WHERE key='remember_id'")
	return err == nil
}

// Qt can start the remembered profile before the user sees the window.
// Chains, group proxies, selectors, route endpoints and rules can all pull
// in other profiles. Compare the complete set of possible inputs instead
// of trying to interpret each outbound or replicate Qt's route selection.
// Device settings and OTP rows have already been carried forward.
func sameResumePlan(tx *sql.Tx) bool {
	var present bool
	if tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM fresh.settings s JOIN fresh.profiles p ON cast(p.id AS TEXT)=s.value
  WHERE s.key='remember_id' AND p.id>=0)`).Scan(&present) != nil || !present {
		return false
	}
	for _, table := range []string{"settings", "profiles", "groups", "groups_order", "route_profiles", "route_rules",
		"ip_lists", "ip_list_entries", "ip_scans", "sub_country_verdicts", "markers"} {
		if !sameResumeTable(tx, table) {
			return false
		}
	}
	return true
}

// Match by the actual primary key, including every slot of a composite
// rule or IP-list key. A missing row, a new column or an unreadable shape
// prevents automatic reconnection. Ignore only known observations and UI
// state. Exact comparisons retain NULL, BLOB and case distinctions.
func sameResumeTable(tx *sql.Tx, table string) bool {
	rows, err := tx.Query(`SELECT name,type,pk,hidden,count(*) FROM (
  SELECT name,type,pk,hidden FROM pragma_table_xinfo(?, 'main') UNION ALL
  SELECT name,type,pk,hidden FROM pragma_table_xinfo(?, 'fresh')
 ) GROUP BY name,type,pk,hidden`, table, table)
	if err != nil {
		return false
	}
	defer rows.Close()
	var keys, checks []string
	var key string
	for rows.Next() {
		var name, kind string
		var pk, hidden, copies int
		if rows.Scan(&name, &kind, &pk, &hidden, &copies) != nil || copies != 2 || hidden != 0 {
			return false
		}
		col := quoteIdent(name)
		if pk > 0 {
			key = col
			keys = append(keys, "a."+col+"=b."+col)
		} else {
			switch table + "." + name {
			case "profiles.latency", "profiles.latency_at", "profiles.dl_speed", "profiles.ul_speed", "profiles.ip_out",
				"profiles.traffic_dl", "profiles.traffic_up", "profiles.service_checks", "profiles.updated_at",
				"groups.column_width_json", "groups.scroll_last_profile", "groups.show_services", "groups.visible_columns",
				"groups.updated_at", "route_profiles.updated_at":
				continue
			}
		}
		checks = append(checks, "typeof(a."+col+")=typeof(b."+col+") AND a."+col+" COLLATE BINARY IS b."+col)
	}
	if rows.Err() != nil {
		return false
	}
	if key == "" {
		// Older Qt snapshots can lack these auxiliary tables on both sides.
		return len(checks) == 0 && (table == "ip_lists" || table == "ip_list_entries" || table == "ip_scans" || table == "sub_country_verdicts" || table == "markers")
	}
	t := quoteIdent(table)
	var same bool
	return tx.QueryRow(`SELECT (SELECT count(*) FROM main.`+t+`)=(SELECT count(*) FROM fresh.`+t+`)
 AND NOT EXISTS(SELECT 1 FROM main.`+t+` a LEFT JOIN fresh.`+t+` b ON `+strings.Join(keys, " AND ")+`
 WHERE b.`+key+` IS NULL OR NOT (`+strings.Join(checks, " AND ")+"))").Scan(&same) == nil && same
}
