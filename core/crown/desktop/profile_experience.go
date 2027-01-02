package desktop

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"

	"ThroneCore/crown/desktop/catalog"
	"ThroneCore/crown/desktop/routing"
	"ThroneCore/crown/desktop/storage"
)

// The switch belongs to the committed library snapshot. The experience
// itself belongs only to the private directory of this installation.
type experienceSettings struct {
	learning bool
	kept     *atomic.Bool
}

type experienceView struct {
	Revision  string `json:"revision"`
	Available bool   `json:"available"`
	Enabled   bool   `json:"enabled"`
	Editable  bool   `json:"editable"`
	Saved     bool   `json:"saved"`
}

type experienceChange struct {
	action   string
	revision int64
}

func (c *experienceChange) decode(raw json.RawMessage) bool {
	var fields map[string]string
	if jsonv2.Unmarshal(raw, &fields) != nil || len(fields) != 2 {
		return false
	}
	rev, err := strconv.ParseInt(fields["revision"], 10, 64)
	if err != nil || rev <= 0 || strconv.FormatInt(rev, 10) != fields["revision"] {
		return false
	}
	switch fields["action"] {
	case "on", "off", "reset":
		*c = experienceChange{fields["action"], rev}
		return true
	}
	return false
}

func learningEnabled(prefs []byte) (bool, error) {
	var obj map[string]json.RawMessage
	if jsonv2.Unmarshal(prefs, &obj) != nil || obj == nil {
		return false, errProfileData
	}
	switch string(obj["auto_learning"]) {
	case "", "true":
		return true, nil
	case "false":
		return false, nil
	}
	return false, errProfileData
}

// Reject links, shared paths and non-regular files before MemoryKeeper
// can follow a parent directory or return any bytes to a child.
func experiencePath(dir string) (path string, exists, safe bool) {
	path = filepath.Join(dir, filepath.FromSlash(routing.MemoryPath))
	for _, name := range []string{dir, filepath.Dir(path), path} {
		st, err := os.Lstat(name)
		if os.IsNotExist(err) && name != dir {
			return path, false, true
		}
		if err != nil || !privateLibraryEntry(name, st) || (name == path && !st.Mode().IsRegular()) || (name != path && !st.IsDir()) {
			return "", false, false
		}
	}
	return path, true, true
}

func (src ProfileSource) readExperience(ctx context.Context, tx *sql.Tx, l *profileList) error {
	if !src.supportsSelectors() || src.library.options.allowPlan != nil {
		return nil
	}
	var prefs []byte
	var revision int64
	if tx.QueryRowContext(ctx, readLibrarySettings).Scan(&revision, &prefs) != nil {
		return errProfileData
	}
	enabled, err := learningEnabled(prefs)
	if err != nil {
		return err
	}
	_, exists, safe := experiencePath(src.systemDir)
	if safe {
		l.kept = new(atomic.Bool)
		l.kept.Store(exists)
		l.learning = enabled
	}
	return nil
}

func (w *profileWindow) experienceView() *experienceView {
	if !w.source.supportsSelectors() || w.list.generation <= 0 {
		return nil
	}
	v := &experienceView{Revision: strconv.FormatInt(w.list.generation, 10)}
	if w.source.library.options.allowPlan == nil && w.list.kept != nil && !w.list.protection.Tun {
		v.Available, v.Enabled, v.Saved = true, w.list.learning, w.list.kept.Load()
		v.Editable = w.state.Visible && !w.lockedRows() && w.choiceDone == nil && w.routeJob == nil && w.state.Error != "restore_required"
	}
	return v
}

// Editing while disconnected also makes reset definitive. There is no
// old child or outstanding keeper that can repopulate the file afterwards.
func (w *profileWindow) experienceCommand(ctx context.Context, c experienceChange) {
	v := w.experienceView()
	if v == nil || !v.Editable || c.revision != w.list.generation || ctx.Err() != nil {
		return
	}
	switch c.action {
	case "on", "off":
		if (c.action == "on") == v.Enabled {
			return
		}
	case "reset":
		if !v.Saved {
			return
		}
	default:
		return
	}
	before, src := w.list, w.source
	op, cancel := context.WithCancel(ctx)
	done := make(chan choiceResult, 1)
	w.choiceDone, w.cancelChoice = done, cancel
	go func() {
		next, err := src.saveExperience(op, before, c)
		done <- choiceResult{list: next, err: err}
	}()
}

func (src ProfileSource) saveExperience(ctx context.Context, l profileList, c experienceChange) (profileList, error) {
	fail := func() (profileList, error) { return profileList{}, catalog.ErrChanged }
	if !src.supportsSelectors() || src.library.options.allowPlan != nil || l.kept == nil || c.revision != l.generation {
		return fail()
	}
	tx, err := src.DB.BeginTx(ctx, nil)
	if err != nil {
		return fail()
	}
	defer tx.Rollback()
	var rev int64
	var prefs []byte
	if tx.QueryRowContext(ctx, readLibrarySettings).Scan(&rev, &prefs) != nil || rev != c.revision || sha256.Sum256(prefs) != l.settings {
		return fail()
	}
	old, err := learningEnabled(prefs)
	if err != nil || old != l.learning {
		return fail()
	}
	next := prefs
	switch c.action {
	case "on", "off":
		l.learning = c.action == "on"
		delta, _ := json.Marshal(map[string]bool{"auto_learning": l.learning})
		next, err = storage.MergeCrownJSON(prefs, delta)
		if err != nil {
			return fail()
		}
	case "reset":
		if !l.kept.Load() {
			return fail()
		}
	default:
		return fail()
	}
	if updateLibrarySettings(ctx, tx, rev, prefs, next) != nil || ctx.Err() != nil {
		return fail()
	}
	if c.action == "reset" {
		path, exists, safe := experiencePath(src.systemDir)
		if !safe || exists && os.Remove(path) != nil {
			return fail()
		}
		l.kept.Store(false)
	}
	if tx.Commit() != nil {
		return fail()
	}
	l.generation++
	l.settings = sha256.Sum256(next)
	return l, nil
}
