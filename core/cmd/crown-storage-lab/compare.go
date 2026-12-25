package main

import (
	"fmt"
	"sort"
	"strings"
)

// Check is one verdict of compare.
type Check struct {
	Name string `json:"name"`
	OK   bool   `json:"ok"`
	Note string `json:"note,omitempty"`
}

type checks []Check

func (c *checks) add(name string, ok bool, format string, args ...any) {
	*c = append(*c, Check{Name: name, OK: ok, Note: fmt.Sprintf(format, args...)})
}

func (c checks) passed() bool {
	for _, x := range c {
		if !x.OK {
			return false
		}
	}
	return len(c) > 0
}

// compareUnchanged: nothing in the config dir changed between a and b (the lock file aside). Used while another
// owner holds the directory and for a blocked transfer.
func compareUnchanged(a, b *Report) checks {
	var c checks
	var diff []string
	for k := range union(a.Files, b.Files) {
		if a.Files[k] != b.Files[k] {
			diff = append(diff, k)
		}
	}
	sort.Strings(diff)
	c.add("files_unchanged", len(diff) == 0, "%s", strings.Join(diff, ", "))
	c.add("no_return_point", a.ReturnFiles == b.ReturnFiles, "%d -> %d", a.ReturnFiles, b.ReturnFiles)
	c.add("no_journal", !b.Journal, "")
	return c
}

// compareHandover: before is Qt's state before Go took over, after is Qt's state after Go's change and Qt's
// reopen; e is what Go changed.
func compareHandover(before, after *Report, e *EditReport, wantDump bool) checks {
	var c checks
	c.add("identity_hwid", before.HWID != "" && before.HWID == after.HWID, "present=%v", before.HWID != "")
	if before.DB == nil || after.DB == nil {
		c.add("database", false, "missing")
		return c
	}
	b, a := before.DB, after.DB
	c.add("integrity", a.Integrity == "ok", "%s", a.Integrity)
	c.add("identity_device_settings", b.Device == a.Device, "")
	devID, ok := b.Settings["device_id"]
	c.add("identity_device_id", !ok || a.Settings["device_id"] == devID, "present=%v", ok)
	// Unknown data Qt left: settings, columns, tables and crown.json keys Go does not know stay.
	// Qt rewrites some of its own values on every start: a changed value is listed, a lost key or a changed
	// unknown value fails.
	var lost, rewritten []string
	for k, v := range b.Settings {
		switch got, ok := a.Settings[k]; {
		case !ok || (k == "future_setting" && got != v):
			lost = append(lost, "setting "+k)
		case got != v:
			rewritten = append(rewritten, "setting "+k)
		}
	}
	for t := range b.Tables {
		if _, ok := a.Tables[t]; !ok {
			lost = append(lost, "table "+t)
		}
	}
	cols := map[string]bool{}
	for _, x := range a.ProfileColumns {
		cols[x] = true
	}
	for _, x := range b.ProfileColumns {
		if !cols[x] {
			lost = append(lost, "column profiles."+x)
		}
	}
	for k, v := range before.CrownJSON {
		switch got, ok := after.CrownJSON[k]; {
		case !ok || (k == "future_ui" && got != v):
			lost = append(lost, "crown.json "+k)
		case k != "traffic_mode" && got != v:
			rewritten = append(rewritten, "crown.json "+k)
		}
	}
	for path := range before.Files {
		if _, ok := after.Files[path]; !ok && !volatile(path) {
			lost = append(lost, "file "+path)
		}
	}
	sort.Strings(lost)
	c.add("kept_unknown_and_old", len(lost) == 0, "%s", strings.Join(lost, ", "))
	sort.Strings(rewritten)
	c.add("rewritten_by_qt_info", true, "%s", strings.Join(rewritten, ", "))
	_, future := b.Settings["future_setting"]
	_, futureUI := before.CrownJSON["future_ui"]
	c.add("fixture_has_unknown_data", future && futureUI, "")
	// Every profile Go did not edit comes back as it was.
	var changed []string
	for id, p := range b.Profiles {
		if id == itoa(e.Renamed) {
			continue
		}
		if a.Profiles[id] != p {
			changed = append(changed, id)
		}
	}
	sort.Strings(changed)
	c.add("other_profiles_kept", len(changed) == 0, "%s", strings.Join(changed, ", "))
	r, ok := a.Profiles[itoa(e.Renamed)]
	old := b.Profiles[itoa(e.Renamed)]
	c.add("edit_rename", ok && r.Name == e.RenamedTo && r.TagMatches && old.TagMatches &&
		r.Name != old.Name && r.Parameters != "" && r.Parameters == old.Parameters && r.Type == old.Type && r.GID == old.GID, "")
	n, ok := a.Profiles[itoa(e.Added)]
	c.add("edit_new_profile", ok && n.Name == newName && n.Type == "socks" && n.GID == e.AddedGroup, "id=%d", e.Added)
	c.add("edit_counter", a.Counters["profile_last_id"] >= e.Added, "%d", a.Counters["profile_last_id"])
	c.add("edit_group_list", contains(a.Groups[itoa(e.AddedGroup)], e.Added), "")
	c.add("edit_crown_json", after.CrownJSON["traffic_mode"] == digest([]byte(newTraffic)), "")
	c.add("return_plan_compatible", e.ReturnPlanOK, "%s", strings.Join(e.Incompatible, ", "))
	c.add("return_point_kept", e.ReturnHWID && after.ReturnFiles >= e.ReturnFiles, "%d files", after.ReturnFiles)
	c.add("no_journal", !after.Journal, "")
	if wantDump {
		d := after.Dump
		c.add("qt_dump_reads_edits", d != nil && d.Profiles[itoa(e.Renamed)] == e.RenamedTo && d.Profiles[itoa(e.Added)] == newName, "")
		if d != nil {
			var missing []string
			for id := range b.Profiles {
				if _, ok := d.Profiles[id]; !ok {
					missing = append(missing, id)
				}
			}
			sort.Strings(missing)
			c.add("qt_dump_lists_old_profiles", len(missing) == 0, "%s", strings.Join(missing, ", "))
		}
	}
	return c
}

// volatile files Qt itself may drop between runs.
func volatile(path string) bool {
	return strings.HasSuffix(path, "-wal") || strings.HasSuffix(path, "-shm") || strings.HasSuffix(path, "-journal") ||
		strings.HasPrefix(path, "logs/") || strings.HasPrefix(path, "temp/")
}

func union(a, b map[string]string) map[string]bool {
	out := map[string]bool{}
	for k := range a {
		out[k] = true
	}
	for k := range b {
		out[k] = true
	}
	return out
}

func contains(list []int, id int64) bool {
	for _, x := range list {
		if int64(x) == id {
			return true
		}
	}
	return false
}
