package desktop

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"ThroneCore/crown/desktop/routing"
	"ThroneCore/crown/desktop/storage"
)

// RunQtWizard opens only the private VM fixture. The wizard never starts
// a connection, service, tray, or the ordinary profile library.
func RunQtWizard(ctx context.Context) error {
	root, err := transitionRoot()
	if err != nil {
		return errProfileData
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return errUI
	}
	w := qtWizard{dir: filepath.Dir(exe), dialog: (*QtReturn).RunDialog}
	if err := w.serve(ctx, root); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errUI
	}
	return nil
}

type qtWizard struct {
	dir     string
	frames  <-chan string
	send    func(string) bool
	closeUI func()
	dialog  transitionDialog

	scope  *transitionScope
	q      *QtReturn
	phase  string
	lang   string
	picker wizardPicker
}

func (w *qtWizard) stop() {
	if w.closeUI != nil {
		w.closeUI()
		w.closeUI = nil
	}
}

func wizardBlocker(r *storage.PreflightReport) string {
	findings := r.Findings
	if r.DB != nil {
		findings = append(findings, r.DB.Findings...)
	}
	for _, f := range findings {
		if f.Severity != storage.Blocker {
			continue
		}
		switch f.Code {
		case "connection_method", "tun", "system_proxy":
			return "unsupported-method"
		case "traffic_mode", "custom_route", "route_auto_update":
			return "unsupported-route"
		}
		if strings.HasPrefix(f.Code, "active_route") {
			return "unsupported-route"
		}
	}
	return "unsupported"
}

// Compatibility blockers can still be explained in the user's language.
func qtDialogLanguage(r *storage.PreflightReport) string {
	if r == nil || r.DB == nil || r.DB.Integrity != "ok" {
		return ""
	}
	switch r.DB.Settings["language"] {
	case "4":
		return "ru"
	case "1":
		return "en"
	}
	return ""
}

// No storage.Open or .lock write until the user asks to begin or return.
func (w *qtWizard) inspect(root string) string {
	w.lang = ""
	if transitionTree(root, filepath.Join(root, "config")) != nil {
		return "failed"
	}
	t, err := inspectTransition(root)
	if err != nil {
		return "failed"
	}
	r, err := storage.PreflightQtChoice(t.config, root)
	if err != nil || !t.unchanged() {
		return "failed"
	}
	w.scope = t
	w.lang = qtDialogLanguage(r)
	if r.Blocked() || r.DB == nil || r.DB.Integrity != "ok" {
		if t.ref != "" {
			return "limited"
		}
		return wizardBlocker(r)
	}
	if t.ref != "" {
		return "resume"
	}
	return "intro"
}

func (w *qtWizard) serve(ctx context.Context, root string) (err error) {
	defer func() {
		w.stop()
		if w.q != nil {
			if closeErr := w.q.session.Close(); closeErr != nil {
				err = closeErr
			}
		}
	}()
	if err := ctx.Err(); err != nil {
		return err
	}
	w.phase = w.inspect(root)
	if w.dir != "" {
		if err := ctx.Err(); err != nil {
			return err
		}
		u, err := launchRenderer(w.dir, nil, false, w.lang, "--qt-wizard")
		if err != nil {
			return errUI
		}
		go u.read(frameLimit, frame)
		w.frames, w.closeUI = u.frames, u.close
		w.send = func(line string) bool { return u.send(line) }
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		var nonce [16]byte
		rand.Read(nonce[:])
		token := hex.EncodeToString(nonce[:])
		line := "WIZARD 1 " + token + " " + w.phase
		if w.phase == "pick" || w.phase == "changed" {
			p := &w.picker
			line += fmt.Sprintf(" %x %x %d %d", p.current.label, p.rows[p.index].label, p.index+1, len(p.rows))
		}
		if len(line) >= frameLimit || !w.send(line) {
			return errUI
		}
		var action string
		select {
		case <-ctx.Done():
			return ctx.Err()
		case msg, ok := <-w.frames:
			if !ok || len(msg) >= frameLimit {
				return errUI
			}
			var valid bool
			action, valid = strings.CutPrefix(msg, "CHOOSE 1 "+token+" ")
			if !valid {
				return errUI
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if action == "exit" {
			return nil
		}
		if err := w.choose(ctx, action); err != nil {
			return err
		}
		if w.closeUI == nil {
			return nil
		}
	}
}

func (w *qtWizard) acquire(ctx context.Context, edit bool) bool {
	q, err := w.scope.acquire(ctx, edit)
	if err != nil {
		w.phase = "failed"
		if errors.Is(err, storage.ErrBusy) {
			w.phase = "busy"
		}
		return false
	}
	w.q = q
	return true
}

func (w *qtWizard) choose(ctx context.Context, action string) error {
	picking := w.phase == "pick" || w.phase == "changed"
	naming := w.phase == "archive" || w.phase == "invalid" || w.phase == "taken"
	switch {
	case action == "begin" && (w.phase == "intro" || w.phase == "resume"):
		if w.acquire(ctx, true) {
			w.load(ctx, false)
		}
	case picking && (action == "next" || action == "prev") && len(w.picker.rows) > 1:
		n := len(w.picker.rows)
		step := 1
		if action == "prev" {
			step = n - 1
		}
		w.picker.index = (w.picker.index + step) % n
		w.phase = "pick"
	case picking && action == "select":
		// The renderer cannot supply either ID. Bind its action to both
		// displayed rows and the exact database and preference revision.
		p := &w.picker
		fresh, err := w.readPicker(ctx)
		if err != nil || !p.matches(fresh) || w.q.Select(ctx, p.current.id, p.rows[p.index].id) != nil {
			w.phase = "failed"
			return nil
		}
		w.load(ctx, true)
	case action == "return" && (picking || w.phase == "single" || w.phase == "resume" || w.phase == "limited"):
		if w.q == nil && !w.acquire(ctx, false) {
			return nil
		}
		if !w.scope.unchanged() {
			w.phase = "failed"
			return nil
		}
		switch w.q.returnPhase(ctx) {
		case "ready":
			return w.switchDialog(ctx, "")
		case "incompatible", "blocked":
			w.phase = "archive"
		default:
			w.phase = "failed"
		}
	case naming && strings.HasPrefix(action, "name "):
		raw := strings.TrimPrefix(action, "name ")
		leaf, err := hex.DecodeString(raw)
		if err != nil || raw == "" || raw != strings.ToLower(raw) || !utf8.Valid(leaf) {
			return errUI
		}
		if !ValidQtArchiveName(string(leaf)) {
			w.phase = "invalid"
			return nil
		}
		if !w.scope.unchanged() {
			w.phase = "failed"
			return nil
		}
		path := filepath.Join(w.scope.root, string(leaf))
		if _, err := os.Lstat(path); err == nil {
			w.phase = "taken"
		} else if !os.IsNotExist(err) {
			w.phase = "failed"
		} else {
			return w.switchDialog(ctx, path)
		}
	default:
		return errUI
	}
	return nil
}

func (w *qtWizard) switchDialog(ctx context.Context, path string) error {
	// EOF and reap the wizard before starting the existing return renderer.
	// The exclusive owner survives both windows, including cancellation.
	w.stop()
	_, err := w.scope.returnDialog(ctx, w.q, path, w.dialog)
	return err
}

type wizardRow struct {
	id    int64
	label string
}

type wizardPicker struct {
	current  wizardRow
	rows     []wizardRow
	index    int
	sources  map[string]string
	settings [32]byte
}

func (p wizardPicker) matches(fresh wizardPicker) bool {
	return p.current == fresh.current && p.settings == fresh.settings && maps.Equal(p.sources, fresh.sources) &&
		len(p.rows) == len(fresh.rows) && p.rows[p.index] == fresh.rows[p.index]
}

func wizardLabel(name string, id int64) string {
	suffix := "#" + strconv.FormatInt(id, 10)
	// Avoid URL, path, or credential-shaped names. A visible ID alone
	// remains unique even if all other characters were stripped.
	if strings.ContainsAny(name, "/\\:@") {
		return suffix
	}
	var b strings.Builder
	for _, r := range name {
		if !unicode.IsPrint(r) || r == utf8.RuneError {
			continue
		}
		if b.Len()+utf8.RuneLen(r)+1+len(suffix) > 80 {
			break
		}
		b.WriteRune(r)
	}
	if label := strings.TrimSpace(b.String()); label != "" {
		return label + " " + suffix
	}
	return suffix
}

func (w *qtWizard) load(ctx context.Context, changed bool) {
	p, err := w.readPicker(ctx)
	switch {
	case err != nil:
		w.phase = "failed"
	case changed:
		if len(p.rows) == 0 || p.current != w.picker.rows[w.picker.index] {
			w.phase = "failed"
			return
		}
		w.picker, w.phase = p, "changed"
	case len(p.rows) == 0:
		w.phase = "single"
	default:
		w.picker, w.phase = p, "pick"
	}
}

func (w *qtWizard) readPicker(ctx context.Context) (wizardPicker, error) {
	var p wizardPicker
	if !w.scope.unchanged() {
		return p, errProfileData
	}
	switch w.q.returnPhase(ctx) {
	case "failed":
		return p, errProfileData
	case "ready":
	default:
		return p, nil
	}
	dir, err := os.MkdirTemp(w.scope.root, "wizard-")
	if err != nil {
		return p, err
	}
	defer os.RemoveAll(dir)
	prefs, err := readPrivate(filepath.Join(w.scope.config, "crown.json"))
	if err != nil {
		return p, err
	}
	snap, report, err := w.q.session.SnapshotQtChoice(dir, prefs)
	if err != nil || report.Blocked() || report.Integrity != "ok" {
		return p, errProfileData
	}
	db, err := sql.Open("sqlite", snap.Path)
	if err != nil {
		return p, err
	}
	defer db.Close()
	src := ProfileSource{DB: db, Settings: func(context.Context) ([]byte, error) { return prefs, nil }}
	list, err := src.loadQtChoice(ctx, nil)
	if err != nil {
		return p, err
	}
	sel := list.view.Selection
	if list.port == 0 || sel.Stored.Kind != routing.ChoiceServer || sel.Lost != "" || sel.Stored != sel.Effective {
		return p, nil
	}
	p.sources, p.settings = snap.Sources, list.settings
	for _, r := range list.rows {
		id, ok := list.ids[r.ID]
		if !ok || r.Availability != available || id <= 0 || id >= 1<<31 {
			continue
		}
		row := wizardRow{id, wizardLabel(r.Name, id)}
		if r.Selected && id == sel.Stored.Server {
			p.current = row
		} else if r.Selectable {
			p.rows = append(p.rows, row)
		}
	}
	if p.current.id == 0 || len(p.rows) > 32768 {
		return wizardPicker{}, errProfileData
	}
	return p, nil
}
