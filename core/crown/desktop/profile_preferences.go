package desktop

import (
	"context"
	"database/sql"
	"time"
)

// These preferences belong only to the private Simple library. They have
// their own row so changing the theme cannot invalidate a connection plan
// or a subscription transaction already in flight.
type interfaceSettings struct {
	Language     string `json:"language"`
	Theme        string `json:"theme"`
	Onboarded    bool   `json:"onboarded"`
	RefreshHours int    `json:"-"`
}

func validLanguage(s string) bool { return s == "auto" || s == "ru" || s == "en" }
func validTheme(s string) bool    { return s == "system" || s == "light" || s == "dark" }
func validHours(n int) bool       { return n == 0 || n == 1 || n == 6 || n == 12 || n == 24 }

func (p interfaceSettings) valid() bool {
	return validLanguage(p.Language) && validTheme(p.Theme) && validHours(p.RefreshHours)
}

func ensureInterfaceSettings(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS crown_interface(
 id INTEGER PRIMARY KEY CHECK(id=1), language TEXT NOT NULL, theme TEXT NOT NULL,
 onboarded INTEGER NOT NULL CHECK(onboarded IN (0,1)), refresh_hours INTEGER NOT NULL
 ) STRICT;
 INSERT INTO crown_interface
 SELECT 1, CASE (SELECT value FROM settings WHERE key='language' AND typeof(value)='text')
   WHEN '1' THEN 'en' WHEN '4' THEN 'ru' ELSE 'auto' END, 'system', 0, 0
 WHERE NOT EXISTS (SELECT 1 FROM crown_interface WHERE id=1)`)
	return err
}

func readInterfaceSettings(ctx context.Context, db *sql.DB) (interfaceSettings, error) {
	var p interfaceSettings
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return p, errProfileData
	}
	defer tx.Rollback()
	if ensureInterfaceSettings(ctx, tx) != nil || tx.QueryRowContext(ctx, `SELECT language,theme,onboarded,refresh_hours
 FROM crown_interface WHERE id=1`).Scan(&p.Language, &p.Theme, &p.Onboarded, &p.RefreshHours) != nil ||
		!p.valid() || tx.Commit() != nil {
		return interfaceSettings{}, errProfileData
	}
	return p, nil
}

// Both the UI worker and a checked settings transaction must compare the
// entire displayed row. A stale edit cannot overwrite a concurrent change.
func writeInterface(ctx context.Context, db interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, prev, next interfaceSettings) bool {
	if !prev.valid() || !next.valid() {
		return false
	}
	return changedOne(db.ExecContext(ctx, `UPDATE crown_interface SET language=?,theme=?,onboarded=?,refresh_hours=?
 WHERE id=1 AND language=? AND theme=? AND onboarded=? AND refresh_hours=?`,
		next.Language, next.Theme, next.Onboarded, next.RefreshHours,
		prev.Language, prev.Theme, prev.Onboarded, prev.RefreshHours))
}

type settingsResult struct {
	next  interfaceSettings
	saved bool
}

type profilePreferences struct {
	current, desired       interfaceSettings
	written                <-chan settingsResult
	saveFailed, reschedule bool
	intervalPending        bool
}

// The connection worker can hold the sole SQLite connection through its
// reachability check. A language switch must never prevent Disconnect.
// Merge subsequent edits while writing, then publish only committed state.
func (w *profileWindow) saveSettings(next interfaceSettings) {
	p := &w.preferences
	if !next.valid() {
		return
	}
	p.desired = next
	if p.written != nil || p.intervalPending {
		return
	}
	if next == p.current {
		return
	}
	done := make(chan settingsResult, 1)
	p.written = done
	db, prev := w.source.DB, p.current
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 4*timeout)
		defer cancel()
		ok := writeInterface(ctx, db, prev, next)
		done <- settingsResult{next, ok}
	}()
}

func (w *profileWindow) settingsWritten(r settingsResult) {
	p := &w.preferences
	p.written = nil
	p.saveFailed = !r.saved
	if !r.saved {
		p.desired = p.current
		return
	}
	if p.current.RefreshHours != r.next.RefreshHours {
		w.refresh = nil
		p.reschedule = true
	}
	p.current = r.next
	if p.desired != p.current {
		w.saveSettings(p.desired)
	}
}

func (w *profileWindow) flushSettings() {
	for w.preferences.written != nil {
		w.settingsWritten(<-w.preferences.written)
	}
}

func (w *profileWindow) refreshInterval() time.Duration {
	if w.preferences.current.Language != "" {
		return time.Duration(w.preferences.current.RefreshHours) * time.Hour
	}
	return w.source.library.options.RefreshInterval
}
