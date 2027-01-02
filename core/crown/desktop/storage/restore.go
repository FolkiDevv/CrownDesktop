package storage

import (
	"bytes"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"ThroneCore/crown/launchplan"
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
		backup, err := ValidateDatabase(bak, Support{})
		if err != nil || backup.Integrity != "ok" {
			return fmt.Errorf("The backup's database is damaged: %v", errOr(err, backup))
		}
		base, current, err := s.Snapshot(tmp, support)
		if err != nil {
			return err
		}
		if err := restoreSelective(base.Path, bak, parts, current, backup); err != nil {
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

func restoreSelective(mainPath, bakPath string, parts Parts, main, bak *DBReport) error {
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
	// Both reports describe the private copies opened above. A selected part may
	// lack a table in an older archive or on this host.
	canCopy := func(t string) bool { return main.Tables[t] != nil && bak.Tables[t] != nil }
	keep := append([]string{}, DeviceSettingKeys...)
	profilesReplaced := parts.Profiles && canCopy("profiles")
	groupsReplaced := parts.Profiles && canCopy("groups")
	routesReplaced := parts.Routes && canCopy("route_profiles")
	settingsReplaced := parts.Settings && canCopy("settings")
	otpReplaced := parts.OTP && canCopy("otp_profiles")
	// Clearing a local resume target must not mask a missing active dependency.
	if profilesReplaced && !settingsReplaced && main.ActiveProfile >= 0 {
		for _, f := range main.Findings {
			if f.Code == "active_missing" {
				return fmt.Errorf("%w: %s", ErrBlocked, f.Detail)
			}
		}
	}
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
		if !canCopy(t) {
			return nil
		}
		var list, conditions []string
		for _, c := range bak.Tables[t] {
			col := quoteIdent(c)
			if main.has(t, c) {
				list = append(list, col)
			} else if t == "route_rules" {
				// Dropping just the condition could turn a narrow rule into a catch-all.
				conditions = append(conditions, "("+col+" IS NULL OR "+col+" IN ('', '[]', 0, '0'))")
			}
		}
		if len(list) == 0 {
			return fmt.Errorf("%w: no compatible columns", ErrBlocked)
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
		if len(conditions) > 0 {
			filter := strings.Join(conditions, " AND ")
			var skipped bool
			if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM bak.route_rules WHERE NOT (" + filter + "))").Scan(&skipped); err != nil {
				return err
			}
			if skipped {
				where = " WHERE " + filter
				for i, col := range list {
					if col == `"rule_order"` {
						list[i] = "ROW_NUMBER() OVER (PARTITION BY route_profile_id ORDER BY rule_order) - 1"
					}
				}
			}
		}
		_, err := tx.Exec("INSERT INTO main."+quoteIdent(t)+" ("+cl+") SELECT "+strings.Join(list, ",")+" FROM bak."+quoteIdent(t)+where, args...)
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
	if parts.Settings && bak.Tables["markers"] == nil && main.Tables["markers"] != nil {
		if _, err := tx.Exec("DELETE FROM main.markers"); err != nil {
			return err
		}
	}
	if profilesReplaced != otpReplaced && main.has("profiles", "outbound_json") {
		if err := checkPartialOTP(tx); err != nil {
			return err
		}
	}
	// Group route overrides point into the routes part: restored apart, they would name unrelated rows.
	if groupsReplaced != routesReplaced {
		for _, ref := range [][2]string{{"groups", "route_id"}, {"route_profiles", "source_gid"}} {
			if main.has(ref[0], ref[1]) {
				if _, err := tx.Exec("UPDATE main." + ref[0] + " SET " + ref[1] + " = -1"); err != nil {
					return err
				}
			}
		}
	}
	if main.Tables["settings"] != nil {
		if err := restoreSelections(tx, main, profilesReplaced && !settingsReplaced,
			groupsReplaced && !settingsReplaced, routesReplaced && !settingsReplaced); err != nil {
			return err
		}
	}
	for _, c := range entityCounters {
		if main.has("entity_ids", c[0]) && main.has(c[1], "id") {
			q := "UPDATE main.entity_ids SET " + c[0] + " = MAX(" + c[0] + ", (SELECT COALESCE(MAX(id),0) FROM main." + c[1] + "))"
			if _, err := tx.Exec(q); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

// An ID kept on this device is stale when its table was replaced, even if the
// same number exists in the backup. Qt leaves a missing resume target unset.
func restoreSelections(tx *sql.Tx, main *DBReport, profileStale, groupStale, routeStale bool) error {
	if main.has("profiles", "id") {
		const noProfileID = -1919 // Configs::NoProfileId
		if _, err := tx.Exec(`UPDATE main.settings SET value=? WHERE key='remember_id'
			AND CAST(value AS INTEGER) >= 0 AND (? OR NOT EXISTS
				(SELECT 1 FROM main.profiles WHERE id=settings.value))`, noProfileID, profileStale); err != nil {
			return err
		}
	}
	// Missing group and route rows also need a default, but only when one exists.
	fix := func(key, table string, stale bool, first string) error {
		if !main.has(table, "id") {
			return nil
		}
		_, err := tx.Exec(`INSERT OR REPLACE INTO main.settings(key,value)
			SELECT ?, id FROM (`+first+`) WHERE id IS NOT NULL AND (? OR NOT EXISTS
				(SELECT 1 FROM main.settings s JOIN main.`+table+` t ON t.id=s.value WHERE s.key=?))`, key, stale, key)
		return err
	}
	firstGroup := "SELECT MIN(id) AS id FROM main.groups"
	if main.has("groups_order", "display_order") {
		firstGroup = `SELECT COALESCE((SELECT g.id FROM main.groups_order o JOIN main.groups g
			ON g.id=o.group_id ORDER BY o.display_order LIMIT 1), MIN(id)) AS id FROM main.groups`
	}
	if err := fix("current_group", "groups", groupStale, firstGroup); err != nil {
		return err
	}
	return fix("current_route_id", "route_profiles", routeStale, "SELECT MIN(id) AS id FROM main.route_profiles")
}

// When just one side was copied, neither an imported profile nor a local
// profile may adopt the other database's OTP entry. Refuse the whole change
// instead of rewriting credentials or leaving a link for a future ID to fill.
func checkPartialOTP(tx *sql.Tx) error {
	// A SQLite text predicate would miss a Qt protocol stored as a BLOB.
	rows, err := tx.Query(`SELECT type, outbound_json FROM main.profiles`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var typ sql.NullString
		var raw []byte
		if err := rows.Scan(&typ, &raw); err != nil {
			return err
		}
		if id, _ := launchplan.Canonical(typ.String); id != "openvpn" && id != "openconnect" {
			continue
		}
		var profile struct {
			ID int32 `json:"otp_profile_id"`
		}
		profile.ID = -1
		if json.Unmarshal(raw, &profile) != nil || profile.ID >= 0 {
			return fmt.Errorf("%w: restore linked profiles and OTP entries together", ErrBlocked)
		}
	}
	return rows.Err()
}
