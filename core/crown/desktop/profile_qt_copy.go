package desktop

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"ThroneCore/crown/desktop/routing"
	"ThroneCore/crown/desktop/storage"
)

const qtCopyDB = "qt-copy.sqlite"

// The single-instance owner supplies a private parent outside Qt. Only the
// wizard can confirm a report. A failed import never adopts an existing path.
func createQtCopy(ctx context.Context, dir string, confirmed *storage.PreflightReport) (ProfileSource, error) {
	var zero ProfileSource
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	if confirmed == nil || confirmed.Blocked() || confirmed.DB == nil || confirmed.DB.Integrity != "ok" {
		return zero, storage.ErrBlocked
	}
	if !qtCopyPath(dir, true) || !qtCopyPath(confirmed.Inventory.ConfigDir, false) {
		return zero, errProfileData
	}
	if _, err := os.Lstat(dir); err == nil {
		return zero, storage.ErrConflict
	} else if !os.IsNotExist(err) {
		return zero, errProfileData
	}
	parent := filepath.Dir(dir)
	// Never use the detached picker's Auto exception for a live library.
	stage, err := storage.SnapshotQtProfile(confirmed, parent, storage.DefaultSupport())
	if err != nil {
		for _, kind := range []error{storage.ErrBusy, storage.ErrBlocked, storage.ErrConflict,
			storage.ErrJournalPending, storage.ErrLinkEscape, storage.ErrSourceChanged, storage.ErrNoSpace} {
			if errors.Is(err, kind) {
				return zero, kind
			}
		}
		return zero, errProfileData
	}
	published := false
	defer func() {
		if !published {
			os.RemoveAll(stage)
		}
	}()
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	if transitionTree(stage, stage) != nil {
		return zero, errProfileData
	}
	settings := filepath.Join(stage, "crown.json")
	initial, err := os.ReadFile(settings)
	if err != nil || len(initial) == 0 || os.Remove(settings) != nil ||
		renameQtCopy(filepath.Join(stage, "crown.db"), filepath.Join(stage, qtCopyDB)) != nil {
		return zero, errProfileData
	}
	// Finish the catalog, interface and format stamp before the single
	// no-replace rename. Close SQLite first, including on Windows.
	src, err := attachQtCopy(ctx, stage, initial)
	if err != nil {
		return zero, err
	}
	if src.DB.Close() != nil || !qtCopyFile(filepath.Join(stage, qtCopyDB), false) || syncTransitionRoot(stage) != nil {
		return zero, errProfileData
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	if err := renameQtCopy(stage, dir); err != nil {
		if _, e := os.Lstat(dir); e == nil {
			return zero, storage.ErrConflict
		}
		return zero, errProfileData
	}
	published = true
	if syncTransitionRoot(parent) != nil {
		return zero, errProfileData
	}
	return openQtCopy(ctx, dir)
}

// openQtCopy never discovers or reads a Qt profile. Only an absent destination
// returns os.ErrNotExist. An incomplete library must stop startup. The caller
// owns the returned DB and still has to open protection before the window.
func openQtCopy(ctx context.Context, dir string) (ProfileSource, error) {
	if err := ctx.Err(); err != nil {
		return ProfileSource{}, err
	}
	if !qtCopyPath(dir, true) {
		return ProfileSource{}, errProfileData
	}
	st, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		return ProfileSource{}, os.ErrNotExist
	}
	if err != nil || !st.IsDir() || !privateLibraryEntry(dir, st) {
		return ProfileSource{}, errProfileData
	}
	for _, name := range []string{"library.sqlite", "crown.db", "crown.json", storage.LockFileName} {
		if _, err := os.Lstat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			return ProfileSource{}, errProfileData
		}
	}
	return attachQtCopy(ctx, dir, nil)
}

// Qt's installed directories need not have the private library's permissions.
func qtCopyPath(dir string, privateParent bool) bool {
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || filepath.Dir(dir) == dir || strings.Contains(dir, "?") {
		return false
	}
	if runtime.GOOS == "windows" && (len(filepath.VolumeName(dir)) != 2 || strings.Contains(dir[2:], ":")) {
		return false
	}
	for p := dir; filepath.Dir(p) != p; p = filepath.Dir(p) {
		name := filepath.Base(p)
		if !filepath.IsLocal(name) || runtime.GOOS == "windows" && strings.TrimRight(name, ". ") != name {
			return false
		}
		parent := filepath.Dir(p)
		st, err := os.Lstat(parent)
		if err != nil || st.Mode().Type() != os.ModeDir || privateParent && p == dir && !privateLibraryEntry(parent, st) {
			return false
		}
	}
	return true
}

// Refuse links, shared files and ambiguous SQLite sidecars before the driver
// can recover a journal. The application ID in the SQLite header (offset 68)
// separates this format from both unstamped Qt and fresh Simple (CRN1).
func qtCopyFile(path string, first bool) bool {
	for _, suffix := range []string{"-journal", "-wal", "-shm"} {
		info, err := os.Lstat(path + suffix)
		if os.IsNotExist(err) {
			continue
		}
		if first || err != nil || !info.Mode().IsRegular() || !privateLibraryEntry(path+suffix, info) {
			return false
		}
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || !privateLibraryEntry(path, info) {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	st, err := f.Stat()
	var header [72]byte
	if err != nil || !os.SameFile(info, st) {
		return false
	}
	_, err = io.ReadFull(f, header[:])
	want := "CRQ1"
	if first {
		want = "\x00\x00\x00\x00"
	}
	return err == nil && string(header[:16]) == "SQLite format 3\x00" && string(header[68:]) == want
}

func attachQtCopy(ctx context.Context, dir string, initial []byte) (ProfileSource, error) {
	var zero ProfileSource
	first := initial != nil
	path := filepath.Join(dir, qtCopyDB)
	if !qtCopyFile(path, first) {
		return zero, errProfileData
	}
	// mode=rw is essential: a missing file cannot become a new database.
	uri := url.URL{Scheme: "file", Path: filepath.ToSlash(path), RawQuery: "mode=rw"}
	if runtime.GOOS == "windows" {
		uri.Path = "/" + uri.Path
	}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return zero, errProfileData
	}
	db.SetMaxOpenConns(1)
	keep := false
	defer func() {
		if !keep {
			db.Close()
		}
	}()
	if _, err := db.ExecContext(ctx, "PRAGMA foreign_keys=ON; PRAGMA synchronous=FULL"); err != nil {
		return zero, errProfileData
	}
	if first {
		var ok bool
		// Never let an imported Simple row supersede the confirmed JSON or
		// the initial language. Preserve unrelated Qt tables and user_version.
		if db.QueryRowContext(ctx, `SELECT (SELECT application_id FROM pragma_application_id)=0
 AND NOT EXISTS(SELECT 1 FROM sqlite_schema WHERE type IN ('trigger','view') OR lower(name) GLOB 'crown_*')`).Scan(&ok) != nil || !ok {
			return zero, storage.ErrBlocked
		}
	} else {
		// Both constructors can seed missing rows. Require all three before
		// either runs, including an explicit "auto" when Qt had no language.
		var integrity string
		if db.QueryRowContext(ctx, "PRAGMA quick_check(1)").Scan(&integrity) != nil || integrity != "ok" {
			return zero, errProfileData
		}
		var p interfaceSettings
		if db.QueryRowContext(ctx, `SELECT language,theme,onboarded,refresh_hours
 FROM crown_interface JOIN crown_library USING(id) JOIN crown_records USING(id)
 WHERE id=1 AND revision>0 AND length(prefs)>0 AND length(records)>0
 AND (SELECT application_id FROM pragma_application_id)=0x43525131
 AND NOT EXISTS(SELECT 1 FROM sqlite_schema WHERE type IN ('trigger','view'))`).
			Scan(&p.Language, &p.Theme, &p.Onboarded, &p.RefreshHours) != nil || !p.valid() {
			return zero, errProfileData
		}
	}
	src, err := NewLibrarySource(ctx, db, initial, freshOptions(false))
	if err != nil {
		return zero, err
	}
	src.systemDir = dir
	list, err := src.load(ctx, nil)
	if err != nil {
		return zero, err
	}
	if list.view.State.Mode == routing.ModeAuto || list.view.Mode == routing.ModeAuto || list.routes != nil && list.routes.Mode == routing.ModeAuto {
		return zero, storage.ErrBlocked
	}
	if first {
		if _, err := readInterfaceSettings(ctx, db); err != nil {
			return zero, err
		}
		if _, err := db.ExecContext(ctx, "PRAGMA application_id=0x43525131"); err != nil {
			return zero, errProfileData
		}
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	keep = true
	return src, nil
}
