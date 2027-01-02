package desktop

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"ThroneCore/crown/desktop/connection"
)

func TestQtWizardDispatch(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "Стенд")
	for _, key := range []string{"LOCALAPPDATA", "HOME", "XDG_CONFIG_HOME"} {
		t.Setenv(key, parent)
	}
	t.Setenv("CROWN_LIBRARY_TEST_VM", "1")
	root, err := transitionRoot()
	if err != nil || !strings.HasPrefix(root, parent+string(os.PathSeparator)) {
		t.Fatal("expected a disposable configuration root")
	}
	check := func(want bool, args ...string) {
		t.Helper()
		show, err := ShouldShowQtWizard(args)
		if err != nil || show != want {
			t.Fatalf("unexpected wizard activation %v for %v", show, args)
		}
	}
	check(false)
	if _, err := os.Lstat(parent); !os.IsNotExist(err) {
		t.Fatal("detection initialized the library")
	}
	qtClientOK(t, os.MkdirAll(filepath.Dir(root), 0700))
	qtClientOK(t, os.WriteFile(root, nil, 0600))
	if show, err := ShouldShowQtWizard(nil); show || !errors.Is(err, errProfileData) {
		t.Fatal("invalid fixture must stop launch")
	}
	qtClientOK(t, os.Remove(root))
	qtClientOK(t, os.Mkdir(root, 0700))
	check(true)
	for _, arg := range []string{"", "--help", "--version", "-tray", "-quit", "--qt-check", "--qt-return", "--qt-select", "--restore-library-proxy", "crown://addsub?url=x"} {
		check(false, arg)
	}
	for _, mode := range []string{"", "0", "true", "1 "} {
		t.Setenv("CROWN_LIBRARY_TEST_VM", mode)
		check(false)
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 0 {
		t.Fatal("activation must not create data or take the profile lock")
	}
}

func TestFreshLibraryStartsEmptyAndReopens(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Отдельная библиотека")
	open := func() *profileWindow {
		src, err := freshSource(t.Context(), dir, freshOptions(false))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { src.DB.Close() })
		list, err := src.load(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		w := &profileWindow{list: list, source: src}
		w.idle()
		return w
	}
	w := open()
	var mode string
	var syncLevel int
	if w.source.DB.QueryRow("PRAGMA journal_mode").Scan(&mode) != nil || mode != "wal" ||
		w.source.DB.QueryRow("PRAGMA synchronous").Scan(&syncLevel) != nil || syncLevel != 2 {
		t.Fatal("expected WAL and durable commits", mode, syncLevel)
	}
	if w.state.Phase != "empty" {
		t.Fatal(w.state.Phase)
	}
	importText(t, w, libA+"\n"+libB)
	if len(w.list.rows) != 2 || w.list.port != 2080 {
		t.Fatal("new library", w.state.Error, len(w.list.rows), w.list.port)
	}
	id := w.list.rows[1].ID
	selectAndWait(w, t.Context(), command{Action: "select", Server: id})
	if err := w.source.DB.Close(); err != nil {
		t.Fatal(err)
	}
	w = open()
	if !w.list.rows[1].Selected || w.list.rows[1].ID != id || w.list.label != "NL" {
		t.Fatal("choice was not persisted")
	}
	_, err := w.source.DB.Exec("DELETE FROM crown_records")
	if err != nil {
		t.Fatal(err)
	}
	w.source.DB.Close()
	if _, err = freshSource(t.Context(), dir, freshOptions(false)); err == nil {
		t.Fatal("replaced a damaged record set")
	}
}

func TestFreshLibraryRejectsForeignFiles(t *testing.T) {
	for _, name := range []string{"foreign", "future", "link", "hardlink", "sidecar", "partial", "interrupted"} {
		t.Run(name, func(t *testing.T) {
			parent := t.TempDir()
			dir := filepath.Join(parent, "preview")
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "library.sqlite")
			store := path
			if name == "link" || name == "sidecar" {
				if runtime.GOOS == "windows" {
					t.Skip("requires a symlink-capable test account")
				}
				store = filepath.Join(parent, "outside")
				if name == "sidecar" {
					path += "-journal"
				}
				if err := os.Symlink(store, path); err != nil {
					t.Fatal(err)
				}
			}
			db, err := sql.Open("sqlite", store)
			if err != nil {
				t.Fatal(err)
			}
			query := "CREATE TABLE settings(key TEXT PRIMARY KEY, value TEXT)"
			switch name {
			case "future":
				query = freshSchema + "PRAGMA user_version=9;"
			case "partial":
				query = freshSchema + "CREATE TABLE crown_library(id INTEGER);"
			case "interrupted", "hardlink":
				query = freshSchema
			}
			if _, err = db.Exec(query); err != nil {
				t.Fatal(err)
			}
			db.Close()
			if err = os.Chmod(store, 0600); err != nil {
				t.Fatal(err)
			}
			if name == "hardlink" {
				if err = os.Link(store, filepath.Join(parent, "outside")); err != nil {
					t.Fatal(err)
				}
			}
			before, err := os.ReadFile(store)
			if err != nil {
				t.Fatal(err)
			}
			src, err := freshSource(t.Context(), dir, freshOptions(false))
			if err == nil {
				src.DB.Close()
			}
			if name == "interrupted" {
				if err != nil {
					t.Fatal("could not finish empty setup", err)
				}
				return
			}
			if err == nil {
				t.Fatal("accepted foreign file")
			}
			after, err := os.ReadFile(store)
			if err != nil || !bytes.Equal(before, after) {
				t.Fatal("foreign file changed")
			}
		})
	}
}

func TestFreshLibraryNetworkPolicy(t *testing.T) {
	vm, remote := freshOptions(true), freshOptions(false)
	for _, tc := range []struct {
		raw        string
		vm, remote bool
	}{
		{"http://127.0.0.1:18080/sub", true, false},
		{"http://127.0.0.1:18081/sub", false, false},
		{"http://127.0.0.1:18080@other.test/sub", false, false},
		{"https://example.test/sub", false, true},
		{"https://user:pass@example.test/sub", false, false},
		{"http://example.test/sub", false, false},
	} {
		if vm.AllowURL(tc.raw) != tc.vm || remote.AllowURL(tc.raw) != tc.remote {
			t.Fatal("provider policy")
		}
	}
	if vm.allowPlan(t.Context(), []byte(`{"outbounds":[{"type":"shadowsocks","method":"aes-128-gcm","server":"elsewhere.test"}]}`)) {
		t.Fatal("non-local VM plan")
	}
}

func TestProfileProbeDeadlineAndRedaction(t *testing.T) {
	l := connection.Listener{Host: "127.0.0.1", Port: 2080}
	core := profileCore{check: func(ctx context.Context, _ connection.Listener) error { <-ctx.Done(); return nil }}
	err := core.verify(t.Context(), l, 10*time.Millisecond)
	if !errors.Is(err, ErrProfilePath) || !errors.Is(err, errProfileDeadline) {
		t.Fatal("late success")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err = core.verify(ctx, l, time.Second); !errors.Is(err, context.Canceled) {
		t.Fatal("cancellation lost")
	}
	core.check = func(context.Context, connection.Listener) error { return errors.New("private-test-value") }
	err = core.verify(t.Context(), l, time.Second)
	if !errors.Is(err, ErrProfilePath) || strings.Contains(err.Error(), "private-test-value") {
		t.Fatal("probe result leaked")
	}
}
