package desktop

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"maps"
	"reflect"
	"slices"
	"time"

	"ThroneCore/crown/desktop/catalog"
	"ThroneCore/crown/desktop/routing"
	"ThroneCore/crown/desktop/storage"
	"ThroneCore/crown/subscription"
)

// A fresh private library has one plain base route. Even an unselected
// local route, an archived group binding or an unknown dependent table
// makes ownership ambiguous. Never cascade through a copied Qt schema.
func providerIndependent(ctx context.Context, tx *sql.Tx, s *subscription.State, prefs []byte, r *providerPrompt) bool {
	if len(s.Groups) < 2 || !independentLibrary(ctx, tx, s, prefs) || !startupDisconnected(ctx, tx) {
		return false
	}
	var safe bool
	if tx.QueryRowContext(ctx, `SELECT
 (SELECT count(*) FROM route_profiles)=1
 AND EXISTS(SELECT 1 FROM route_profiles WHERE id=1 AND custom_dns=0)
 AND EXISTS(SELECT 1 FROM settings WHERE key='current_route_id' AND value='1')
 AND NOT EXISTS(SELECT 1 FROM sqlite_temp_schema WHERE type IN ('trigger','table','view'))
 AND NOT EXISTS(SELECT 1 FROM sqlite_schema s,pragma_foreign_key_list(s.name) f
 WHERE s.type='table' AND f."table"='groups' COLLATE NOCASE AND s.name NOT IN ('profiles','groups_order'))
 AND NOT EXISTS(SELECT 1 FROM pragma_foreign_key_check)`).Scan(&safe) != nil || !safe {
		return false
	}
	rows, err := tx.QueryContext(ctx, `SELECT g.id,g.archive,t.display_order FROM groups_order t JOIN groups g ON g.id=t.group_id ORDER BY t.display_order`)
	if err != nil {
		return false
	}
	defer rows.Close()
	disabled := map[int64]bool{}
	i := 0
	for rows.Next() {
		var id, position int64
		var archived bool
		if rows.Scan(&id, &archived, &position) != nil || position < 0 || i >= len(s.Groups) || s.Groups[i].ID != id {
			return false
		}
		if archived {
			disabled[id] = true
		}
		i++
	}
	return rows.Err() == nil && i == len(s.Groups) && maps.Equal(disabled, r.disabled)
}

func deleteProviderRows(ctx context.Context, tx *sql.Tx, g *subscription.Group, disabled bool) bool {
	var aliases bool
	if tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='crown_card_names')").Scan(&aliases) != nil {
		return false
	}
	if aliases {
		if _, err := tx.ExecContext(ctx, "DELETE FROM crown_card_names WHERE handle=?", sourceCard(g.ID)); err != nil {
			return false
		}
	}
	result, err := tx.ExecContext(ctx, "DELETE FROM profiles WHERE gid=?", g.ID)
	if err != nil {
		return false
	}
	count, err := result.RowsAffected()
	return err == nil && count == int64(len(g.Records)) &&
		changedOne(tx.ExecContext(ctx, "DELETE FROM groups_order WHERE group_id=?", g.ID)) &&
		changedOne(tx.ExecContext(ctx, "DELETE FROM groups WHERE id=? AND url=? AND archive=?", g.ID, g.URL, disabled))
}

func (src ProfileSource) deleteProvider(ctx context.Context, prior profileList, r *providerPrompt) (profileList, *providerCommit, error) {
	fail := func(err error) (profileList, *providerCommit, error) { return profileList{}, nil, err }
	if !src.supportsSelectors() || src.DB == nil || r == nil || r.offer == nil || r.roster == nil || r.token == "" ||
		r.offer.revision != prior.generation || r.offer.group <= 0 || !time.Now().Before(r.expires) {
		return fail(catalog.ErrChanged)
	}
	// A rejected SQLite COMMIT may outlive sql.Tx. Keep the same
	// connection through explicit rollback, as on route saves.
	conn, err := src.DB.Conn(ctx)
	if err != nil {
		return fail(errProfileData)
	}
	defer conn.Close()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fail(errProfileData)
	}
	defer tx.Rollback()
	var revision int64
	var prefs, raw []byte
	if tx.QueryRowContext(ctx, readLibrary).Scan(&revision, &prefs, &raw) != nil ||
		revision != prior.generation || sha256.Sum256(prefs) != prior.settings || sha256.Sum256(raw) != r.roster.records {
		return fail(catalog.ErrChanged)
	}
	var state subscription.State
	if len(raw) > subscription.DefaultMaxBytes || jsonv2.Unmarshal(raw, &state, jsonv2.RejectUnknownMembers(true)) != nil ||
		!validLibrary(state) || !providerIndependent(ctx, tx, &state, prefs, r) {
		return fail(errRemovalDependency)
	}
	index := slices.IndexFunc(state.Groups, func(g subscription.Group) bool { return g.ID == r.offer.group })
	if index < 0 {
		return fail(catalog.ErrChanged)
	}
	g := &state.Groups[index]
	if g.Own || g.URL == "" || sourceHost(g.Host) != r.offer.Host || len(g.Records) != r.offer.Records ||
		src.library.options.AllowURL == nil || !src.library.options.AllowURL(g.URL) {
		return fail(catalog.ErrChanged)
	}
	before, err := catalog.FromQt(ctx, tx, prefs, nil)
	if err != nil || !reflect.DeepEqual(before, prior.view) || before.Selection.Stored.Server >= state.NextID || before.Selection.Stored.Group >= state.NextID {
		return fail(catalog.ErrChanged)
	}
	current, err := src.rows(ctx, tx, before)
	if err != nil || !slices.Equal(current.rows, prior.rows) || !maps.Equal(current.groups, prior.groups) ||
		current.routes == nil || current.routes.saved != nil || current.routes.group || !reflect.DeepEqual(current.routes, prior.routes) {
		return fail(catalog.ErrChanged)
	}

	// Keep unrelated choices, even a disabled provider's saved choice.
	// No replacement is connected or automatically selected by fixed ID.
	choice := before.Selection.Stored
	nextPrefs := prefs
	if _, selected := g.Record(choice.Server); selected || choice.Group == g.ID {
		choice = routing.AutoChoice()
		delta, _ := json.Marshal(map[string]string{"server_choice": choice.Encode()})
		nextPrefs, err = storage.MergeCrownJSON(prefs, delta)
		if err != nil {
			return fail(errProfileData)
		}
	}
	if !deleteProviderRows(ctx, tx, g, r.disabled[g.ID]) {
		return fail(errProfileData)
	}
	state.Groups = slices.Delete(state.Groups, index, index+1)
	data, err := json.Marshal(state)
	if err != nil || len(data) > subscription.DefaultMaxBytes || !validLibrary(state) ||
		!changedOne(tx.ExecContext(ctx, "UPDATE crown_records SET records=? WHERE id=1 AND records=?", data, raw)) ||
		updateLibrarySettings(ctx, tx, revision, prefs, nextPrefs) != nil {
		return fail(errProfileData)
	}
	view, err := catalog.FromQt(ctx, tx, nextPrefs, nil)
	if err != nil || view.Selection.Stored != choice {
		return fail(catalog.ErrChanged)
	}
	next, err := src.rows(ctx, tx, view)
	if err != nil || len(next.rows) > profileMaxRows || !reflect.DeepEqual(current.routes, next.routes) {
		return fail(errProfileData)
	}
	next.system, next.protection, err = src.protectionMethod(nextPrefs)
	if err != nil || next.system != prior.system || next.protection != prior.protection {
		return fail(errProfileData)
	}
	if next.label != "" {
		req, err := src.listener(ctx, tx, nextPrefs, view)
		if err != nil {
			return fail(errProfileData)
		}
		next.port = req.Listener.Port
	}
	next.generation, next.settings = revision+1, sha256.Sum256(nextPrefs)
	if ctx.Err() != nil || !time.Now().Before(r.expires) || commitRoute(ctx, tx, conn) != nil {
		return fail(errProfileData)
	}
	next.requestIdentities = committedRequests(prior, state, subscription.Report{}, acceptedRequestIdentity{})
	return next, &providerCommit{group: r.offer.group, revision: next.generation, records: sha256.Sum256(data)}, nil
}
