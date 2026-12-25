package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"

	"ThroneCore/crown/desktop/storage"
)

// The lab's change, the same on every case: rename the selected profile, add a new one to its group and change one
// crown.json field. Everything else must come back to Qt as it was.
const (
	renameSuffix = " · Go"
	newName      = "Из Go"
	newTraffic   = `"smart"`
)

// EditReport says what the change did, for compare: ids and names of the synthetic fixtures only.
type EditReport struct {
	Support      string   `json:"support"`
	Blocked      []string `json:"blocked,omitempty"` // finding codes when Begin refused
	ReturnFiles  int      `json:"return_files"`
	ReturnHWID   bool     `json:"return_hwid"`
	Renamed      int64    `json:"renamed"`
	RenamedTo    string   `json:"renamed_to"`
	Added        int64    `json:"added"`
	AddedGroup   int64    `json:"added_group"`
	ReturnPlanOK bool     `json:"return_plan_compatible"`
	Incompatible []string `json:"incompatible,omitempty"`
}

// labSupport is DefaultSupport plus chains and routes, as the storage tests use it: the fixtures have an active
// route with rules, which DefaultSupport blocks until Go applies routes.
func supportFor(name string) (storage.Support, error) {
	s := storage.DefaultSupport()
	switch name {
	case "default":
	case "lab":
		s.Chains, s.Routes = true, true
		// The lab only edits its marked synthetic copy. It never runs
		// the fixture's placeholder servers or unknown future options.
		s.CheckOutbound = func(_, _ string) bool { return true }
	default:
		return s, fmt.Errorf("unknown support %q", name)
	}
	return s, nil
}

// edit takes the data directory over from Qt, changes it and hands it back. work is outside the config dir.
func edit(config, work, supportName string) (*EditReport, error) {
	support, err := supportFor(supportName)
	if err != nil {
		return nil, err
	}
	rep := &EditReport{Support: supportName}
	s, err := storage.Open(config)
	if err != nil {
		return rep, err
	}
	defer s.Close()
	rp, pre, err := s.Begin(support)
	if errors.Is(err, storage.ErrBlocked) {
		if pre != nil {
			for _, f := range pre.Findings {
				if f.Severity == storage.Blocker {
					rep.Blocked = append(rep.Blocked, f.Code)
				}
			}
			if pre.DB != nil {
				for _, f := range pre.DB.Findings {
					if f.Severity == storage.Blocker {
						rep.Blocked = append(rep.Blocked, f.Code)
					}
				}
			}
		}
		return rep, err
	}
	if err != nil {
		return rep, err
	}
	rep.ReturnFiles = len(rp.Files)
	_, rep.ReturnHWID = rp.Files["hwid"]
	snap, _, err := s.Snapshot(work, support)
	if err != nil {
		return rep, err
	}
	if err := changeCopy(snap.Path, rep); err != nil {
		return rep, err
	}
	update := []byte(`{"traffic_mode":` + newTraffic + `}`)
	if err := s.ReplaceDatabase(snap, snap.Path, map[string][]byte{"crown.json": update}, support); err != nil {
		return rep, err
	}
	plan, err := s.PlanReturn(rp, work)
	if err != nil {
		return rep, err
	}
	rep.ReturnPlanOK, rep.Incompatible = plan.Compatible, plan.Incompatible
	return rep, nil
}

func changeCopy(path string, rep *EditReport) error {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var selected string
	if err := tx.QueryRow("SELECT value FROM settings WHERE key='remember_id'").Scan(&selected); err != nil {
		return fmt.Errorf("no selected profile: %w", err)
	}
	id, err := strconv.ParseInt(selected, 10, 64)
	if err != nil {
		return err
	}
	var name string
	if err := tx.QueryRow("SELECT COALESCE(name,''), gid FROM profiles WHERE id=?", id).Scan(&name, &rep.AddedGroup); err != nil {
		return fmt.Errorf("selected profile %d: %w", id, err)
	}
	rep.Renamed, rep.RenamedTo = id, name+renameSuffix
	// Qt's ProfileName reads DisplayName from the outbound. Keep the
	// display tag and the database name in sync in the same transaction.
	result, err := tx.Exec(`UPDATE profiles SET name=?, outbound_json=json_set(outbound_json,'$.tag',?)
		WHERE id=? AND type='shadowsocks' AND json_extract(outbound_json,'$.tag')=?`, rep.RenamedTo, rep.RenamedTo, id, name)
	if err != nil {
		return err
	}
	if changed, err := result.RowsAffected(); err != nil || changed != 1 {
		return errors.New("fixture is not a named Shadowsocks outbound")
	}
	var last, top int64
	if err := tx.QueryRow("SELECT COALESCE(MAX(profile_last_id),0) FROM entity_ids").Scan(&last); err != nil {
		return err
	}
	if err := tx.QueryRow("SELECT COALESCE(MAX(id),0) FROM profiles").Scan(&top); err != nil {
		return err
	}
	rep.Added = max(last, top) + 1
	ob, _ := json.Marshal(map[string]any{"type": "socks", "tag": newName, "server": "127.0.0.1", "server_port": 1080})
	if _, err := tx.Exec("INSERT INTO profiles (id,type,name,gid,outbound_json) VALUES (?,?,?,?,?)",
		rep.Added, "socks", newName, rep.AddedGroup, string(ob)); err != nil {
		return err
	}
	if _, err := tx.Exec("UPDATE entity_ids SET profile_last_id=?", rep.Added); err != nil {
		return err
	}
	var list string
	if err := tx.QueryRow("SELECT profiles_json FROM groups WHERE id=?", rep.AddedGroup).Scan(&list); err != nil {
		return err
	}
	var ids []int64
	if err := json.Unmarshal([]byte(list), &ids); err != nil {
		return err
	}
	out, _ := json.Marshal(append(ids, rep.Added))
	if _, err := tx.Exec("UPDATE groups SET profiles_json=? WHERE id=?", string(out), rep.AddedGroup); err != nil {
		return err
	}
	return tx.Commit()
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func writeJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	// O_EXCL: an evidence file is never overwritten.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(data, '\n')); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
