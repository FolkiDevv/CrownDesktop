package desktop

import (
	"context"
	"database/sql"
	jsonv2 "encoding/json/v2"
	"strconv"
	"strings"

	"ThroneCore/crown/desktop/catalog"
	"ThroneCore/crown/desktop/connection"
	"ThroneCore/crown/desktop/routing"
	"ThroneCore/crown/subscription"
	"ThroneCore/gen"
)

const relayHealthURL = "http://127.0.0.1:18080/health"

// Selection changes do not mutate a committed subscription. Reuse its
// catalog while the owner still holds the exact generation and settings.
// Group routes take the slow path. listener checks the route and port
// inside this transaction and the core plan revalidates all members.
func (l profileList) switchSelector(change *profileChange) (profileList, bool) {
	if l.view.Routes.GroupRoute.ID != 0 || len(l.choices) == 0 {
		return profileList{}, false
	}
	choice := routing.ServerChoice(change.target.ID)
	group := change.target.Group
	if change.choice != nil {
		choice = *change.choice
		group = choice.Group
	}
	l.view.Selection = routing.Resolve(choice, l.view.Servers)
	if l.view.Selection.Lost != "" {
		return profileList{}, false
	}
	l.view.State.Choice = choice.Encode()
	l.port, l.label, l.group = 0, "", l.groups[group]
	l.rows = append([]serverView(nil), l.rows...)
	for i := range l.rows {
		r := &l.rows[i]
		if r.Selected {
			r.Selected, r.Selectable = false, true
		}
		if c, ok := l.choices[r.ID]; ok {
			if c != choice {
				continue
			}
			l.label = choice.Code
			if choice.Kind == routing.ChoiceAuto {
				l.label = r.Name
			}
		} else if choice.Kind == routing.ChoiceServer && l.ids[r.ID] == choice.Server {
			l.label = r.Name
		} else {
			continue
		}
		r.Selected, r.Selectable = true, false
	}
	return l, l.label != ""
}

// Only a fresh library has the selector adapter. A detached Qt view and
// an attached copy retain their original fixed-profile contract.
func (src ProfileSource) supportsSelectors() bool {
	return src.systemDir != "" && src.library != nil
}

// ImportedOutbound preserves the name but projects all rejected entries to
// the same unavailable profile. Refine only those display rows. Missing or
// inconsistent evidence leaves the catalog's own classification intact.
func (l *profileList) importedReasons(ctx context.Context, tx *sql.Tx) {
	type marker struct {
		group int64
		name  string
	}
	want := make(map[int64]marker)
	for _, s := range l.view.Servers.Unavailable {
		if s.ID > 0 && s.Group > 0 && s.Reason == subscription.ReasonProtocol {
			want[s.ID] = marker{s.Group, s.Name}
		}
	}
	if len(want) == 0 {
		return
	}

	rows, err := tx.QueryContext(ctx, `SELECT id,gid,name,outbound_json FROM profiles
 WHERE type='unavailable' AND typeof(outbound_json)='text'
 AND length(CAST(outbound_json AS BLOB))<=? AND length(CAST(name AS BLOB))<=?`, subscription.MaxTextBytes, subscription.MaxTextBytes)
	if err != nil {
		return
	}
	defer rows.Close()
	markers := make(map[int64]marker)
	for rows.Next() {
		var id, group int64
		var name, projection string
		if rows.Scan(&id, &group, &name, &projection) != nil {
			return
		}
		s, ok := want[id]
		if !ok || s.group != group || s.name != strings.Join(strings.Fields(name), " ") {
			continue
		}
		// An entry without raw data produces the exact inert projection.
		_, expected, _ := catalog.ImportedOutbound(subscription.Entry{Name: name})
		if projection == expected {
			markers[id] = marker{group, name}
		}
	}
	if rows.Err() != nil || len(markers) == 0 {
		return
	}

	// Decode only the display evidence. Raw links, credentials, addresses
	// and free-form details never participate in a status or leave the owner.
	var raw []byte
	var state struct {
		Version int `json:"version"`
		Groups  []struct {
			ID      int64 `json:"id"`
			Records []struct {
				ID     int64  `json:"id"`
				Name   string `json:"name"`
				Reason string `json:"reason"`
			} `json:"records"`
		} `json:"groups"`
	}
	if tx.QueryRowContext(ctx, `SELECT records FROM crown_records
 WHERE id=1 AND typeof(records)='blob' AND length(records)<=?`, subscription.DefaultMaxBytes).Scan(&raw) != nil ||
		jsonv2.Unmarshal(raw, &state) != nil || state.Version != subscription.StateVersion {
		return
	}
	seen := make(map[int64]bool)
	status := make(map[string]string)
	for _, g := range state.Groups {
		if ctx.Err() != nil || len(seen)+len(g.Records) > profileMaxRows {
			return
		}
		for _, r := range g.Records {
			if seen[r.ID] {
				return
			}
			seen[r.ID] = true
			if m, ok := markers[r.ID]; ok && m.group == g.ID && m.name == r.Name {
				status[personalHandle(r.ID)] = unavailableReason(r.Reason)
			}
		}
	}
	for i := range l.rows {
		row := &l.rows[i]
		if reason := status[row.ID]; reason != "" && row.Availability == "unsupported" {
			row.Availability = reason
		}
	}
}

// Send the same opaque IDs to the menu and the list. Neither interface
// receives a profile ID, the selector membership or the connection plan.
func (src ProfileSource) rows(ctx context.Context, tx *sql.Tx, v catalog.View) (profileList, error) {
	l, err := profileRows(ctx, tx, v)
	if err == nil && src.library != nil && len(v.Servers.Unavailable) != 0 {
		l.importedReasons(ctx, tx)
	}
	if err == nil && src.supportsSelectors() {
		l.routes, err = src.readRoutes(ctx, tx, v)
		if err == nil {
			err = src.cardLabels(ctx, tx, &l)
		}
		if err == nil {
			err = src.readExperience(ctx, tx, &l)
		}
	}
	if err != nil || !src.supportsSelectors() || len(l.ids) == 0 {
		return l, err
	}
	// A user-disabled source is different from a server removed by its
	// provider. Keep the saved choice for Restore, but require an explicit
	// new selection before a different server can carry this traffic.
	var disabledChoice bool
	if v.Selection.Lost == routing.LossServerGone {
		if tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM profiles p JOIN groups g ON g.id=p.gid
 WHERE p.id=? AND g.archive<>0)`, v.Selection.Stored.Server).Scan(&disabledChoice) != nil {
			return profileList{}, errProfileData
		}
	}
	seen := make(map[string]bool, len(l.rows))
	for _, r := range l.rows {
		seen[r.ID] = true
	}
	l.choices = make(map[string]routing.Choice)
	rows := make([]serverView, 0, len(l.rows)+1+len(l.groups))
	add := func(choice routing.Choice, kind, name, group string) error {
		id := serverID("managed:"+choice.Encode(), 0)
		if previous, ok := l.choices[id]; ok && previous == choice {
			return nil
		}
		if seen[id] {
			return errProfileData
		}
		if len(rows)+len(l.rows) >= profileMaxRows {
			return errProfileList
		}
		seen[id] = true
		l.choices[id] = choice
		active := !disabledChoice && choice == v.Selection.Effective
		if active {
			l.label, l.group = name, group
		}
		if group != "" {
			name = displayName(name + " · " + group)
		}
		rows = append(rows, serverView{ID: id, Name: name, Availability: kind, Selected: active, Selectable: !active})
		return nil
	}
	if err = add(routing.AutoChoice(), "auto", "Auto", ""); err != nil {
		return profileList{}, err
	}
	countries := make(map[routing.Choice]bool)
	for _, s := range v.Servers.Subscriptions {
		if s.Country == "" {
			continue
		}
		choice := routing.CountryChoice(s.Group, s.Country)
		if countries[choice] {
			continue
		}
		countries[choice] = true
		if err = add(choice, "country", s.Country, l.groups[s.Group]); err != nil {
			return profileList{}, err
		}
	}
	l.rows = append(rows, l.rows...)
	return l, nil
}

func (src ProfileSource) listener(ctx context.Context, tx *sql.Tx, prefs []byte, v catalog.View) (connection.Request, error) {
	if src.supportsSelectors() {
		var err error
		routes, e := src.readRoutes(ctx, tx, v)
		if e != nil {
			return connection.Request{}, e
		}
		if routes.saved != nil {
			system, protection, e := src.protectionMethod(prefs)
			if e != nil {
				return connection.Request{}, e
			}
			client := ProfileConnector{routes: routes, protection: protection, system: system, allowPlan: src.library.options.allowPlan}
			return client.verifiedRequest(ctx, tx, v, prefs)
		}
		if routes.Mode == routing.ModeCustom {
			return connection.Request{}, catalog.ErrUnsupported
		}
		prefs, err = protectionListener(prefs)
		if err != nil {
			return connection.Request{}, err
		}
	}
	if src.supportsSelectors() && v.Selection.Effective.Kind != routing.ChoiceServer {
		return v.SelectorListener(ctx, tx, prefs, true)
	}
	return v.ListenerRequest(ctx, tx, prefs, src.systemDir != "")
}

// Display an actual member name only if it belongs to this generation.
// Keep the tag, member health, addresses and diagnostics inside Go.
func (s *proxySession) selectedMember(names map[string]string) (string, int64, error) {
	var response gen.QueryAutoSelectorsResponse
	// Status includes per-member statistics, even though we consume
	// only the current tag. Keep the usual 1 MiB for small pools.
	limit := uint32(1 << 20)
	if len(names) > 1024 {
		limit = 16 << 20
	}
	s.id++
	if err := call(s.conn, s.id, "QueryAutoSelectors", &gen.EmptyReq{}, &response, limit); err != nil {
		return "", 0, err
	}
	for _, g := range response.GetGroups() {
		if g.GetTag() == "proxy" {
			tag := g.GetSelected()
			name, ok := names[tag]
			if !ok {
				return "", 0, nil
			}
			// SelectorRequest creates member-<id> for this generation.
			// A display name is not unique across subscriptions.
			var id int64
			if raw, found := strings.CutPrefix(tag, "member-"); found {
				if n, err := strconv.ParseInt(raw, 10, 64); err == nil && n > 0 {
					id = n
				}
			}
			return displayName(name), id, nil
		}
	}
	return "", 0, nil
}
