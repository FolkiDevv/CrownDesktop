package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strconv"

	"ThroneCore/crown/desktop/connection"
	"ThroneCore/crown/desktop/routing"
	"ThroneCore/crown/launchplan"
)

// The managed profiles of an independent library use a separate ID space.
// The backing store limits imported IDs to signed 32 bits. No generated
// selector can collide with, replace or be imported as a subscription row.
const (
	ServiceGroupID int64 = 1 << 32
	AutoID               = ServiceGroupID + 1
	WhitelistID          = ServiceGroupID + 2
	CountryID            = ServiceGroupID + 3
)

// Selector describes a group of checked launchplan outbounds. Only the
// coordinator sees membership. Machine scoring and fallback belong to the
// existing crown-auto-selector in the child.
type Selector struct {
	ID   int64
	Spec routing.SelectorSpec
}

func (v View) Selector() (Selector, error) {
	c := v.Selection.Effective
	if v.Selection != routing.Resolve(v.Selection.Stored, v.Servers) {
		return Selector{}, ErrChanged
	}
	switch c.Kind {
	case routing.ChoiceAuto:
		if a, _, ok := routing.AutoSpecs(v.Servers); ok {
			return Selector{AutoID, a}, nil
		}
	case routing.ChoiceCountry:
		if a, ok := routing.CountrySpec(v.Servers, c.Group, c.Code); ok {
			return Selector{CountryID, a}, nil
		}
	}
	return Selector{}, routing.ErrNoTarget
}

// SelectorListener checks the user-owned route and port without building
// every member on every repaint. Only SelectorRequest can authorize a start.
func (v View) SelectorListener(ctx context.Context, tx *sql.Tx, crown []byte, allowSystem bool) (connection.Request, error) {
	var zero connection.Request
	if tx == nil {
		return zero, ErrSnapshot
	}
	p, st, err := readPreferences(crown)
	if err != nil {
		return zero, err
	}
	// No config or credentials are returned here. The owner has just
	// resolved this choice against the committed list. Build the tiers
	// only when starting, after reading membership from disk again.
	id := AutoID
	switch v.Selection.Effective.Kind {
	case routing.ChoiceCountry:
		if v.Selection.Lost != "" {
			return zero, routing.ErrNoTarget
		}
		id = CountryID
	case routing.ChoiceAuto:
		if len(v.Servers.Subscriptions)+len(v.Servers.Own) == 0 {
			return zero, routing.ErrNoTarget
		}
	default:
		return zero, routing.ErrNoTarget
	}
	if st.Choice != v.Selection.Stored.Encode() || st.Mode != v.State.Mode {
		return zero, ErrChanged
	}
	mode := connection.Mode(p.Method)
	if v.Mode != routing.ModeCustom || st.Mode != routing.ModeCustom || p.Group > 0 ||
		mode != connection.ModeProxyOnly && (!allowSystem || mode != connection.ModeSystemProxy) {
		return zero, ErrUnsupported
	}
	routes, err := readRoutes(ctx, tx, p, -1)
	if err != nil {
		return zero, snapshotError(ctx)
	}
	if routes != v.Routes {
		return zero, ErrChanged
	}
	if routing.CurrentMode(routes, st.Mode) != routing.ModeCustom {
		return zero, ErrUnsupported
	}
	if err = plainRoute(ctx, tx, routes.Effective()); err != nil {
		return zero, err
	}
	port, err := proxyPort(ctx, tx)
	if err != nil {
		return zero, err
	}
	req := connection.Request{ProfileID: id, Mode: mode, Interactive: true, Listener: connection.Listener{Host: "127.0.0.1", Port: port}}
	if req.Validate() != nil {
		return zero, ErrUnsupported
	}
	return req, nil
}

type selectorOptions struct {
	Type      string     `json:"type"`
	Tag       string     `json:"tag"`
	Outbounds []string   `json:"outbounds"`
	Strategy  string     `json:"strategy"`
	Tiers     [][]string `json:"tiers,omitempty"`
	URL       string     `json:"url"`
	Restore   bool       `json:"restore_selected"`
}

// SelectorRequest is for the private Simple database only. Re-read all
// membership and compare stable identities in the caller's transaction.
// Never silently substitute the first member for the selector.
func (v View) SelectorRequest(ctx context.Context, tx *sql.Tx, crown []byte, allowSystem bool, probe string) (connection.Request, map[string]string, error) {
	var zero connection.Request
	if probe == "" || tx == nil {
		return zero, nil, ErrUnsupported
	}
	req, err := v.SelectorListener(ctx, tx, crown, allowSystem)
	if err != nil {
		return zero, nil, err
	}
	live, err := FromQt(ctx, tx, crown, nil)
	if err != nil {
		return zero, nil, err
	}
	if live.Selection != v.Selection || live.Routes != v.Routes || live.Mode != v.Mode ||
		!slices.Equal(v.Servers.Subscriptions, live.Servers.Subscriptions) ||
		!slices.Equal(v.Servers.Own, live.Servers.Own) || !slices.Equal(v.Servers.Unavailable, live.Servers.Unavailable) {
		return zero, nil, ErrChanged
	}
	sel, err := live.Selector()
	if err != nil {
		return zero, nil, err
	}
	members := sel.Spec.Members()
	byID := make(map[int64]routing.Server, len(members))
	for _, set := range [][]routing.Server{live.Servers.Subscriptions, live.Servers.Own} {
		for _, s := range set {
			byID[s.ID] = s
		}
	}
	opts := selectorOptions{Type: routing.SelectorType, Tag: "proxy", URL: probe, Strategy: "latency"}
	if len(sel.Spec.Tiers) > 1 {
		opts.Strategy = "priority"
	}
	labels := make(map[string]string, len(members))
	wanted := make(map[int64]string, len(members))
	for _, ids := range sel.Spec.Tiers {
		tier := make([]string, 0, len(ids))
		for _, id := range ids {
			if s, ok := byID[id]; !ok || id <= 0 || s.Key == "" || wanted[id] != "" {
				return zero, nil, ErrChanged
			}
			tag := "member-" + strconv.FormatInt(id, 10)
			wanted[id] = tag
			labels[tag] = byID[id].Name
			tier = append(tier, tag)
			opts.Outbounds = append(opts.Outbounds, tag)
		}
		if opts.Strategy == "priority" {
			opts.Tiers = append(opts.Tiers, tier)
		}
	}
	// One ordered scan avoids a membership lookup for every member.
	rows, err := tx.QueryContext(ctx, `SELECT p.id,p.gid,p.outbound_json,g.front_proxy_id,g.landing_proxy_id,g.route_id
 FROM profiles p JOIN groups g ON g.id=p.gid WHERE g.archive=0 AND typeof(p.outbound_json)='text' ORDER BY p.id`)
	if err != nil {
		return zero, nil, snapshotError(ctx)
	}
	defer rows.Close()
	var base map[string]json.RawMessage
	var outbounds, endpoints []json.RawMessage
	outbound, err := json.Marshal(opts)
	if err != nil {
		return zero, nil, ErrUnsupported
	}
	outbounds = append(outbounds, outbound)
	for rows.Next() {
		var id, gid, front, last, route int64
		var raw []byte
		if rows.Scan(&id, &gid, &raw, &front, &last, &route) != nil {
			return zero, nil, snapshotError(ctx)
		}
		tag, ok := wanted[id]
		if !ok {
			continue
		}
		if gid != byID[id].Group {
			return zero, nil, ErrChanged
		}
		if front >= 0 || last >= 0 || route >= 0 {
			return zero, nil, ErrUnsupported
		}
		delete(wanted, id)
		plan, e := qtEntry(raw).Plan(launchplan.Settings{LocalPort: req.Listener.Port, Stats: true})
		if e != nil {
			return zero, nil, ErrUnsupported
		}
		var single map[string]json.RawMessage
		if json.Unmarshal(plan, &single) != nil {
			return zero, nil, ErrUnsupported
		}
		if base == nil {
			base = single
		}
		obj, endpoint, e := selectorMember(single, tag)
		if e != nil {
			return zero, nil, e
		}
		if endpoint {
			endpoints = append(endpoints, obj)
		} else {
			outbounds = append(outbounds, obj)
		}
	}
	if rows.Err() != nil {
		return zero, nil, snapshotError(ctx)
	}
	if len(wanted) != 0 || base == nil {
		return zero, nil, ErrChanged
	}
	delete(base, "endpoints")
	if base["outbounds"], err = json.Marshal(outbounds); err != nil {
		return zero, nil, ErrUnsupported
	}
	if len(endpoints) > 0 {
		if base["endpoints"], err = json.Marshal(endpoints); err != nil {
			return zero, nil, ErrUnsupported
		}
	}
	if err = ctx.Err(); err != nil {
		return zero, nil, err
	}
	req.Config, err = json.Marshal(base)
	// call caps the encoded LoadConfigReq at 4 MiB. Leave room for
	// the protobuf length, flags and field keys before starting a core.
	if err != nil || len(req.Config) > (4<<20)-64 {
		return zero, nil, ErrUnsupported
	}
	return req, labels, nil
}

// Only retag the outer object produced by launchplan. Replacing strings
// throughout a JSON document would corrupt credentials and host names.
func selectorMember(plan map[string]json.RawMessage, tag string) (json.RawMessage, bool, error) {
	var member map[string]json.RawMessage
	endpoint := false
	for _, section := range []string{"outbounds", "endpoints"} {
		if raw, ok := plan[section]; ok {
			var elements []map[string]json.RawMessage
			if json.Unmarshal(raw, &elements) != nil {
				return nil, false, ErrUnsupported
			}
			if len(elements) == 0 {
				continue
			}
			if len(elements) != 1 || member != nil {
				return nil, false, ErrUnsupported
			}
			member = elements[0]
			endpoint = section == "endpoints"
		}
	}
	if member == nil || string(member["tag"]) != `"proxy"` || member["detour"] != nil {
		return nil, false, ErrUnsupported
	}
	member["tag"], _ = json.Marshal(tag)
	encoded, err := json.Marshal(member)
	if err != nil {
		return nil, false, ErrUnsupported
	}
	return encoded, endpoint, nil
}
