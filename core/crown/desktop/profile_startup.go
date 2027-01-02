package desktop

import (
	"context"
	"database/sql"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"strconv"

	"ThroneCore/crown/desktop/connection"
	"ThroneCore/crown/desktop/routing"
	"ThroneCore/crown/desktop/startupclient"
)

type startupView struct {
	Revision    string `json:"revision"`
	Login       bool   `json:"login"`
	Connect     bool   `json:"connect"`
	LoginNote   string `json:"login_note"`
	ConnectNote string `json:"connect_note"`
	Saving      bool   `json:"saving"`
	Error       string `json:"error"`
}

type startupClient struct {
	startupItem       startupclient.Item
	startupState      startupView
	startupRevision   uint64
	startupGeneration int64
	startupDone       <-chan startupView
	startupPending    bool
}

func (w *profileWindow) openStartup(ctx context.Context) {
	if !w.source.supportsSelectors() {
		return
	}
	// A login item cannot safely inherit the private stand's environment.
	if w.source.library.options.allowPlan == nil {
		w.startupItem = startupclient.Installed()
	}
	v := startupView{LoginNote: "unsupported"}
	if item := w.startupItem; item != nil {
		v.Login, v.LoginNote = startupclient.Status(item)
	}
	var err error
	if v.Connect, err = readStartup(ctx, w.source.DB); err != nil {
		v.Connect, v.ConnectNote, v.Error = false, "unavailable", "save"
	}
	w.startupState, w.startupRevision, w.startupGeneration = v, 1, w.list.generation
}

// Absence means no consent. Opening an existing library does not write
// defaults, interpret Qt's remember_enable or create a login item.
func readStartup(ctx context.Context, db *sql.DB) (bool, error) {
	var exists bool
	if err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='crown_startup')").Scan(&exists); err != nil || !exists {
		return false, err
	}
	var enabled int
	if db.QueryRowContext(ctx, "SELECT connect FROM crown_startup WHERE id=1").Scan(&enabled) != nil || (enabled != 0 && enabled != 1) {
		return false, errProfileData
	}
	return enabled == 1, nil
}

func saveStartup(ctx context.Context, db *sql.DB, generation int64, enabled bool) bool {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return false
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS crown_startup(
 id INTEGER PRIMARY KEY CHECK(id=1), connect INTEGER NOT NULL CHECK(connect IN (0,1))) STRICT`); err != nil {
		return false
	}
	// An opt-in applies to the choice and onboarding that were shown.
	// Opt-out must also work if that choice has since disappeared.
	if enabled {
		var current bool
		if tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM crown_library JOIN crown_interface USING(id)
 WHERE id=1 AND revision=? AND onboarded=1)`, generation).Scan(&current) != nil || !current {
			return false
		}
	}
	return changedOne(tx.ExecContext(ctx, `INSERT INTO crown_startup(id,connect) VALUES(1,?)
 ON CONFLICT(id) DO UPDATE SET connect=excluded.connect WHERE connect<>excluded.connect`, enabled)) && tx.Commit() == nil
}

func (w *profileWindow) startupBlock() string {
	if w.startupState.ConnectNote != "" {
		return w.startupState.ConnectNote
	}
	l := &w.list
	choice := l.view.Selection
	if !w.preferences.current.Onboarded || !w.source.supportsSelectors() || l.generation <= 0 ||
		l.port == 0 || choice.Lost != "" || choice.Stored != choice.Effective || l.view.State.Choice != choice.Stored.Encode() {
		return "profile"
	}
	if l.protection.lockMethod() {
		b := w.source.protection
		if !l.protection.Tun || l.system || !l.routes.plain() || w.source.library.options.allowPlan != nil ||
			!b.ready() || b.status() != connection.GrantGranted || l.protection.KillSwitch && !b.guardReady() {
			return "protection"
		}
	}
	return ""
}

func (w *profileWindow) startupPages(p *pagesView) {
	if w.startupRevision == 0 {
		return
	}
	if w.startupGeneration != w.list.generation {
		w.startupGeneration = w.list.generation
		w.startupRevision++
	}
	view := w.startupState
	view.Revision = strconv.FormatUint(w.startupRevision, 10)
	view.ConnectNote = w.startupBlock()
	view.Saving = w.startupDone != nil
	p.Startup = &view
}

// Only the first successful v4 greeting of the original launch can
// consume consent. A renderer replacement, import, profile edit, timer,
// secondary activation or completed onboarding cannot arm this again.
func (w *profileWindow) prepareStartup(action string) {
	w.startupPending = w.startupRevision != 0 && w.startupState.Connect && (action == "SHOW" || action == "TRAY")
}

func (w *profileWindow) startupGreeting(ctx context.Context, version, attempt int) {
	if w.consumeStartup(ctx, version, attempt) {
		// Use the ordinary worker, including full plan revalidation, VM
		// restrictions, recovery, grant, guard and traffic verification.
		w.handle(ctx, command{Action: "connect"})
	}
}

func (w *profileWindow) consumeStartup(ctx context.Context, version, attempt int) bool {
	if !w.startupPending {
		return false
	}
	w.startupPending = false
	if attempt != 0 || version != profileProtocol || ctx.Err() != nil || w.lockedRows() || w.choiceDone != nil ||
		w.startupDone != nil || !w.startupState.Connect || w.state.Phase != "ready" || w.state.Error != "" ||
		w.startupGeneration != w.list.generation || w.startupBlock() != "" {
		w.startupState.Error = "skipped"
		return false
	}
	// Resolve against the verified catalog, including Auto and countries.
	// Never use the effective Auto fallback of a lost fixed choice.
	v := w.list.view
	if v.Selection.Stored.Kind == routing.ChoiceServer {
		if s, ok := v.Servers.Find(v.Selection.Stored.Server); ok && s.Key != "" && s.Reason == "" {
			return true
		}
	} else if _, err := v.Selector(); err == nil {
		return true
	}
	w.startupState.Error = "skipped"
	return false
}

func (w *profileWindow) startupCommand(ctx context.Context, raw json.RawMessage) {
	if ctx.Err() != nil || !w.state.Visible || !w.source.supportsSelectors() || w.startupRevision == 0 || w.startupDone != nil {
		return
	}
	var fields map[string]json.RawMessage
	var revision string
	if jsonv2.Unmarshal(raw, &fields) != nil || len(fields) != 2 || jsonv2.Unmarshal(fields["revision"], &revision) != nil ||
		revision != strconv.FormatUint(w.startupRevision, 10) || w.startupGeneration != w.list.generation {
		w.startupState.Error = "changed"
		return
	}
	value, login := fields["login"]
	if !login {
		value = fields["connect"]
	}
	on := string(value) == "true"
	v, item := w.startupState, w.startupItem
	if !on && string(value) != "false" ||
		login && (item == nil || w.source.library.options.allowPlan != nil || v.LoginNote != "" || v.Login == on) ||
		!login && (v.Connect == on || on && (w.startupBlock() != "" || w.choiceDone != nil || w.importDone != nil || w.pending != nil)) {
		w.startupState.Error = "changed"
		return
	}

	// Never block Disconnect behind the sole SQLite connection.
	db, generation := w.source.DB, w.list.generation
	done := make(chan startupView, 1)
	w.startupDone = done
	w.startupState.Error = ""
	go func() {
		v.Error = ""
		if login {
			v.Login, v.LoginNote, v.Error = startupclient.Change(item, on)
		} else {
			op, cancel := context.WithTimeout(context.Background(), 4*timeout)
			defer cancel()
			if saveStartup(op, db, generation, on) {
				v.Connect = on
			} else {
				v.Error = "save"
			}
		}
		done <- v
	}()
}

func (w *profileWindow) startupFinished(v startupView) {
	w.startupState, w.startupDone = v, nil
	w.startupRevision++
}

func (w *profileWindow) closeStartup() {
	if w.startupDone != nil {
		w.startupFinished(<-w.startupDone)
	}
}
