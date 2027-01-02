package desktop

import (
	"context"
	"database/sql"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"strconv"

	"ThroneCore/crown/desktop/shortcuts"
)

// Only two single-chord settings in the fresh, private library. No Qt
// settings, local menu bindings or retired action names enter this row.
type hotkeyView struct {
	Revision     string `json:"revision"`
	Show         string `json:"show"`
	Toggle       string `json:"toggle"`
	ShowActive   bool   `json:"show_active"`
	ToggleActive bool   `json:"toggle_active"`
	Supported    bool   `json:"supported"`
	Saving       bool   `json:"saving"`
	Error        string `json:"error"`

	// A failed Disable is different from an inactive registration. Only
	// the committed result of a deliberate edit can clear its warning.
	ShowDisablePending   bool `json:"show_disable_pending,omitempty"`
	ToggleDisablePending bool `json:"toggle_disable_pending,omitempty"`
}

type hotkeyEdit struct {
	Revision string           `json:"revision"`
	Action   shortcuts.Action `json:"action"`
	Sequence *string          `json:"sequence"`
}

func (edit *hotkeyEdit) decode(raw json.RawMessage) bool {
	if jsonv2.Unmarshal(raw, edit, jsonv2.RejectUnknownMembers(true)) != nil ||
		edit.Sequence == nil || len(*edit.Sequence) > 96 ||
		(edit.Action != shortcuts.ShowMainWindow && edit.Action != shortcuts.ToggleConnection) {
		return false
	}
	n, err := strconv.ParseInt(edit.Revision, 10, 64)
	return err == nil && n > 0 && strconv.FormatInt(n, 10) == edit.Revision
}

type hotkeySession interface {
	Actions() <-chan shortcuts.Action
	Close()
}

type hotkeyStart func(map[string]string) (hotkeySession, map[shortcuts.Action]error)

type hotkeyResult struct {
	view    hotkeyView
	session hotkeySession
}

type hotkeyOwner struct {
	current hotkeyResult
	start   hotkeyStart
	done    <-chan hotkeyResult
}

func (v hotkeyView) settings() map[string]string {
	return map[string]string{"hk_mw": v.Show, "hk_startstop": v.Toggle}
}

func hotkeyError(failures map[shortcuts.Action]error) string {
	for _, action := range []shortcuts.Action{shortcuts.ShowMainWindow, shortcuts.ToggleConnection} {
		if err := failures[action]; err != nil {
			switch {
			case errors.Is(err, shortcuts.ErrInvalid):
				return "invalid"
			case errors.Is(err, shortcuts.ErrConflict):
				return "conflict"
			default:
				return "unavailable"
			}
		}
	}
	return ""
}

// Register only requested chords. An unrelated edit must not retry a
// previously failed registration or rearm a lost desktop session.
func (v hotkeyView) register(start hotkeyStart) hotkeyResult {
	settings := v.settings()
	if !v.ShowActive {
		delete(settings, "hk_mw")
	}
	if !v.ToggleActive {
		delete(settings, "hk_startstop")
	}
	v.Error = ""
	if len(settings) == 0 {
		return hotkeyResult{view: v}
	}
	session, failed := start(settings)
	v.ShowActive = v.ShowActive && failed[shortcuts.ShowMainWindow] == nil
	v.ToggleActive = v.ToggleActive && failed[shortcuts.ToggleConnection] == nil
	v.Error = hotkeyError(failed)
	return hotkeyResult{v, session}
}

func (r hotkeyResult) close() {
	if r.session != nil {
		r.session.Close()
	}
}

// SQLite stores this definition after "CREATE TABLE", omitting IF NOT EXISTS.
// Personal removal accepts only this exact private table in its dependency check.
const hotkeyTable = `crown_hotkeys(
 id INTEGER PRIMARY KEY CHECK(id=1), revision INTEGER NOT NULL CHECK(revision>0),
 show_key TEXT NOT NULL, toggle_key TEXT NOT NULL) STRICT`

// Called once by the primary owner after opening its private library,
// never on renderer replacement. An explicit VM override is ephemeral.
func (h *hotkeyOwner) open(ctx context.Context, src ProfileSource, supported bool, start hotkeyStart) {
	h.start = start
	if !src.supportsSelectors() || src.library.options.allowPlan != nil && (src.Shortcuts["hk_mw"] != "" || src.Shortcuts["hk_startstop"] != "") {
		session, failed := start(src.Shortcuts)
		h.current = hotkeyResult{hotkeyView{Error: hotkeyError(failed)}, session}
		return
	}
	v := hotkeyView{Revision: "1", Supported: supported}
	db := src.DB
	_, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS `+hotkeyTable+`;
 INSERT INTO crown_hotkeys VALUES(1,1,'','') ON CONFLICT(id) DO NOTHING`)
	if err != nil || db.QueryRowContext(ctx, "SELECT revision,show_key,toggle_key FROM crown_hotkeys WHERE id=1").Scan(&v.Revision, &v.Show, &v.Toggle) != nil {
		h.current.view = hotkeyView{Revision: "1", Error: "read"}
		return
	}
	if _, failed := shortcuts.Parse(v.settings()); len(failed) > 0 {
		h.current.view = hotkeyView{Revision: "1", Error: "read"}
		return
	}
	v.ShowActive = supported && v.Show != ""
	v.ToggleActive = supported && v.Toggle != ""
	h.current = v.register(start)
}

func (h *hotkeyOwner) pages(p *pagesView) {
	v := h.current.view
	if v.Revision != "" {
		v.Saving = h.done != nil
		// Older stream-4 renderers know the generic warning only.
		// Never overwrite a distinct edit or registration error.
		if v.Error == "" && (v.ShowDisablePending || v.ToggleDisablePending) {
			v.Error = "disable"
		}
		p.Hotkeys = &v
	}
}

func (h *hotkeyOwner) lost() {
	h.current.close()
	h.current.session = nil
	v := &h.current.view
	v.ShowActive, v.ToggleActive, v.Error = false, false, "unavailable"
}

func (h *hotkeyOwner) close() {
	if h.done != nil {
		h.current, h.done = <-h.done, nil
	}
	h.current.close()
}

func (w *profileWindow) editHotkey(ctx context.Context, edit hotkeyEdit) {
	h := &w.hotkeys
	v := &h.current.view
	if !w.state.Visible || !w.source.supportsSelectors() || ctx.Err() != nil || h.done != nil ||
		v.Revision == "" || v.Error == "read" || edit.Sequence == nil {
		return
	}
	if edit.Revision != v.Revision {
		v.Error = "changed"
		return
	}
	on := *edit.Sequence != ""
	if on && !v.Supported {
		v.Error = "unavailable"
		return
	}
	next := *v
	switch edit.Action {
	case shortcuts.ShowMainWindow:
		next.Show, next.ShowActive = *edit.Sequence, on
		next.ShowDisablePending = false
	case shortcuts.ToggleConnection:
		next.Toggle, next.ToggleActive = *edit.Sequence, on
		next.ToggleDisablePending = false
	default:
		return
	}
	if _, failed := shortcuts.Parse(next.settings()); len(failed) != 0 {
		v.Error = hotkeyError(failed)
		return
	}
	if next == *v {
		return
	}
	// Transfer the old session to one worker. Neither a stale key nor
	// an uncommitted candidate can be dispatched during replacement.
	old, start, db := h.current, h.start, w.source.DB
	done := make(chan hotkeyResult, 1)
	h.current.session, h.done = nil, done
	v.ShowActive, v.ToggleActive, v.Error = false, false, ""
	go func() { done <- old.replace(db, start, next, on) }()
}

func (old hotkeyResult) replace(db *sql.DB, start hotkeyStart, next hotkeyView, on bool) hotkeyResult {
	old.close()
	candidate := next.register(start)
	issue := candidate.view.Error
	if issue == "" || !on {
		// Disabling must work even when the remaining shortcut became
		// unavailable. The UI distinguishes saved from active bindings.
		ctx, cancel := context.WithTimeout(context.Background(), 4*timeout)
		defer cancel()
		prev := old.view
		result, err := db.ExecContext(ctx, `UPDATE crown_hotkeys SET revision=revision+1,show_key=?,toggle_key=?
 WHERE id=1 AND revision=? AND show_key=? AND toggle_key=?`, next.Show, next.Toggle, prev.Revision, prev.Show, prev.Toggle)
		if changedOne(result, err) {
			revision, _ := strconv.ParseInt(prev.Revision, 10, 64)
			candidate.view.Revision = strconv.FormatInt(revision+1, 10)
			return candidate
		}
		// Rejected writes cannot resolve an earlier opt-out. A
		// rejected Disable also needs a warning for its own action.
		showPending := prev.ShowDisablePending || (prev.Show != "" && next.Show == "")
		togglePending := prev.ToggleDisablePending || (prev.Toggle != "" && next.Toggle == "")
		issue = "save"
		if err == nil {
			// A different writer changed consent. Do not restore or
			// adopt either set of keys without reopening the library.
			candidate.close()
			return hotkeyResult{view: hotkeyView{
				Revision: prev.Revision, Error: "read",
				ShowDisablePending: showPending, ToggleDisablePending: togglePending,
			}}
		}
		if !on {
			// Respect opt-out in memory even if storage failed. Keep the
			// confirmed disk values visible for a second disable attempt.
			candidate.view.Show, candidate.view.Toggle = prev.Show, prev.Toggle
			candidate.view.ShowDisablePending, candidate.view.ToggleDisablePending = showPending, togglePending
			if candidate.view.Error == "" {
				candidate.view.Error = "disable"
			}
			return candidate
		}
	}
	candidate.close()
	restored := old.view.register(start)
	if restored.view.Error == "" {
		restored.view.Error = issue
	}
	return restored
}
