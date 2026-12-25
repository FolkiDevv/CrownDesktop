package storage

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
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
// as they were. current may be empty or missing; an unreadable current file is never overwritten.
func MergeCrownJSON(current, update []byte) ([]byte, error) {
	merged := map[string]json.RawMessage{}
	if len(strings.TrimSpace(string(current))) > 0 {
		if err := json.Unmarshal(current, &merged); err != nil || merged == nil {
			return nil, fmt.Errorf("storage: crown.json cannot be read, it is kept as it is: %v", err)
		}
	}
	var up map[string]json.RawMessage
	if err := json.Unmarshal(update, &up); err != nil || up == nil {
		return nil, fmt.Errorf("storage: the crown.json update is not a JSON object")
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
func returnValueChanges(rpDB string, cur *DBReport, curDB string) ([]string, error) {
	var out []string
	old, err := openSQLite(rpDB)
	if err != nil {
		return nil, err
	}
	defer old.Close()
	now, err := openSQLite(curDB)
	if err != nil {
		return nil, err
	}
	defer now.Close()
	var vOld, vNow int64
	old.QueryRow("PRAGMA user_version").Scan(&vOld)
	now.QueryRow("PRAGMA user_version").Scan(&vNow)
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
			return nil, err
		}
		if len(cols) == 0 {
			continue // the table is new to this profile; Qt creates it itself
		}
		for _, c := range cols {
			had[c] = true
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
			return nil, err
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
	for _, k := range []string{"device_id"} {
		var a, b sql.NullString
		old.QueryRow("SELECT value FROM settings WHERE key = ?", k).Scan(&a)
		now.QueryRow("SELECT value FROM settings WHERE key = ?", k).Scan(&b)
		if a != b {
			out = append(out, "device setting "+k)
		}
	}
	for _, f := range cur.Findings {
		if f.Code == "entity_ids_behind" {
			out = append(out, "ids: "+f.Detail)
		}
	}
	return out, nil
}
