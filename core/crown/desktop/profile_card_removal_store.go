package desktop

import (
	"context"
	"database/sql"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"strconv"

	"ThroneCore/crown/desktop/catalog"
	"ThroneCore/crown/subscription"
)

func personalHandle(id int64) string {
	return serverID("profile:"+strconv.FormatInt(id, 10), 0)
}

// Reject copies and schemas that can carry dependencies we cannot inspect.
// An installation made by freshSource has no OTP, credential, chain, route
// endpoint or selector bindings. Verify that inside the write transaction,
// including archived groups which are absent from the visible catalog.
func independentLibrary(ctx context.Context, tx *sql.Tx, state *subscription.State, prefs []byte) bool {
	var safe bool
	if tx.QueryRowContext(ctx, `SELECT
 (SELECT application_id FROM pragma_application_id)=0x43524e31
 AND (SELECT user_version FROM pragma_user_version)=1
 AND NOT EXISTS(SELECT 1 FROM sqlite_schema WHERE type IN ('trigger','view') OR
   (tbl_name='crown_hotkeys' AND sql IS NOT ?) OR
   (tbl_name='crown_updates' AND sql IS NOT ?) OR
   (type='table' AND name NOT IN ('crown_library','crown_records','crown_startup','crown_interface','crown_card_names','crown_hotkeys','crown_updates')
    AND instr(?,sql||';')=0))
 AND NOT EXISTS(SELECT 1 FROM sqlite_schema s, pragma_foreign_key_list(s.name) f
   WHERE s.type='table' AND f."table"='profiles' COLLATE NOCASE)
 AND NOT EXISTS(SELECT 1 FROM sqlite_schema s, pragma_table_xinfo(s.name) c
   WHERE s.type='table' AND s.name LIKE 'crown_%' AND NOT CASE s.name
    WHEN 'crown_library' THEN c.name IN ('id','revision','prefs')
    WHEN 'crown_records' THEN c.name IN ('id','records')
    WHEN 'crown_startup' THEN c.name IN ('id','connect')
    WHEN 'crown_interface' THEN c.name IN ('id','language','theme','onboarded','refresh_hours')
    WHEN 'crown_hotkeys' THEN c.name IN ('id','revision','show_key','toggle_key')
    WHEN 'crown_updates' THEN c.name IN ('id','revision','automatic','wifi','preview')
    WHEN 'crown_card_names' THEN c.name IN ('handle','label') END)
 AND NOT EXISTS(SELECT 1 FROM settings WHERE key NOT IN ('inbound_socks_port','inbound_address','current_route_id'))
 AND NOT EXISTS(SELECT 1 FROM groups WHERE front_proxy_id<>-1 OR landing_proxy_id<>-1 OR route_id<>-1)
 AND NOT EXISTS(SELECT 1 FROM route_profiles WHERE default_outbound_id<>-1 OR is_raw<>0 OR is_remote<>0
   OR trim(endpoint_profile_ids)<>'[]' OR trim(inner_hop_endpoint_ids)<>'[]')
 AND NOT EXISTS(SELECT 1 FROM route_rules)
 AND (SELECT count(*) FROM groups)=?
 AND (SELECT count(*) FROM groups_order)=?`,
		"CREATE TABLE "+hotkeyTable, "CREATE TABLE "+updateTable, freshSchema, len(state.Groups), len(state.Groups)).Scan(&safe) != nil || !safe {
		return false
	}
	var fields map[string]json.RawMessage
	if jsonv2.Unmarshal(prefs, &fields) != nil {
		return false
	}
	for key := range fields {
		switch key {
		case "server_choice", "connection_method", "traffic_mode", "simple_routing", "simple_protection", "auto_learning":
		default:
			return false
		}
	}
	type expected struct {
		group  int64
		record *subscription.Record
	}
	want := make(map[int64]expected)
	for i := range state.Groups {
		g := &state.Groups[i]
		var order []int64
		var encoded []byte
		if tx.QueryRowContext(ctx, `SELECT profiles_json FROM groups JOIN groups_order ON group_id=id
 WHERE id=? AND url=? AND name=? AND archive IN (0,1) AND (url<>'' OR archive=0)`, g.ID, g.URL, g.Name).Scan(&encoded) != nil ||
			jsonv2.Unmarshal(encoded, &order) != nil || len(order) != len(g.Records) {
			return false
		}
		if _, ok := g.Record(g.Selected); g.Selected != 0 && !ok {
			return false
		}
		for j := range g.Records {
			r := &g.Records[j]
			if order[j] != r.ID {
				return false
			}
			want[r.ID] = expected{g.ID, r}
		}
	}
	rows, err := tx.QueryContext(ctx, "SELECT id,gid,type,name,outbound_json FROM profiles")
	if err != nil {
		return false
	}
	defer rows.Close()
	for rows.Next() {
		var id, gid int64
		var kind, name, raw string
		if rows.Scan(&id, &gid, &kind, &name, &raw) != nil {
			return false
		}
		item, ok := want[id]
		if !ok || item.group != gid || item.record.Name != name {
			return false
		}
		typ, projection, _ := catalog.ImportedOutbound(item.record.Entry)
		if kind != typ || raw != projection {
			return false
		}
		delete(want, id)
	}
	return rows.Err() == nil && len(want) == 0
}

func startupDisconnected(ctx context.Context, tx *sql.Tx) bool {
	var exists bool
	if tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='crown_startup')").Scan(&exists) != nil {
		return false
	}
	var enabled int
	return !exists || tx.QueryRowContext(ctx, "SELECT connect FROM crown_startup WHERE id=1").Scan(&enabled) == nil && enabled == 0
}

func deletePersonalRow(ctx context.Context, tx *sql.Tx, group int64, record subscription.Record) (string, error) {
	var hasNames bool
	if tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='crown_card_names')").Scan(&hasNames) != nil {
		return "", errProfileData
	}
	var alias string
	if hasNames {
		key := personalHandle(record.ID)
		err := tx.QueryRowContext(ctx, "SELECT label FROM crown_card_names WHERE handle=?", key).Scan(&alias)
		if !errors.Is(err, sql.ErrNoRows) && (err != nil || !cardName(alias) ||
			!changedOne(tx.ExecContext(ctx, "DELETE FROM crown_card_names WHERE handle=? AND label=?", key, alias))) {
			return "", errProfileData
		}
	}
	if !changedOne(tx.ExecContext(ctx, "DELETE FROM profiles WHERE id=? AND gid=? AND test_country IS NULL", record.ID, group)) {
		return "", errRemovalDependency
	}
	return alias, nil
}

func restorePersonalRow(ctx context.Context, tx *sql.Tx, group int64, record subscription.Record, alias string) bool {
	kind, raw, ok := catalog.ImportedOutbound(record.Entry)
	if !ok || !changedOne(tx.ExecContext(ctx, "INSERT INTO profiles(id,gid,name,type,outbound_json) VALUES(?,?,?,?,?)",
		record.ID, group, record.Name, kind, raw)) {
		return false
	}
	return alias == "" || cardName(alias) && changedOne(tx.ExecContext(ctx,
		"INSERT INTO crown_card_names(handle,label) VALUES(?,?)", personalHandle(record.ID), alias))
}
