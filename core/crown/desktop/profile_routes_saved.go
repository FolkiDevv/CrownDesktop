package desktop

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"net/url"
	"strconv"

	"ThroneCore/crown/desktop/catalog"
	"ThroneCore/crown/desktop/connection"
)

type savedView struct {
	Reason string          `json:"reason"`
	Items  []savedItemView `json:"items"`
}

type savedItemView struct {
	Key       string              `json:"key"`
	Group     bool                `json:"group"`
	Active    bool                `json:"active"`
	Available bool                `json:"available"`
	DNS       bool                `json:"dns"`
	Final     string              `json:"final"`
	Rules     []catalog.SavedRule `json:"rules"`
}

func (l profileList) savedKey(id int64) string {
	return serverID("route:"+string(l.routes.saved.Digest[:])+strconv.FormatInt(l.generation, 10), int(id))
}

func (w *profileWindow) savedView() *savedView {
	view := &savedView{Items: []savedItemView{}}
	r := w.list.routes
	if w.savedBlocked == r {
		view.Reason = "changed"
		return view
	}
	if r.saved == nil {
		view.Reason = "incomplete"
		return view
	}
	view.Reason = r.saved.Reason
	if view.Reason == "" && (w.list.port == 0 || w.list.protection.custom() || r.vm) {
		view.Reason = "unsupported"
	}
	enabled := view.Reason == "" && !r.group && w.state.Visible && w.savedDisconnected() && w.choiceDone == nil && w.routeJob == nil
	for _, item := range r.saved.Items {
		view.Items = append(view.Items, savedItemView{Key: w.list.savedKey(item.ID), Active: item.Active, Group: item.Group,
			Available: enabled && !item.Group && !item.Active, DNS: item.DNS, Final: item.Final, Rules: item.Rules})
	}
	return view
}

func (v *savedView) offered(key string) bool {
	if v != nil && key != "" {
		for _, item := range v.Items {
			if key == item.Key {
				return item.Available
			}
		}
	}
	return false
}

func (c *ProfileConnector) savedRequest(ctx context.Context, tx *sql.Tx, v catalog.View, prefs []byte) (connection.Request, error) {
	r := c.routes
	if r.vm || r.saved.Reason != "" || c.allowPlan != nil || c.selectorURL != "" || c.protected || c.protection.custom() {
		return connection.Request{}, catalog.ErrUnsupported
	}
	current, err := routeFrom(ctx, tx, v, prefs, false)
	if err != nil || current.saved == nil || current.saved.Digest != r.saved.Digest {
		return connection.Request{}, catalog.ErrChanged
	}
	probe, err := url.Parse(profileCheckURL)
	if err != nil || probe.Scheme != "https" || probe.Hostname() == "" {
		return connection.Request{}, catalog.ErrUnsupported
	}
	return r.saved.Request(ctx, tx, v, prefs, c.system, probe.Hostname())
}

func (w *profileWindow) savedDisconnected() bool {
	return w.state.Phase == "ready" && w.state.Error == "" && !w.lockedRows() && w.finished == nil &&
		!w.restoring && !w.protectionPending && w.protectionIssue == "" && !w.startupPending && w.startupDone == nil
}

// Only this failure carries proof that SQLite accepted an explicit rollback.
// A failed COMMIT can leave the connection inside the transaction even
// though database/sql considers the Tx complete.
type savedRollback struct{ error }

func (e savedRollback) Unwrap() error { return e.error }

// Complete on the owner loop. Never reset a live session, clear an unrelated
// failure or reuse the rejected confirmation. Retain the current Ready state
// only after a fresh transaction verifies the original connection context.
func (w *profileWindow) savedFailure(result choiceResult) {
	w.routeEpoch++
	old, next := w.list, result.list
	if old.routes != w.routeJob.owner || old.routes == nil {
		return
	}
	if !w.savedDisconnected() {
		// A later disconnect or restore must not silently reactivate the old offer.
		w.savedBlocked = old.routes
		return
	}
	previous, ok := old.view.Servers.Find(old.view.Selection.Effective.Server)
	current, found := next.view.Servers.Find(next.view.Selection.Effective.Server)
	_, rolledBack := result.err.(savedRollback)
	if rolledBack && ok && found && previous == current && old.view.Selection == next.view.Selection &&
		old.view.Routes == next.view.Routes && old.generation == next.generation && old.settings == next.settings &&
		old.system == next.system && old.protection == next.protection && old.port != 0 && old.port == next.port &&
		next.routes != nil && !next.routes.vm && !next.routes.group && next.routes.saved != nil && next.routes.saved.Reason == "" &&
		(routeFailure(result.err) == "changed" || routeFailure(result.err) == "save" && old.routes.saved.Digest == next.routes.saved.Digest) {
		// Retain unrelated owner state. Only the authoritative offers can change.
		w.list.routes = next.routes
		return
	}
	// No trustworthy offer. Do not claim the old selection survived a failed
	// rollback or expose a different group's routes on this screen.
	blocked := *old.routes
	blocked.saved = &catalog.SavedRoutes{Reason: "changed"}
	w.list.routes = &blocked
	w.list.port, w.state.Port = 0, 0
	w.state.Phase, w.state.Error = "failed", "Профиль или настройки изменились. Обновите список серверов."
}

// The only writable data is the private owner's existing global selection
// and its revision. Validate both requests in the same pinned transaction.
func (src ProfileSource) selectSaved(ctx context.Context, before profileList, key string) (_ profileList, failure error) {
	var zero profileList
	r := before.routes
	if !src.supportsSelectors() || src.library.options.allowPlan != nil || before.protection.custom() || before.port == 0 ||
		r == nil || r.group || r.vm || r.saved == nil || r.saved.Reason != "" {
		return zero, catalog.ErrUnsupported
	}
	var target int64
	for _, item := range r.saved.Items {
		if !item.Active && !item.Group && key == before.savedKey(item.ID) {
			target = item.ID
		}
	}
	if target == 0 {
		return zero, catalog.ErrChanged
	}
	conn, err := src.DB.Conn(ctx)
	if err != nil {
		return zero, errProfileData
	}
	defer conn.Close()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return zero, errProfileData
	}
	defer func() {
		if failure != nil && tx.Rollback() == nil {
			failure = savedRollback{failure}
		}
	}()
	var rev int64
	var prefs []byte
	if tx.QueryRowContext(ctx, readLibrarySettings).Scan(&rev, &prefs) != nil || rev != before.generation || sha256.Sum256(prefs) != before.settings {
		return zero, catalog.ErrChanged
	}
	client := ProfileConnector{routes: r, protection: before.protection, system: before.system}
	req, err := client.verifiedRequest(ctx, tx, before.view, prefs)
	if err != nil || req.Listener.Port != before.port {
		return zero, catalog.ErrChanged
	}
	if !changedOne(tx.ExecContext(ctx, "UPDATE settings SET value=? WHERE key='current_route_id' AND value=?", strconv.FormatInt(target, 10), strconv.FormatInt(before.view.Routes.GlobalRoute, 10))) {
		return zero, catalog.ErrChanged
	}
	if err = updateLibrarySettings(ctx, tx, rev, prefs, prefs); err != nil {
		return zero, err
	}
	var nextRev int64
	var nextPrefs []byte
	if tx.QueryRowContext(ctx, readLibrarySettings).Scan(&nextRev, &nextPrefs) != nil || nextRev != rev+1 || sha256.Sum256(nextPrefs) != before.settings {
		return zero, catalog.ErrChanged
	}
	v, err := catalog.FromQt(ctx, tx, prefs, nil)
	if err != nil || v.Selection != before.view.Selection || v.Routes.GroupRoute.ID != 0 || v.Routes.GlobalRoute != target {
		return zero, catalog.ErrChanged
	}
	old, ok := before.view.Servers.Find(v.Selection.Effective.Server)
	server, found := v.Servers.Find(v.Selection.Effective.Server)
	if !ok || !found || server.Key != old.Key || server.Group != old.Group || server.Type != old.Type {
		return zero, catalog.ErrChanged
	}
	next, err := src.rows(ctx, tx, v)
	if err != nil || next.routes == nil || next.routes.saved == nil || next.routes.saved.Content != r.saved.Content || len(next.rows) > profileMaxRows {
		return zero, catalog.ErrChanged
	}
	client.routes = next.routes
	req, err = client.verifiedRequest(ctx, tx, v, prefs)
	if err != nil || req.Listener.Port != before.port {
		return zero, catalog.ErrUnsupported
	}
	next.system, next.protection, next.settings, next.generation, next.port = before.system, before.protection, before.settings, nextRev, before.port
	if ctx.Err() != nil {
		return zero, errProfileData
	}
	if tx.Commit() != nil {
		if _, err := conn.ExecContext(context.WithoutCancel(ctx), "ROLLBACK"); err != nil {
			return zero, errProfileData
		}
		return zero, savedRollback{errProfileData}
	}
	return next, nil
}
