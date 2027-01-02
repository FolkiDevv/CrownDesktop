package desktop

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"slices"
	"strconv"
	"unicode/utf8"

	"ThroneCore/crown/desktop/catalog"
	"ThroneCore/crown/desktop/routing"
	"ThroneCore/crown/subscription"
	"ThroneCore/crown/telemetry/remote"
)

// The owner supplies the authorized subscription and checks the revision,
// preferences and records digest in this same transaction. Only the normal
// profile writer can commit the resulting change.
func (list profileList) remoteSelection(ctx context.Context, tx *sql.Tx, group int64, target *remote.Server) (profileChange, bool, error) {
	var zero profileChange
	if err := ctx.Err(); err != nil {
		return zero, false, err
	}
	if tx == nil || group <= 0 || target == nil || target.Auto != (target.Name == "") || !utf8.ValidString(target.Name) {
		return zero, false, catalog.ErrUnsupported
	}

	// Own in subscription.State means a personal import with no provider.
	// An approved provider must still own the same live, ordered group.
	var prefs, records, order []byte
	var url string
	var ids []int64
	var state subscription.State
	if tx.QueryRowContext(ctx, `SELECT l.prefs,r.records,g.url,g.profiles_json
 FROM crown_library l JOIN crown_records r USING(id) JOIN groups g ON g.id=?
 JOIN groups_order t ON t.group_id=g.id WHERE l.id=1 AND g.archive=0 AND g.url<>''`, group).
		Scan(&prefs, &records, &url, &order) != nil || json.Unmarshal(records, &state) != nil ||
		!validLibrary(state) || json.Unmarshal(order, &ids) != nil {
		return zero, false, catalog.ErrChanged
	}
	g := state.Group(group)
	if g == nil || g.Own || g.URL != url || len(ids) == 0 || len(ids) != len(g.Records) {
		return zero, false, catalog.ErrChanged
	}
	var id int64
	for i, record := range g.Records {
		if record.ID != ids[i] {
			return zero, false, catalog.ErrChanged
		}
		if !target.Auto && record.Name == target.Name {
			if id != 0 || !remote.ServerNameValid(target.Name, map[string]bool{record.Name: true}) {
				return zero, false, catalog.ErrUnsupported
			}
			id = record.ID
		}
	}

	if !target.Auto && id == 0 {
		return zero, false, catalog.ErrUnsupported
	}

	// A stale catalog must not resolve a name onto a reused ID or let Auto
	// silently change its membership. Recheck availability in the transaction.
	v, err := catalog.FromQt(ctx, tx, prefs, nil)
	old := list.view
	if err != nil || list.port == 0 || v.Selection != old.Selection || v.Selection.Lost != "" ||
		v.Routes != old.Routes || v.Mode != old.Mode || !slices.Equal(v.Servers.Subscriptions, old.Servers.Subscriptions) ||
		!slices.Equal(v.Servers.Own, old.Servers.Own) || !slices.Equal(v.Servers.Unavailable, old.Servers.Unavailable) {
		return zero, false, catalog.ErrChanged
	}
	if err := ctx.Err(); err != nil {
		return zero, false, err
	}
	if target.Auto {
		auto := routing.AutoChoice()
		choice, ok := list.choices[serverID("managed:"+auto.Encode(), 0)]
		if !ok || choice != auto || !slices.ContainsFunc(v.Servers.Subscriptions, func(s routing.Server) bool {
			return s.Group == group && s.Key != "" && s.Reason == ""
		}) {
			return zero, false, catalog.ErrUnsupported
		}
		if _, _, ok := routing.AutoSpecs(v.Servers); !ok {
			return zero, false, catalog.ErrUnsupported
		}
		if v.Selection.Stored == auto {
			return zero, false, nil
		}
		return profileChange{choice: &auto}, true, nil
	}

	// Qt compares profiles.name. A presentation label can be shortened,
	// and an outbound tag alone is not evidence of the stored name. Count
	// unavailable rows too, so a duplicate never selects a different server.
	server, ok := v.Servers.Find(id)
	if !ok || server.Group != group || server.Key == "" || server.Reason != "" ||
		list.ids[serverID("profile:"+strconv.FormatInt(id, 10), 0)] != id {
		return zero, false, catalog.ErrUnsupported
	}
	var exact bool
	if tx.QueryRowContext(ctx, `SELECT count(*)=1 AND min(id)=? FROM profiles
 WHERE gid=? AND name COLLATE BINARY=?`, id, group, target.Name).Scan(&exact) != nil || !exact {
		return zero, false, catalog.ErrChanged
	}
	if v.Selection.Stored == routing.ServerChoice(id) {
		return zero, false, nil
	}
	return profileChange{target: server}, true, nil
}
