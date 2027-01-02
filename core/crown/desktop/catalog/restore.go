package catalog

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"ThroneCore/crown/desktop/routing"
	"ThroneCore/crown/launchplan"
	"ThroneCore/crown/subscription"
)

// View keeps persisted preferences separate from the effective choice and
// route. A transient loss or group override must never overwrite State.
// State contains private program paths and domains. Do not send it to the UI.
type View struct {
	State     routing.State
	Servers   routing.Catalog
	Selection routing.Resolved
	Routes    routing.RouteState
	Mode      routing.Mode
}

type group struct {
	hidden, own bool
	route       int64
}

type profile struct {
	group        int64
	kind, tested string
	listed       bool
}

// Restore reads the caller's consistent, Go-owned SQLite snapshot, crown.json
// (nil if absent), and the corresponding parsed records in tab order. Records
// must use Qt's IDs. A different ID space must be mapped before calling.
// No credentials are loaded from SQLite. This does not authorize a launch
// or replace storage preflight, route validation, or first-start setup.
func Restore(ctx context.Context, tx *sql.Tx, crown []byte, records subscription.State, wl []string) (View, error) {
	return restore(ctx, tx, crown, &records, wl)
}

func restore(ctx context.Context, tx *sql.Tx, crown []byte, records *subscription.State, wl []string) (View, error) {
	if err := ctx.Err(); err != nil {
		return View{}, err
	}
	if tx == nil {
		return View{}, ErrSnapshot
	}
	p, st, err := readPreferences(crown)
	if err != nil {
		return View{}, err
	}
	groups, err := readGroups(ctx, tx)
	if err != nil {
		return View{}, snapshotError(ctx)
	}
	var slots map[int64]*subscription.Record
	if records == nil {
		var state subscription.State
		state, slots, err = qtOrder(ctx, tx, p.Group)
		if err != nil {
			return View{}, snapshotError(ctx)
		}
		records = &state
	}
	count := 0
	for _, g := range records.Groups {
		count += len(g.Records)
	}
	profiles, err := readProfiles(ctx, tx, groups, count, slots, p.Group)
	if err != nil {
		return View{}, snapshotError(ctx)
	}
	if slots != nil {
		if err := dropSelectors(records, profiles); err != nil {
			return View{}, err
		}
	}
	if err := bindManaged(&st.Registry, p, groups, profiles); err != nil {
		return View{}, err
	}
	servers, err := build(ctx, *records, groups, profiles, wl)
	if err != nil {
		return View{}, err
	}
	selected := routing.Resolve(routing.ParseChoice(st.Choice), servers)
	// A country runs through its managed selector, not through the subscription
	// group's own route. Only a fixed server uses its source group's route.
	target := st.Registry.Group
	if selected.Effective.Kind == routing.ChoiceServer {
		target = profiles[selected.Effective.Server].group
	}
	route := int64(-1)
	if selected.Effective.Kind == routing.ChoiceServer || target > 0 {
		route = groups[target].route
	}
	routes, err := readRoutes(ctx, tx, p, route)
	if err != nil {
		return View{}, snapshotError(ctx)
	}
	return View{State: st, Servers: servers, Selection: selected, Routes: routes, Mode: routing.CurrentMode(routes, st.Mode)}, nil
}

func dropSelectors(records *subscription.State, profiles map[int64]profile) error {
	for i := range records.Groups {
		g := &records.Groups[i]
		// A missing or cross-group reference must never be treated as a removed server.
		for _, r := range g.Records {
			if row, ok := profiles[r.ID]; !ok || row.group != g.ID {
				return ErrSnapshot
			}
		}
		g.Records = slices.DeleteFunc(g.Records, func(r subscription.Record) bool { return profiles[r.ID].kind == "autoselector" })
	}
	return nil
}

func bindManaged(reg *routing.Registry, p preferences, groups map[int64]group, profiles map[int64]profile) error {
	gid := int64(p.Group)
	g, ok := groups[gid]
	if gid <= 0 || !ok {
		return nil
	}
	g.hidden = true
	groups[gid] = g
	reg.Group = gid
	reg.Profiles = make(map[string]routing.ManagedEntry)
	for _, key := range []string{routing.KeyAuto, routing.KeyAutoWhitelist, routing.KeyCountry} {
		e := p.Profiles[key]
		row, ok := profiles[e.ID]
		if !ok || row.group != gid || e.Type != "autoselector" || row.kind != e.Type {
			continue
		}
		if reg.IsManaged(e.ID) {
			return ErrSettings
		}
		// Only Qt selectors owned by Crown map to the dedicated Go type.
		reg.Profiles[key] = routing.ManagedEntry{ID: e.ID, Type: routing.SelectorType}
	}
	return nil
}

func snapshotError(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return ErrSnapshot
}

func readGroups(ctx context.Context, tx *sql.Tx) (map[int64]group, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id,archive,trim(coalesce(url,''),char(9,10,11,12,13,32))='',route_id FROM groups`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	groups := make(map[int64]group)
	for rows.Next() {
		var id int64
		var g group
		if rows.Scan(&id, &g.hidden, &g.own, &g.route) != nil || id < 0 {
			return nil, ErrSnapshot
		}
		groups[id] = g
	}
	return groups, rows.Err()
}

func readProfiles(ctx context.Context, tx *sql.Tx, groups map[int64]group, count int, slots map[int64]*subscription.Record, managed int32) (map[int64]profile, error) {
	// A non-TEXT type must fail the scan, never coerce a BLOB to a selector.
	const columns = `SELECT id,gid,CASE WHEN typeof(type)='text' THEN type END,coalesce(test_country,'')`
	var rows *sql.Rows
	var err error
	if slots == nil {
		rows, err = tx.QueryContext(ctx, columns+" FROM profiles")
	} else {
		if managed <= 0 {
			managed = -1
		}
		rows, err = tx.QueryContext(ctx, columns+`,CASE WHEN type<>'autoselector' AND gid<>?
   AND gid IN (SELECT id FROM groups WHERE archive=0) THEN outbound_json END FROM profiles`, managed)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	profiles := make(map[int64]profile, count)
	for rows.Next() {
		var id int64
		var p profile
		var raw []byte
		if slots == nil {
			err = rows.Scan(&id, &p.group, &p.kind, &p.tested)
		} else {
			err = rows.Scan(&id, &p.group, &p.kind, &p.tested, &raw)
		}
		if err != nil || p.kind == "" || id <= 0 {
			return nil, ErrSnapshot
		}
		if _, ok := groups[p.group]; !ok {
			return nil, ErrSnapshot
		}
		if slot := slots[id]; slot != nil && p.kind != "autoselector" {
			slot.Entry = qtEntry(raw)
		}
		profiles[id] = p
	}
	return profiles, rows.Err()
}

func build(ctx context.Context, records subscription.State, groups map[int64]group, profiles map[int64]profile, wl []string) (routing.Catalog, error) {
	filtered := subscription.State{Groups: make([]subscription.Group, 0, len(records.Groups))}
	for _, g := range records.Groups {
		meta, ok := groups[g.ID]
		if !ok {
			return routing.Catalog{}, ErrSnapshot
		}
		if meta.hidden {
			continue
		}
		for _, r := range g.Records {
			p, ok := profiles[r.ID]
			if !ok || p.group != g.ID || p.listed || p.kind == "autoselector" {
				return routing.Catalog{}, ErrSnapshot
			}
			p.listed = true
			profiles[r.ID] = p
		}
		g.Own = meta.own
		filtered.Groups = append(filtered.Groups, g)
	}
	// An omitted record is different from a server removed by the provider.
	// Require unavailable records as well so there can be no silent fallback.
	for _, p := range profiles {
		if !p.listed && !groups[p.group].hidden && p.kind != "autoselector" {
			return routing.Catalog{}, ErrSnapshot
		}
	}
	if err := ctx.Err(); err != nil {
		return routing.Catalog{}, err
	}
	c := routing.CatalogFrom(filtered, routing.CatalogOptions{OwnGroup: -1, WLKeywords: wl})
	for _, list := range [][]routing.Server{c.Subscriptions, c.Own, c.Unavailable} {
		for i := range list {
			s := &list[i]
			meta := profiles[s.ID]
			if s.Key != "" && s.Type != meta.kind {
				if canonical, ok := launchplan.Canonical(meta.kind); !ok || canonical != s.Type {
					return routing.Catalog{}, ErrSnapshot
				}
			}
			// ServerChoice::ensureCountry excludes whitelist servers. Keep
			// those available for explicit choice and both Auto tiers.
			if !s.Whitelist {
				s.Country = Country(s.Name, meta.tested)
			}
			s.Name = tidy(s.Name)
		}
	}
	if err := ctx.Err(); err != nil {
		return routing.Catalog{}, err
	}
	return c, nil
}

// Preserve the input on the common path. Qt simplifies whitespace only
// after matching the unmodified label.
func tidy(s string) string {
	s = strings.TrimSpace(s)
	prev := false
	for _, r := range s {
		space := unicode.IsSpace(r)
		if space && (prev || r != ' ') {
			return strings.Join(strings.Fields(s), " ")
		}
		prev = space
	}
	return s
}

func readRoutes(ctx context.Context, tx *sql.Tx, p preferences, groupID int64) (routing.RouteState, error) {
	var s routing.RouteState
	var value string
	err := tx.QueryRowContext(ctx, "SELECT value FROM settings WHERE key='current_route_id'").Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		value = "1"
	} else if err != nil {
		return s, err
	}
	global, err := strconv.ParseInt(value, 10, 32)
	if err != nil || global == 0 || groupID == 0 {
		return s, ErrSnapshot
	}
	rows, err := tx.QueryContext(ctx, `SELECT id,custom_dns FROM route_profiles WHERE id IN (?,?,?,?)`, global, groupID, p.Smart, p.Whitelist)
	if err != nil {
		return s, err
	}
	defer rows.Close()
	for rows.Next() {
		var r routing.Route
		if rows.Scan(&r.ID, &r.OwnDNS) != nil || r.ID <= 0 {
			return s, ErrSnapshot
		}
		if r.ID == global {
			s.GlobalRoute = r.ID
		}
		if r.ID == groupID {
			s.GroupRoute = r
		}
		if r.ID == int64(p.Smart) {
			s.SmartRoute = r.ID
		}
		if r.ID == int64(p.Whitelist) {
			s.WhitelistRoute = r.ID
		}
	}
	if err := rows.Err(); err != nil {
		return s, err
	}
	if global > 0 && s.GlobalRoute == 0 || groupID > 0 && s.GroupRoute.ID == 0 || s.SmartRoute > 0 && s.SmartRoute == s.WhitelistRoute {
		return s, ErrSnapshot
	}
	return s, nil
}
