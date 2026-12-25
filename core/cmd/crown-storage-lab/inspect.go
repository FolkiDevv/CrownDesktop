package main

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"ThroneCore/crown/desktop/storage"

	_ "modernc.org/sqlite"
)

// Report is what the lab writes out: names, ids, types and SHA-256 prefixes only. Setting values, outbounds,
// crown.json values, the device identity and Qt's generated configs never leave the VM as text.
type Report struct {
	LockOwner   string            `json:"lock_owner"`
	Files       map[string]string `json:"files"` // path -> sha prefix, config dir, without the lock and the return points
	ReturnFiles int               `json:"return_files"`
	Journal     bool              `json:"journal"`
	HWID        string            `json:"hwid"`
	DB          *DBFacts          `json:"db,omitempty"`
	CrownJSON   map[string]string `json:"crown_json"`
	Dump        *DumpFacts        `json:"dump,omitempty"`
}

type DBFacts struct {
	Integrity      string            `json:"integrity"`
	Tables         map[string]int64  `json:"tables"`
	ProfileColumns []string          `json:"profile_columns"`
	Settings       map[string]string `json:"settings"` // key -> sha prefix of the value
	Device         string            `json:"device"`   // sha of the device settings together
	Profiles       map[string]Prof   `json:"profiles"` // id -> facts
	Groups         map[string][]int  `json:"groups"`   // id -> profiles_json
	Counters       map[string]int64  `json:"counters"`
}

type Prof struct {
	Type       string `json:"type"`
	Name       string `json:"name"`
	GID        int64  `json:"gid"`
	Outbound   string `json:"outbound"`   // sha prefix
	Parameters string `json:"parameters"` // same without the user-visible tag
	TagMatches bool   `json:"tag_matches"`
}

type DumpFacts struct {
	Format   int               `json:"format"`
	Profiles map[string]string `json:"profiles"` // id -> name, as Qt's -dump-configs lists them
	Errors   int               `json:"errors"`
}

func digest(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:8])
}

// inspect reads config without writing into it: the database is read from a WAL-aware copy in work.
func inspect(config, work, dump string) (*Report, error) {
	r := &Report{Files: map[string]string{}, CrownJSON: map[string]string{}}
	if o, ok := storage.ReadOwner(config); ok {
		r.LockOwner = o.Mode
	}
	err := filepath.WalkDir(config, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(config, path)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			return nil
		}
		switch {
		case rel == storage.LockFileName:
			return nil
		case strings.HasPrefix(rel, "crown/return/"):
			r.ReturnFiles++
			return nil
		case strings.HasPrefix(rel, "crown/storage-journal/"):
			r.Journal = true
		}
		if !d.Type().IsRegular() {
			r.Files[rel] = "link"
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		r.Files[rel] = digest(data)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if data, err := os.ReadFile(filepath.Join(config, "hwid")); err == nil {
		r.HWID = digest(data)
	}
	if data, err := os.ReadFile(filepath.Join(config, "crown.json")); err == nil {
		var m map[string]json.RawMessage
		if json.Unmarshal(data, &m) == nil {
			for k, v := range m {
				r.CrownJSON[k] = digest(canonicalJSON(v))
			}
		}
	}
	if info, err := os.Stat(filepath.Join(config, "crown.db")); err == nil && info.Size() > 0 {
		tmp, err := os.MkdirTemp(work, "inspect-")
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(tmp)
		snap, err := storage.SnapshotDatabase(filepath.Join(config, "crown.db"), filepath.Join(tmp, "crown.db"))
		if err != nil {
			return nil, err
		}
		if r.DB, err = dbFacts(snap.Path); err != nil {
			return nil, err
		}
	}
	if dump != "" {
		if r.Dump, err = dumpFacts(dump); err != nil {
			return nil, err
		}
	}
	return r, nil
}

func canonicalJSON(v json.RawMessage) []byte {
	var x any
	d := json.NewDecoder(strings.NewReader(string(v)))
	d.UseNumber()
	if !json.Valid(v) || d.Decode(&x) != nil {
		return v
	}
	out, _ := json.Marshal(x) // map keys come out sorted
	return out
}

func dbFacts(path string) (*DBFacts, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	f := &DBFacts{Tables: map[string]int64{}, Settings: map[string]string{}, Profiles: map[string]Prof{},
		Groups: map[string][]int{}, Counters: map[string]int64{}}
	if err := db.QueryRow("PRAGMA integrity_check").Scan(&f.Integrity); err != nil {
		return nil, err
	}
	names, err := strings1(db, "SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' ORDER BY name")
	if err != nil {
		return nil, err
	}
	for _, t := range names {
		var n int64
		if err := db.QueryRow(`SELECT COUNT(*) FROM "` + strings.ReplaceAll(t, `"`, `""`) + `"`).Scan(&n); err != nil {
			return nil, err
		}
		f.Tables[t] = n
	}
	if f.ProfileColumns, err = strings1(db, "SELECT name FROM pragma_table_info('profiles') ORDER BY name"); err != nil {
		return nil, err
	}
	device := map[string]bool{}
	for _, k := range storage.DeviceSettingKeys {
		device[k] = true
	}
	var devParts []string
	rows, err := db.Query("SELECT key, value FROM settings ORDER BY key")
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			rows.Close()
			return nil, err
		}
		f.Settings[k] = digest([]byte(v))
		if device[k] {
			devParts = append(devParts, k+"\x00"+v)
		}
	}
	rows.Close()
	f.Device = digest([]byte(strings.Join(devParts, "\x01")))
	rows, err = db.Query("SELECT id, type, COALESCE(name,''), gid, outbound_json FROM profiles")
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id, gid int64
		var p Prof
		var ob string
		if err := rows.Scan(&id, &p.Type, &p.Name, &gid, &ob); err != nil {
			rows.Close()
			return nil, err
		}
		p.GID, p.Outbound = gid, digest(canonicalJSON(json.RawMessage(ob)))
		var fields map[string]json.RawMessage
		if json.Unmarshal([]byte(ob), &fields) == nil && fields != nil {
			var tag string
			p.TagMatches = json.Unmarshal(fields["tag"], &tag) == nil && tag == p.Name
			delete(fields, "tag")
			parameters, _ := json.Marshal(fields)
			p.Parameters = digest(canonicalJSON(parameters))
		}
		f.Profiles[itoa(id)] = p
	}
	rows.Close()
	rows, err = db.Query("SELECT id, profiles_json FROM groups")
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id int64
		var list string
		if err := rows.Scan(&id, &list); err != nil {
			rows.Close()
			return nil, err
		}
		var ids []int
		json.Unmarshal([]byte(list), &ids)
		f.Groups[itoa(id)] = ids
	}
	rows.Close()
	cols, err := strings1(db, "SELECT name FROM pragma_table_info('entity_ids')")
	if err != nil {
		return nil, err
	}
	for _, c := range cols {
		var n sql.NullInt64
		if err := db.QueryRow(`SELECT MAX("` + strings.ReplaceAll(c, `"`, `""`) + `") FROM entity_ids`).Scan(&n); err != nil {
			return nil, err
		}
		f.Counters[c] = n.Int64
	}
	return f, nil
}

func strings1(db *sql.DB, q string) ([]string, error) {
	rows, err := db.Query(q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	sort.Strings(out)
	return out, rows.Err()
}

// dumpFacts reads only the manifest of a Qt -dump-configs tree: the generated configs hold credentials.
func dumpFacts(dir string) (*DumpFacts, error) {
	data, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return nil, err
	}
	var m struct {
		Format   int `json:"format"`
		Profiles []struct {
			ID     int64           `json:"id"`
			Name   string          `json:"name"`
			Config json.RawMessage `json:"config"`
		} `json:"profiles"`
	}
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	if m.Format != 1 {
		return nil, errors.New("unknown dump format")
	}
	d := &DumpFacts{Format: m.Format, Profiles: map[string]string{}}
	for _, p := range m.Profiles {
		d.Profiles[itoa(p.ID)] = p.Name
		var c struct {
			Error any `json:"error"`
		}
		if json.Unmarshal(p.Config, &c) == nil && c.Error != nil {
			d.Errors++
		}
	}
	return d, nil
}
