package storage

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"unicode/utf8"
)

const crownSettings = "crown.json"

func readCrownSettings(dir string) ([]byte, error) {
	path := filepath.Join(dir, crownSettings)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, ErrLinkEscape
	}
	if info.Size() > MaxArchiveSize {
		return nil, ErrThrnTooLarge
	}
	return os.ReadFile(path)
}

// Unmarshalling straight into a map would silently discard a duplicate
// connection_method and could select a different network mode.
func decodeCrownSettings(data []byte) (map[string]json.RawMessage, error) {
	invalid := errors.New("storage: invalid crown.json")
	if !utf8.Valid(data) || !json.Valid(data) {
		return nil, invalid
	}
	d := json.NewDecoder(bytes.NewReader(data))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return nil, invalid
	}
	values := make(map[string]json.RawMessage)
	for d.More() {
		t, err := d.Token()
		key, ok := t.(string)
		if err != nil || !ok || values[key] != nil {
			return nil, invalid
		}
		var value json.RawMessage
		if d.Decode(&value) != nil {
			return nil, invalid
		}
		values[key] = value
	}
	return values, nil
}

// As in CrownSettings::forBackup and restoreBackup, the selected connection
// method belongs to the device even if an old archive contains it.
func portableSettings(data []byte) ([]byte, error) {
	values, err := decodeCrownSettings(data)
	if err != nil {
		return nil, err
	}
	delete(values, "connection_method")
	return json.Marshal(values)
}

// Keep the exception private. A Support returned to a caller could be
// reused with ReplaceDatabase or RestoreArchive.
func qtChoiceSupport(data []byte) Support {
	s := DefaultSupport()
	fields, err := decodeCrownSettings(data)
	if err == nil && string(fields["traffic_mode"]) == `"auto"` && string(fields["connection_method"]) == `"proxy_only"` {
		s.qtAuto = data
	}
	return s
}

// PreflightQtChoice checks a detached selection without opening a session.
func PreflightQtChoice(dir, work string) (*PreflightReport, error) {
	data, err := readCrownSettings(dir)
	if err != nil {
		return nil, err
	}
	return Preflight(dir, work, qtChoiceSupport(data))
}

// BeginQtChoice repeats the check under the owner lock before making a point.
func (s *Session) BeginQtChoice() (*ReturnPoint, *PreflightReport, error) {
	if err := RequireHeld(s.Lock, s.ConfigDir); err != nil {
		return nil, nil, err
	}
	data, err := readCrownSettings(s.ConfigDir)
	if err != nil {
		return nil, nil, err
	}
	return s.Begin(qtChoiceSupport(data))
}

// SnapshotQtChoice binds the wizard's catalog and route proof to the same preferences.
func (s *Session) SnapshotQtChoice(dir string, prefs []byte) (*Snapshot, *DBReport, error) {
	return s.Snapshot(dir, qtChoiceSupport(prefs))
}

// Qt stores the preferred connection method separately from its live
// switches in the database. Neither may silently choose a different mode.
func (s Support) settingsBlocker(data []byte, existingDB bool) *Finding {
	var values map[string]json.RawMessage
	var err error
	if data != nil {
		values, err = decodeCrownSettings(data)
	}
	if err != nil {
		return &Finding{Blocker, "crown_settings", "the Crown settings cannot be read"}
	}
	if raw, ok := values["connection_method"]; ok {
		var method string
		if json.Unmarshal(raw, &method) != nil || !(method == "proxy_only" || method == "tun" && s.TUN || method == "proxy" && s.SystemProxy) {
			return &Finding{Blocker, "connection_method", "the saved connection method cannot be reproduced"}
		}
	} else if existingDB && !s.TUN {
		// ConnectionMethod::Current chooses TUN for an unset preference.
		return &Finding{Blocker, "connection_method", "the default TUN connection method cannot be reproduced"}
	}
	if s.qtAuto != nil {
		if !existingDB || !bytes.Equal(data, s.qtAuto) {
			return &Finding{Blocker, "traffic_mode", "the Auto preferences changed or have no database"}
		}
		// ValidateDatabase must also reproduce the managed route.
		return nil
	}
	if raw, ok := values["traffic_mode"]; ok {
		var mode string
		if json.Unmarshal(raw, &mode) != nil || mode != "custom" && (!s.Routes || mode != "auto" && mode != "smart" && mode != "whitelist") {
			return &Finding{Blocker, "traffic_mode", "the saved traffic mode cannot be reproduced"}
		}
	}
	return nil
}

// Like CrownSettings::restoreBackup, preserve absence as well as a local value.
func returnCrownJSON(saved, current []byte) ([]byte, error) {
	values, err := decodeCrownSettings(saved)
	if err != nil {
		return nil, err
	}
	delete(values, "connection_method")
	if current != nil {
		now, err := decodeCrownSettings(current)
		if err != nil {
			return nil, err
		}
		if method, ok := now["connection_method"]; ok {
			var value string
			if json.Unmarshal(method, &value) != nil || value != "proxy" && value != "proxy_only" && value != "tun" {
				return nil, ErrConflict
			}
			values["connection_method"] = method
		}
	}
	return json.MarshalIndent(values, "", "    ")
}

// ChangeReturnChoice commits a single owner-authorized server selection.
// Keep the original database untouched. In particular, never attach Simple
// tables to it. The catalog authorizer only sees a disposable read-only copy.
func (s *Session) ChangeReturnChoice(ctx context.Context, rp *ReturnPoint, previous, target int64, authorize func(*sql.DB, []byte) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if authorize == nil || previous == target || previous <= 0 || target <= 0 || previous >= 1<<31 || target >= 1<<31 {
		return ErrConflict
	}
	if err := s.verifyReturnPoint(rp); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "crown-return-choice-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	before, err := readCrownSettings(s.ConfigDir)
	if err != nil {
		return err
	}
	support := qtChoiceSupport(before)
	snap, rep, err := s.Snapshot(tmp, support)
	if err != nil {
		return err
	}
	if rep.Blocked() || rep.Integrity != "ok" {
		return ErrBlocked
	}
	// The JSON choice cannot redirect a separately remembered Qt launch.
	if raw, ok := rep.Settings["remember_enable"]; ok {
		on, known := parseQtBool(raw)
		if !known || on && rep.ActiveProfile >= 0 {
			return ErrBlocked
		}
	}
	after, err := changeServerChoice(before, previous, target)
	if err != nil {
		return err
	}
	// The same numeric ID may have been reassigned after the point
	// was made. Check both ends of the requested transition.
	origin, err := s.copyReturnDB(rp, tmp)
	if err != nil {
		return err
	}
	db, err := openSQLite(snap.Path)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, "ATTACH DATABASE ? AS original", origin)
	if err == nil {
		_, err = db.ExecContext(ctx, "PRAGMA query_only=ON")
	}
	if err == nil {
		var matches int
		err = db.QueryRowContext(ctx, `SELECT count(*) FROM main.profiles a
 JOIN original.profiles b ON a.id=b.id
 WHERE a.id IN (?,?) AND a.name COLLATE BINARY IS b.name AND `+sameReturnProfile, previous, target).Scan(&matches)
		if err == nil && matches != 2 {
			err = ErrConflict
		}
	}
	if err == nil && support.qtAuto != nil {
		id, parseErr := strconv.ParseInt(rep.Settings["current_route_id"], 10, 32)
		if parseErr != nil || !validQtAuto(ctx, db, after, id) {
			err = ErrBlocked
		}
	}
	if err == nil {
		err = authorize(db, bytes.Clone(before))
	}
	if closeErr := db.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err := s.verifyReturnPoint(rp); err != nil {
		return err
	}
	if err := s.checkSources(snap); err != nil {
		return err
	}
	if now, err := readCrownSettings(s.ConfigDir); err != nil || !bytes.Equal(now, before) {
		return ErrConflict
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return CommitFiles(s.Lock, s.ConfigDir, map[string][]byte{crownSettings: after})
}

// Keep every other byte, including nested lookalikes, unknown keys and
// numbers with more precision than a float64 can represent.
func changeServerChoice(raw []byte, previous, target int64) ([]byte, error) {
	fields, err := decodeCrownSettings(raw)
	if err != nil {
		return nil, err
	}
	mode := string(fields["traffic_mode"])
	if string(fields["connection_method"]) != `"proxy_only"` || mode != `"custom"` && mode != `"auto"` {
		return nil, ErrBlocked
	}
	encode := func(id int64) string { return `"server:` + strconv.FormatInt(id, 10) + `"` }
	if string(fields["server_choice"]) != encode(previous) {
		return nil, ErrConflict
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if _, err := dec.Token(); err != nil {
		return nil, ErrConflict
	}
	for dec.More() {
		k, err := dec.Token()
		var value json.RawMessage
		if err != nil || dec.Decode(&value) != nil {
			return nil, ErrConflict
		}
		if k == "server_choice" {
			end := int(dec.InputOffset())
			updated := bytes.Clone(raw[:end-len(value)])
			updated = append(updated, encode(target)...)
			updated = append(updated, raw[end:]...)
			if int64(len(updated)) > MaxArchiveSize {
				return nil, ErrThrnTooLarge
			}
			return updated, nil
		}
	}
	return nil, ErrConflict
}
