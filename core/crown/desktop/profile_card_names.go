package desktop

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"strings"

	"ThroneCore/crown/desktop/catalog"
)

func cardName(s string) bool {
	return s != "" && displayName(s) == s && !strings.ContainsAny(s, "/\\:@?#=\u061c\u200e\u200f\u2028\u2029\u202a\u202b\u202c\u202d\u202e\u2066\u2067\u2068\u2069")
}

// Aliases decorate the private presentation only. In particular country
// detection, whitelist matching, refresh reconciliation and launch plans
// still use the original catalog. Never create a table on a read.
func (src ProfileSource) cardLabels(ctx context.Context, tx *sql.Tx, l *profileList) error {
	var present bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='crown_card_names')").Scan(&present); err != nil {
		return errProfileData
	}
	if !present {
		return l.readArchivedLabels(ctx, tx, nil)
	}
	rows, err := tx.QueryContext(ctx, "SELECT handle,label FROM crown_card_names")
	if err != nil {
		return errProfileData
	}
	defer rows.Close()
	labels := map[string]string{}
	for rows.Next() {
		var key, label string
		if rows.Scan(&key, &label) != nil {
			return errProfileData
		}
		if cardName(label) {
			labels[key] = label
		}
	}
	if rows.Err() != nil {
		return errProfileData
	}
	for group := range l.groups {
		if label := labels[sourceCard(group)]; label != "" {
			l.groups[group] = label
		}
	}
	own := make(map[int64]bool)
	for _, s := range l.view.Servers.Own {
		own[s.ID] = true
	}
	for i := range l.rows {
		r := &l.rows[i]
		if label := labels[r.ID]; label != "" && own[l.ids[r.ID]] {
			r.Name = label
		}
		if r.Selected {
			l.label = r.Name
			if s, ok := l.view.Servers.Find(l.ids[r.ID]); ok {
				l.group = l.groups[s.Group]
			}
		}
	}
	return l.readArchivedLabels(ctx, tx, labels)
}

// Keep disabled names in the same snapshot as active aliases, but out of
// the catalog. Browsing an archived source never has to reopen the database.
func (l *profileList) readArchivedLabels(ctx context.Context, tx *sql.Tx, aliases map[string]string) error {
	rows, err := tx.QueryContext(ctx, "SELECT id,name FROM groups WHERE archive<>0 AND url<>''")
	if err != nil {
		return errProfileData
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var name string
		if rows.Scan(&id, &name) != nil {
			return errProfileData
		}
		if alias := aliases[sourceCard(id)]; alias != "" {
			name = alias
		}
		if cardName(name) {
			if l.archivedLabels == nil {
				l.archivedLabels = make(map[int64]string)
			}
			l.archivedLabels[id] = name
		}
	}
	if rows.Err() != nil {
		return errProfileData
	}
	return nil
}

func (w *profileWindow) saveCardName(ctx context.Context, key, name string) {
	src, prior := w.source, w.list
	op, cancel := context.WithCancel(ctx)
	done := make(chan choiceResult, 1)
	w.choiceDone, w.cancelChoice = done, cancel
	go func() {
		list, err := src.renameCard(op, prior, key, name)
		done <- choiceResult{list: list, err: err}
	}()
}

func (src ProfileSource) renameCard(ctx context.Context, prior profileList, key, name string) (profileList, error) {
	if !src.supportsSelectors() || !cardName(name) {
		return profileList{}, errProfileData
	}
	tx, err := src.DB.BeginTx(ctx, nil)
	if err != nil {
		return profileList{}, errProfileData
	}
	defer tx.Rollback()
	var rev int64
	var prefs []byte
	if tx.QueryRowContext(ctx, readLibrarySettings).Scan(&rev, &prefs) != nil || rev != prior.generation || sha256.Sum256(prefs) != prior.settings {
		return profileList{}, catalog.ErrChanged
	}
	if _, err = tx.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS crown_card_names(handle TEXT PRIMARY KEY,label TEXT NOT NULL) STRICT"); err != nil ||
		!changedOne(tx.ExecContext(ctx, `INSERT INTO crown_card_names VALUES(?,?) ON CONFLICT(handle) DO UPDATE SET label=excluded.label`, key, name)) {
		return profileList{}, errProfileData
	}
	next, err := src.rows(ctx, tx, prior.view)
	if err != nil || len(next.rows) != len(prior.rows) || updateLibrarySettings(ctx, tx, rev, prefs, prefs) != nil || tx.Commit() != nil {
		return profileList{}, errProfileData
	}
	prior.rows, prior.groups, prior.label, prior.group = next.rows, next.groups, next.label, next.group
	prior.archivedLabels = next.archivedLabels
	prior.generation++
	return prior, nil
}
