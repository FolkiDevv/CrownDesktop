package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	jsonv2 "encoding/json/v2"

	"ThroneCore/crown/subscription"
)

// FromQt builds the same read-only view as Restore when no reconciled Go
// records exist yet. The transaction must belong to a Go-owned snapshot.
// Qt profile secrets are used only to check availability, never returned.
// As with Restore, a view alone cannot approve migration or start a server.
func FromQt(ctx context.Context, tx *sql.Tx, crown []byte, wl []string) (View, error) {
	return restore(ctx, tx, crown, nil, wl)
}

// Allocate in tab and profile order before reading the outbounds. Only IDs
// are sorted. Reading the raw outbounds in database order avoids copying
// them into SQLite's sorter or scanning the profiles table twice.
func qtOrder(ctx context.Context, tx *sql.Tx, managed int32) (subscription.State, map[int64]*subscription.Record, error) {
	var state subscription.State
	if managed <= 0 {
		managed = -1
	}
	rows, err := tx.QueryContext(ctx, `SELECT g.id,g.profiles_json
 FROM groups_order AS tabs JOIN groups AS g ON g.id=tabs.group_id
 WHERE g.archive=0 AND g.id<>? ORDER BY tabs.display_order,g.id`, managed)
	if err != nil {
		return state, nil, err
	}
	defer rows.Close()
	slots := make(map[int64]*subscription.Record)
	for rows.Next() {
		var g subscription.Group
		var raw []byte
		var ids []int64
		if rows.Scan(&g.ID, &raw) != nil || jsonv2.Unmarshal(raw, &ids) != nil || ids == nil {
			return state, nil, ErrSnapshot
		}
		g.Records = make([]subscription.Record, len(ids))
		for i, id := range ids {
			if id <= 0 || slots[id] != nil {
				return state, nil, ErrSnapshot
			}
			g.Records[i].ID = id
			slots[id] = &g.Records[i]
		}
		state.Groups = append(state.Groups, g)
	}
	return state, slots, rows.Err()
}

func qtEntry(raw []byte) subscription.Entry {
	// Parse only the presentation fields. The existing subscription checker
	// reparses the original outbound and constructs the checked plan. As in
	// storage preflight, an explicit resolver may not be silently discarded.
	var fields struct {
		Tag      string          `json:"tag"`
		Name     string          `json:"name"`
		Resolver json.RawMessage `json:"domain_resolver"`
	}
	if len(raw) > subscription.MaxTextBytes || jsonv2.Unmarshal(raw, &fields) != nil {
		return subscription.Entry{Scheme: "document", Reason: subscription.ReasonFormat}
	}
	if fields.Tag == "" {
		fields.Tag = fields.Name
	}
	if fields.Resolver != nil {
		return subscription.Entry{Scheme: "document", Name: fields.Tag, Reason: subscription.ReasonOption, Detail: "domain_resolver"}
	}
	return subscription.Entry{Scheme: "sing-box", Name: fields.Tag, Raw: string(raw)}
}
