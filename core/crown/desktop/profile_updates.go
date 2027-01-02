package desktop

import (
	"context"
	"database/sql"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"runtime"
	"strconv"
	"time"

	"ThroneCore/crown/update"
)

// The private library owns only preferences and version checks. Never pass
// release notes, links, download metadata or transport errors to the renderer.
type updateView struct {
	Revision  string `json:"revision"`
	Current   string `json:"current"`
	Supported bool   `json:"supported"`
	Automatic bool   `json:"automatic"`
	Wifi      bool   `json:"wifi"`
	Preview   bool   `json:"preview"`
	Status    string `json:"status"`
	Offer     string `json:"offer"`
	Retry     string `json:"retry"`
}

type updateEdit struct {
	revision, key string
	enabled       bool
}

func (e *updateEdit) decode(raw json.RawMessage) bool {
	var fields map[string]json.RawMessage
	if jsonv2.Unmarshal(raw, &fields) != nil || len(fields) != 2 || jsonv2.Unmarshal(fields["revision"], &e.revision) != nil {
		return false
	}
	n, err := strconv.ParseInt(e.revision, 10, 64)
	if err != nil || n < 1 || strconv.FormatInt(n, 10) != e.revision {
		return false
	}
	for _, k := range []string{"check", "automatic", "wifi", "preview"} {
		if b, ok := fields[k]; ok && (string(b) == "true" || string(b) == "false" && k != "check") {
			e.key, e.enabled = k, string(b) == "true"
			return true
		}
	}
	return false
}

type updateOwner struct {
	view     updateView
	db       *sql.DB
	checker  *update.Checker
	platform string
	timer    <-chan time.Time
	saved    <-chan updateView
	checked  <-chan updateResult
	cancel   context.CancelFunc
}

type updateResult struct{ status, offer string }

// Keep the exact private definition shared with the card dependency guard.
// SQLite omits IF NOT EXISTS in sqlite_schema.
const updateTable = `crown_updates(
 id INTEGER PRIMARY KEY CHECK(id=1), revision INTEGER NOT NULL CHECK(revision>0),
 automatic INTEGER NOT NULL CHECK(automatic IN (0,1)),
 wifi INTEGER NOT NULL CHECK(wifi IN (0,1)),
 preview INTEGER CHECK(preview IN (0,1))) STRICT`

// Keep the build default distinct from an explicit choice, even across a
// change of build. Like Qt, development builds default to preview.
func (u *updateOwner) open(ctx context.Context, db *sql.DB, current string, checker *update.Checker) {
	u.db = db
	v := &u.view
	v.Revision, v.Status = "1", "read"
	version, err := update.ParseVersion(current)
	if err == nil {
		v.Current = current
	}
	u.platform = map[string]string{"darwin/arm64": "macos-arm64", "linux/amd64": "linux-x64", "windows/amd64": "windows-x64"}[runtime.GOOS+"/"+runtime.GOARCH]
	_, err = db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS `+updateTable+`;
 INSERT INTO crown_updates VALUES(1,1,1,1,NULL) ON CONFLICT(id) DO NOTHING`)
	var preview sql.NullBool
	if err != nil || db.QueryRowContext(ctx, "SELECT revision,automatic,wifi,preview FROM crown_updates WHERE id=1").Scan(&v.Revision, &v.Automatic, &v.Wifi, &preview) != nil {
		return
	}
	v.Preview = preview.Bool || !preview.Valid && (v.Current == "" || !version.Stable())
	v.Status = "idle"
	if checker != nil && v.Current != "" && u.platform != "" {
		u.checker, v.Supported = checker, true
		u.schedule(time.Minute)
	}
}

func (u *updateOwner) schedule(delay time.Duration) {
	u.timer = nil
	if u.view.Automatic && u.view.Supported {
		u.timer = time.After(delay)
	}
}

func (u *updateOwner) stopCheck() {
	if u.cancel != nil {
		u.cancel()
		u.cancel, u.checked = nil, nil
	}
}

func (u *updateOwner) close() {
	u.stopCheck()
	u.timer = nil
	if u.saved != nil {
		u.view = <-u.saved
		u.saved = nil
	}
}

func (u *updateOwner) edit(ctx context.Context, e updateEdit) {
	v := u.view
	if ctx.Err() != nil || u.db == nil || v.Status == "read" || u.saved != nil || e.revision != v.Revision || v.Retry != "" && v.Retry != e.key {
		return
	}
	switch e.key {
	case "check":
		if e.enabled && v.Status != "save" {
			u.check(ctx, true)
		}
		return
	case "automatic":
		v.Automatic = e.enabled
	case "wifi":
		if !v.Automatic {
			return
		}
		v.Wifi = e.enabled
	case "preview":
		v.Preview = e.enabled
	default:
		return
	}
	if v == u.view {
		return
	}
	// Stop using old consent immediately. Even a failed write cannot restart
	// a check under the old policy until the user resolves the failed save.
	u.stopCheck()
	u.timer = nil
	u.view.Status, u.view.Offer = "saving", ""
	done := make(chan updateView, 1)
	u.saved = done
	db, prev := u.db, u.view
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 4*timeout)
		defer cancel()
		err := db.QueryRowContext(ctx, `UPDATE crown_updates SET automatic=?,wifi=?,
 preview=CASE WHEN ? THEN ? ELSE preview END, revision=revision+1
 WHERE id=1 AND revision=? RETURNING revision`, v.Automatic, v.Wifi, e.key == "preview", v.Preview, e.revision).Scan(&v.Revision)
		if err != nil {
			prev.Status, prev.Retry = "save", e.key
			done <- prev
			return
		}
		v.Status, v.Offer, v.Retry = "idle", "", ""
		done <- v
	}()
}

func (u *updateOwner) committed(v updateView) {
	u.saved = nil
	u.view = v
	if v.Status == "idle" {
		u.schedule(time.Minute)
	}
}

func (u *updateOwner) check(ctx context.Context, manual bool) {
	v := &u.view
	if ctx.Err() != nil || u.saved != nil || u.checked != nil || v.Status == "read" || v.Status == "save" || !manual && !v.Automatic {
		return
	}
	if !v.Supported || u.checker == nil {
		v.Status = "unavailable"
		return
	}
	req := update.Request{Current: v.Current, Platform: u.platform, AllowPreview: v.Preview}
	done := make(chan updateResult, 1)
	ctx, u.cancel = context.WithCancel(ctx)
	v.Status, v.Offer = "checking", ""
	u.checked = done
	checker := u.checker
	go func() {
		offer, err := checker.Check(ctx, req)
		switch {
		case err != nil || ctx.Err() != nil:
			done <- updateResult{status: "failed"}
		case offer == nil:
			done <- updateResult{status: "current"}
		default:
			done <- updateResult{status: "available", offer: offer.Version.String()}
		}
	}()
}

func (u *updateOwner) finished(r updateResult) {
	u.stopCheck()
	u.view.Status, u.view.Offer = r.status, r.offer
}
