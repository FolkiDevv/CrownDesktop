package desktop

import (
	"context"
	"database/sql"
	"encoding/json/v2"

	"ThroneCore/crown/subscription"
)

// Disable keeps every original record and stable ID. A later restore uses
// the same projection, without a fetch, import, or automatic connection.
type sourceChange struct {
	group   int64
	disable bool
}

func (w *profileWindow) canToggleSource(id int64) bool {
	b := &w.browser
	v := b.offer
	return w.source.supportsSelectors() && w.state.Visible && b.open && v != nil && v.ID == id &&
		v.group > 0 && v.Host != "" && b.running == 0 && !w.lockedRows() && w.choiceDone == nil &&
		v.Action == w.sourceAction()
}

func (w *profileWindow) toggleSource(ctx context.Context, p pageChange) {
	if !w.canToggleSource(p.sourceID) {
		return
	}
	b := &w.browser
	group := b.offer.group
	if b.disabled[group] == p.disable {
		return
	}
	b.offer = nil
	w.saveChoice(ctx, profileChange{archive: &sourceChange{group, p.disable}})
}

// Bind the displayed offer to the committed library generation, URL and
// previous enabled state. Never adopt an unrelated group in a copied DB.
func (src ProfileSource) setArchived(ctx context.Context, tx *sql.Tx, change sourceChange) bool {
	var raw []byte
	var state subscription.State
	if tx.QueryRowContext(ctx, "SELECT records FROM crown_records WHERE id=1").Scan(&raw) != nil ||
		json.Unmarshal(raw, &state) != nil || !validLibrary(state) {
		return false
	}
	g := state.Group(change.group)
	if g == nil || g.Own || (!change.disable && !src.library.options.AllowURL(g.URL)) {
		return false
	}
	return changedOne(tx.ExecContext(ctx, "UPDATE groups SET archive=? WHERE id=? AND url=? AND archive=?",
		change.disable, g.ID, g.URL, !change.disable))
}
