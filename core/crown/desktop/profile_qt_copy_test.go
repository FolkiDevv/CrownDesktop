package desktop

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"ThroneCore/crown/desktop/catalog"
	"ThroneCore/crown/desktop/connection"
	"ThroneCore/crown/desktop/storage"
)

func qtCopyFixture(t *testing.T, language string) (qtClientCase, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	qtClientOK(t, err)
	config := qtClientCase{dir: filepath.Join(root, "Qt")}
	for name, data := range qtClientSeed(t).files(t) {
		if !strings.HasPrefix(name, "crown/return/") {
			qtClientWrite(t, config.dir, name, data)
		}
	}
	qtClientWrite(t, config.dir, storage.LockFileName, []byte("{ \"mode\": \"qt-gui\" }\n"))
	if language != "" {
		qtClientSQL(t, config.dir, "INSERT INTO settings VALUES ('language','"+language+"')")
	}
	parent := filepath.Join(root, "Личные #100%")
	qtClientOK(t, os.Mkdir(parent, 0700))
	return config, filepath.Join(parent, "Simple")
}

// qtClientCase.files normally excludes the lock, which must also survive
// this operation byte for byte.
func qtCopyInputs(t *testing.T, c qtClientCase) map[string][]byte {
	t.Helper()
	files := c.files(t)
	lock, err := os.ReadFile(filepath.Join(c.dir, storage.LockFileName))
	qtClientOK(t, err)
	files[storage.LockFileName] = lock
	return files
}

func confirmQtCopy(t *testing.T, c qtClientCase, dir string, support storage.Support) *storage.PreflightReport {
	t.Helper()
	rep, err := storage.Preflight(c.dir, filepath.Dir(dir), support)
	qtClientOK(t, err)
	if rep.Blocked() || rep.DB == nil {
		t.Fatal("fixture failed preflight")
	}
	return rep
}

func TestQtCopyLanguageAndReopen(t *testing.T) {
	for _, tc := range []struct{ value, want, next string }{
		{"4", "ru", "en"}, {"1", "en", "ru"}, {"", "auto", "en"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			ctx := t.Context()
			c, dir := qtCopyFixture(t, tc.value)
			before := qtCopyInputs(t, c)
			rep := confirmQtCopy(t, c, dir, storage.DefaultSupport())
			src, err := createQtCopy(ctx, dir, rep)
			qtClientOK(t, err)
			defer src.DB.Close()
			if src.systemDir != dir || src.library == nil || src.library.firstWelcome {
				t.Fatal("wrong owner or first-run state")
			}
			var raw []byte
			var rev int64
			qtClientOK(t, src.DB.QueryRow(readLibrarySettings).Scan(&rev, &raw))
			if rev != 1 || string(raw) != qtClientPrefs {
				t.Fatal("changed the original preferences")
			}
			var complete bool
			qtClientOK(t, src.DB.QueryRow(`SELECT
 (SELECT count(*) FROM profiles)=4 AND (SELECT count(*) FROM groups)=1
 AND (SELECT count(*) FROM otp_profiles)=1
 AND (SELECT payload FROM future_table WHERE id=8)=X'00CAFE00FF'
 AND (SELECT type FROM profiles WHERE id=77)='external_core'`).Scan(&complete))
			if !complete {
				t.Fatal("lost Qt records outside the selected server")
			}
			p, err := readInterfaceSettings(ctx, src.DB)
			qtClientOK(t, err)
			next := p
			next.Language = tc.next
			if p.Language != tc.want || !writeInterface(ctx, src.DB, p, next) {
				t.Fatal("incorrect initial language or failed edit")
			}
			qtClientOK(t, src.DB.Close())
			if rival, err := createQtCopy(ctx, dir, rep); err != storage.ErrConflict || rival.DB != nil {
				t.Fatal("accepted a second import over a published copy", err)
			}
			if !reflect.DeepEqual(before, qtCopyInputs(t, c)) {
				t.Fatal("modified Qt during import or editing")
			}
			// Remove access to the original path before a normal restart.
			hidden := c.dir + "-offline"
			qtClientOK(t, os.Rename(c.dir, hidden))
			again, err := openQtCopy(ctx, dir)
			qtClientOK(t, err)
			defer again.DB.Close()
			got, err := readInterfaceSettings(ctx, again.DB)
			qtClientOK(t, err)
			var original string
			qtClientOK(t, again.DB.QueryRow("SELECT coalesce((SELECT value FROM settings WHERE key='language'),'')").Scan(&original))
			list, err := again.load(ctx, nil)
			qtClientOK(t, err)
			if got != next || original != tc.value || list.view.Selection.Stored.Server != 41 || again.systemDir != dir {
				t.Fatal("restart lost the local language, Qt setting or saved choice")
			}
			if list.port != 0 || list.routes == nil || list.routes.saved == nil || list.routes.saved.Reason != "unsupported" {
				t.Fatal("future_setting must block the saved request")
			}
			if _, err := os.Lstat(c.dir); !os.IsNotExist(err) || !reflect.DeepEqual(before, qtCopyInputs(t, qtClientCase{dir: hidden})) {
				t.Fatal("restart touched Qt")
			}
		})
	}
}

func TestQtCopySavedRoutes(t *testing.T) {
	ctx := t.Context()
	c, dir := qtCopyFixture(t, "4")
	// Remove only the artificial unknown key from the synthetic input.
	qtClientSQL(t, c.dir, "DELETE FROM settings WHERE key='future_setting'")
	before := qtCopyInputs(t, c)
	src, err := createQtCopy(ctx, dir, confirmQtCopy(t, c, dir, storage.DefaultSupport()))
	qtClientOK(t, err)
	defer src.DB.Close()
	check := func(src ProfileSource) (profileList, connection.Request) {
		t.Helper()
		list, err := src.load(ctx, nil)
		qtClientOK(t, err)
		if list.label != "First" || list.port != 17321 || list.view.Routes.GlobalRoute != 3 ||
			list.routes == nil || list.routes.saved == nil || list.routes.saved.Reason != "" {
			t.Fatal("lost the selected Qt server, listener or saved route")
		}
		req, err := clientRequest(t, &profileWindow{source: src, list: list}, &ProfileConnector{})
		qtClientOK(t, err)
		if req.ProfileID != 41 || req.Mode != connection.ModeProxyOnly || req.KillSwitch ||
			req.Listener != (connection.Listener{Host: "127.0.0.1", Port: 17321}) || len(req.Config) == 0 {
			t.Fatal("unexpected Qt copy request")
		}
		return list, req
	}
	_, initial := check(src)
	qtClientOK(t, src.DB.Close())
	hidden := c.dir + "-offline"
	qtClientOK(t, os.Rename(c.dir, hidden))
	again, err := openQtCopy(ctx, dir)
	qtClientOK(t, err)
	defer again.DB.Close()
	list, req := check(again)
	if !reflect.DeepEqual(initial, req) || !reflect.DeepEqual(before, qtCopyInputs(t, qtClientCase{dir: hidden})) {
		t.Fatal("restart changed the request or the Qt input")
	}

	checkQtSavedSettings(t, again, list, req)
}

func checkQtSavedSettings(t *testing.T, src ProfileSource, list profileList, req connection.Request) {
	t.Helper()
	// Revalidate each variation from scratch in a rolled-back transaction.
	// A stale snapshot alone would reject even a harmless metadata change.
	for _, tc := range []struct {
		key   string
		value any
		valid bool
	}{
		{"current_group", "0", true}, {"current_group", "-1", true},
		{"remember_id", "-1919", true}, {"remember_id", "-1", true},
		{"remember_enable", "true", true}, {"language", "5", true},
		{"sub_auto_update", "-30", true}, {"sub_auto_update", "525600", true},
		{"device_id", "", true}, {"device_id", "12345678-1234-4abc-8def-123456789abc", true},
		{"ui_animations", "true", true}, {"profile_table_style", "1", true},
		{"future_setting", "keep", false}, {"windows_set_admin", "true", false},
		{"device_id", "12345678-1234-4abc-8def-123456789abg", false},
		{"disable_privilege_req", "true", false}, {"kill_switch", "true", false},
		{"system_proxy_enabled", "true", false}, {"tun_mode_enabled", "1", false},
		{"system_proxy_enabled", " false", false}, {"tun_mode_enabled", "", false},
		{"current_group", "01", false}, {"current_group", "2147483648", false},
		{"remember_id", "-2", false}, {"remember_id", "+41", false},
		{"remember_enable", "yes", false}, {"language", "6", false},
		{"language", []byte("4"), false}, {"profile_table_style", "2", false},
		{"ui_animations", "TRUE", false}, {"sub_auto_update", "29", false},
		{"sub_auto_update", "-525601", false}, {"sub_auto_update", "-0", false},
		{"device_id", "../other", false}, {"device_id", strings.Repeat("x", 33), false},
		{"remote_dns", "https://other.invalid/dns-query", false}, {"use_dns_object", "1", false},
		{"inbound_address", "0.0.0.0", false}, {"inbound_socks_port", "65536", false},
		{"current_route_id", "03", false}, {"inbound_auth", "true", false},
	} {
		t.Run(tc.key, func(t *testing.T) {
			ctx := t.Context()
			tx, err := src.DB.BeginTx(ctx, nil)
			qtClientOK(t, err)
			defer tx.Rollback()
			_, err = tx.Exec("INSERT OR REPLACE INTO settings VALUES(?,?)", tc.key, tc.value)
			qtClientOK(t, err)
			got, err := src.listener(ctx, tx, []byte(qtClientPrefs), list.view)
			if !tc.valid {
				if err == nil || got.Listener.Port != 0 || len(got.Config) != 0 {
					t.Fatal("accepted unsafe or unrecognised settings")
				}
				return
			}
			if err != nil || !reflect.DeepEqual(got, req) {
				t.Fatal("Qt metadata changed the request", err)
			}
			client := ProfileConnector{routes: list.routes, protection: list.protection, system: list.system}
			stale, err := client.verifiedRequest(ctx, tx, list.view, []byte(qtClientPrefs))
			if !errors.Is(err, catalog.ErrChanged) || len(stale.Config) != 0 {
				t.Fatal("accepted stale Qt settings", err)
			}
		})
	}
}

func TestQtCopyRefusesImport(t *testing.T) {
	for _, name := range []string{"nil", "fabricated", "cancelled", "changed", "busy", "auto", "collision", "inside", "unsafe"} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			c, dir := qtCopyFixture(t, "4")
			parent := filepath.Dir(dir)
			support := storage.DefaultSupport()
			if name == "auto" {
				support.Routes = true // deliberately over-permissive preflight
				qtClientWrite(t, c.dir, "crown.json", []byte(strings.Replace(qtClientPrefs, "custom", "auto", 1)))
			}
			if name == "collision" {
				qtClientSQL(t, c.dir, "CREATE TABLE crown_interface(id INTEGER)")
			}
			rep := confirmQtCopy(t, c, dir, support)
			want := storage.ErrBlocked
			switch name {
			case "nil":
				rep = nil
			case "fabricated":
				rep = &storage.PreflightReport{Inventory: rep.Inventory, DB: rep.DB}
			case "cancelled":
				cancelled, cancel := context.WithCancel(ctx)
				cancel()
				ctx, want = cancelled, context.Canceled
			case "changed":
				qtClientWrite(t, c.dir, "crown.json", []byte(qtClientPrefs+" "))
				want = storage.ErrConflict
			case "busy":
				lock, err := storage.Acquire(c.dir, "gui")
				qtClientOK(t, err)
				defer lock.Release()
				want = storage.ErrBusy
			case "inside":
				dir, want = filepath.Join(c.dir, "Simple"), storage.ErrConflict
			case "unsafe":
				dir, want = dir+"?mode=rwc", errProfileData
			}
			before := qtCopyInputs(t, c)
			if src, err := createQtCopy(ctx, dir, rep); !errors.Is(err, want) || src.DB != nil {
				t.Fatalf("unexpected import result: %v", err)
			}
			entries, err := os.ReadDir(parent)
			qtClientOK(t, err)
			if len(entries) != 0 || !reflect.DeepEqual(before, qtCopyInputs(t, c)) {
				t.Fatal("failed import left files or changed Qt")
			}
		})
	}
}

func TestQtCopyNeverReplacesOrRepairs(t *testing.T) {
	ctx := t.Context()
	c, dir := qtCopyFixture(t, "4")
	rep := confirmQtCopy(t, c, dir, storage.DefaultSupport())
	if src, err := openQtCopy(ctx, dir); err != os.ErrNotExist || src.DB != nil {
		t.Fatal("unexpected first start", err)
	}
	qtClientOK(t, os.Mkdir(dir, 0700))
	other := filepath.Join(filepath.Dir(dir), "other")
	qtClientOK(t, os.Mkdir(other, 0700))
	if renameQtCopy(other, dir) == nil {
		t.Fatal("replaced a competing empty directory")
	}
	check := func(t *testing.T, path string, want error) {
		t.Helper()
		if src, err := createQtCopy(ctx, path, rep); err != storage.ErrConflict || src.DB != nil {
			t.Fatal("overwrote an existing directory", err)
		}
		if src, err := openQtCopy(ctx, path); err != want || src.DB != nil {
			t.Fatal("accepted a foreign or incomplete library", err)
		}
	}
	check(t, dir, errProfileData)
	fresh := filepath.Join(filepath.Dir(dir), "fresh")
	src, err := freshSource(ctx, fresh, freshOptions(false))
	qtClientOK(t, err)
	qtClientOK(t, src.DB.Close())
	check(t, fresh, errProfileData)
	qtClientOK(t, os.Rename(filepath.Join(fresh, "library.sqlite"), filepath.Join(fresh, qtCopyDB)))
	check(t, fresh, errProfileData)
	cases := []string{"missing", "interface", "records", "hardlink", "sidecar", "link", "auto"}
	if runtime.GOOS == "windows" {
		cases = append(cases, "junction", "junction-journal")
	}
	for _, name := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(filepath.Dir(dir), name)
			lib, err := createQtCopy(ctx, path, rep)
			qtClientOK(t, err)
			defer lib.DB.Close()
			if name == "interface" || name == "records" {
				_, err = lib.DB.Exec("DELETE FROM crown_" + name)
				qtClientOK(t, err)
			}
			want := errProfileData
			if name == "auto" {
				raw := []byte(strings.Replace(qtClientPrefs, "custom", "auto", 1))
				_, err = lib.DB.Exec("UPDATE crown_library SET prefs=? WHERE id=1", raw)
				qtClientOK(t, err)
				want = storage.ErrBlocked
			}
			qtClientOK(t, lib.DB.Close())
			db := filepath.Join(path, qtCopyDB)
			switch name {
			case "missing":
				qtClientOK(t, os.Remove(db))
			case "hardlink":
				qtClientOK(t, os.Link(db, filepath.Join(other, "link")))
			case "sidecar", "link":
				if name == "link" {
					qtClientOK(t, os.Remove(db))
				} else {
					db += "-journal"
				}
				err := os.Symlink(filepath.Join(c.dir, "crown.db"), db)
				const errorPrivilegeNotHeld = syscall.Errno(1314) // Windows ERROR_PRIVILEGE_NOT_HELD
				if runtime.GOOS == "windows" && errors.Is(err, errorPrivilegeNotHeld) {
					t.Skipf("cannot create file symlink (ERROR_PRIVILEGE_NOT_HELD): %v", err)
				}
				qtClientOK(t, err)
			case "junction":
				qtClientOK(t, os.Remove(db))
			case "junction-journal":
				db += "-journal"
			}
			before := qtClientCase{dir: path}.files(t)
			if name == "junction" || name == "junction-journal" {
				checkQtCopyJunction(t, db, func() { check(t, path, want) })
			} else {
				check(t, path, want)
			}
			if !reflect.DeepEqual(before, qtClientCase{dir: path}.files(t)) {
				t.Fatal("repaired or recreated an incomplete copy")
			}
		})
	}
}

// Keep the directory junction out of files(), which reads each leaf as a file.
func checkQtCopyJunction(t *testing.T, link string, check func()) {
	t.Helper()
	dir := filepath.Dir(link)
	target := dir + "-target"
	qtClientWrite(t, target, "marker", []byte("keep"))
	// Only fixed fixture names reach cmd, even if the temporary path contains %.
	cmd := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", filepath.Base(link), filepath.Join("..", filepath.Base(target)))
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("mklink /J: %v %s", err, out)
	}
	dst, err := os.Stat(target)
	qtClientOK(t, err)
	via, err := os.Stat(link)
	qtClientOK(t, err)
	if !os.SameFile(via, dst) {
		t.Fatal("junction does not point to the fixture directory")
	}
	before, err := os.Lstat(link)
	qtClientOK(t, err)
	check()
	after, err := os.Lstat(link)
	qtClientOK(t, err)
	if !os.SameFile(before, after) {
		t.Fatal("replaced the junction")
	}
	qtClientOK(t, os.Remove(link))
	entries, err := os.ReadDir(target)
	qtClientOK(t, err)
	if len(entries) != 1 || entries[0].Name() != "marker" || !entries[0].Type().IsRegular() {
		t.Fatal("junction target entries changed")
	}
	data, err := os.ReadFile(filepath.Join(target, "marker"))
	qtClientOK(t, err)
	if string(data) != "keep" {
		t.Fatal("junction target contents changed")
	}
}
