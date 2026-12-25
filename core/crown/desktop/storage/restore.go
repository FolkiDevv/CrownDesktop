package storage

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// RestoreArchive applies parts of a THRN archive to crown.db as Database::restoreSelective does: the archive's
// database is checked first, device settings and ids that stay with this host are kept, ID counters stay ahead of
// restored rows, and the result goes in through the journal. Nothing is sent and no network is touched.
//
// support is what Go runs: a restore that makes an unsupported profile, route or setting active is refused.
func (s *Session) RestoreArchive(archive []byte, parts Parts, workDir string, support Support) error {
	if err := RequireHeld(s.Lock, s.ConfigDir); err != nil {
		return err
	}
	a, err := ReadArchive(bytes.NewReader(archive))
	if err != nil {
		return err
	}
	if !parts.Any() {
		return errors.New("Select at least one part to restore.")
	}
	avail := a.Parts()
	if (parts.Profiles && !avail.Profiles) || (parts.Routes && !avail.Routes) || (parts.Settings && !avail.Settings) ||
		(parts.OTP && !avail.OTP) || (parts.IPLists && !avail.IPLists) || (parts.Icons && !avail.Icons) {
		return errors.New("storage: the backup does not contain every part asked for")
	}
	tmp, err := os.MkdirTemp(workDir, "crown-restore-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	files := map[string][]byte{}
	if parts.AnyDB() {
		bak := filepath.Join(tmp, "archive.db")
		if err := os.WriteFile(bak, a.Files["database"], 0o600); err != nil {
			return err
		}
		if rep, err := ValidateDatabase(bak, Support{}); err != nil || rep.Integrity != "ok" {
			return fmt.Errorf("The backup's database is damaged: %v", errOr(err, rep))
		}
		base, _, err := s.Snapshot(tmp, support)
		if err != nil {
			return err
		}
		if err := restoreSelective(base.Path, bak, parts); err != nil {
			return err
		}
		if parts.Icons {
			files = archiveIcons(a)
		}
		if data, ok := a.Files[crownSettings]; ok && parts.Settings {
			if files[crownSettings], err = portableSettings(data); err != nil {
				return err
			}
		}
		return s.replaceDatabase(base, base.Path, files, support, conservation{profiles: parts.Profiles})
	}
	files = archiveIcons(a)
	if len(files) == 0 {
		return errors.New("storage: the backup holds no icon this version restores")
	}
	return CommitFiles(s.Lock, s.ConfigDir, files)
}

// archiveIcons takes the icons Qt would restore: Qt's own names only, never a path (BackupArchive.cpp).
func archiveIcons(a *Archive) map[string][]byte {
	files := map[string][]byte{}
	for k, v := range a.Files {
		if name, ok := strings.CutPrefix(k, "icons/"); ok && qtIcon(name) {
			files["icons/"+name] = v
		}
	}
	return files
}

func errOr(err error, rep *DBReport) string {
	if err != nil {
		return err.Error()
	}
	return rep.Integrity
}

func restoreSelective(mainPath, bakPath string, parts Parts) error {
	db, err := openSQLite(mainPath)
	if err != nil {
		return err
	}
	defer db.Close()
	if _, err := db.Exec("ATTACH DATABASE ? AS bak", bakPath); err != nil {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	tableIn := func(schema, t string) bool {
		var n int
		tx.QueryRow("SELECT COUNT(*) FROM "+schema+".sqlite_master WHERE type='table' AND name=?", t).Scan(&n)
		return n > 0
	}
	cols := func(schema, t string) []string {
		rows, err := tx.Query("SELECT name FROM pragma_table_info(?, ?)", t, schema)
		if err != nil {
			return nil
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var c string
			rows.Scan(&c)
			out = append(out, c)
		}
		return out
	}
	keep := append([]string{}, DeviceSettingKeys...)
	replaced := func(on bool, t string) bool { return on && tableIn("main", t) && tableIn("bak", t) }
	profilesReplaced, groupsReplaced := replaced(parts.Profiles, "profiles"), replaced(parts.Profiles, "groups")
	routesReplaced := replaced(parts.Routes, "route_profiles")
	if !profilesReplaced {
		keep = append(keep, "remember_id")
	}
	if !groupsReplaced {
		keep = append(keep, "current_group")
	}
	if !routesReplaced {
		keep = append(keep, "current_route_id")
	}
	copyTable := func(t string, keepKeys []string) error {
		if !tableIn("main", t) || !tableIn("bak", t) {
			return nil
		}
		bakCols := map[string]bool{}
		for _, c := range cols("bak", t) {
			bakCols[c] = true
		}
		var list []string
		for _, c := range cols("main", t) {
			if bakCols[c] {
				list = append(list, quoteIdent(c))
			}
		}
		if len(list) == 0 {
			return nil
		}
		where, args := "", []any{}
		if len(keepKeys) > 0 {
			where = " WHERE \"key\" NOT IN (?" + strings.Repeat(",?", len(keepKeys)-1) + ")"
			for _, k := range keepKeys {
				args = append(args, k)
			}
		}
		if _, err := tx.Exec("DELETE FROM main."+quoteIdent(t)+where, args...); err != nil {
			return err
		}
		cl := strings.Join(list, ",")
		_, err := tx.Exec("INSERT INTO main."+quoteIdent(t)+" ("+cl+") SELECT "+cl+" FROM bak."+quoteIdent(t)+where, args...)
		return err
	}
	for name, tables := range partTables {
		if !partOn(parts, name) {
			continue
		}
		for _, t := range tables {
			var kk []string
			if t == "settings" {
				kk = keep
			}
			if err := copyTable(t, kk); err != nil {
				return fmt.Errorf("restore %s: %w", t, err)
			}
		}
	}
	// Group route overrides point into the routes part: restored apart, they would name unrelated rows.
	if groupsReplaced != routesReplaced {
		tx.Exec("UPDATE main.groups SET route_id = -1")
		tx.Exec("UPDATE main.route_profiles SET source_gid = -1")
	}
	// An active id that no longer resolves falls back as Qt's restore does.
	fix := func(key, table, fallback string) {
		var v sql.NullString
		tx.QueryRow("SELECT value FROM main.settings WHERE key=?", key).Scan(&v)
		var n int
		tx.QueryRow("SELECT COUNT(*) FROM main."+table+" WHERE id = CAST(? AS INTEGER)", v.String).Scan(&n)
		if n == 0 && v.Valid {
			tx.Exec("INSERT OR REPLACE INTO main.settings (key,value) VALUES (?, COALESCE(("+fallback+"),'-1'))", key)
		}
	}
	if tableIn("main", "settings") {
		fix("remember_id", "profiles", "SELECT '-1'")
		fix("current_group", "groups", "SELECT CAST(MIN(id) AS TEXT) FROM main.groups")
		fix("current_route_id", "route_profiles", "SELECT CAST(MIN(id) AS TEXT) FROM main.route_profiles")
	}
	for _, c := range entityCounters {
		if tableIn("main", "entity_ids") && tableIn("main", c[1]) {
			q := "UPDATE main.entity_ids SET " + c[0] + " = MAX(" + c[0] + ", (SELECT COALESCE(MAX(id),0) FROM main." + c[1] + "))"
			if _, err := tx.Exec(q); err != nil && !strings.Contains(err.Error(), "no such column") {
				return err
			}
		}
	}
	return tx.Commit()
}
