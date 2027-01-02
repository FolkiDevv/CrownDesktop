package desktop

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"ThroneCore/crown/desktop/connection"
)

func TestInterfaceLanguageImport(t *testing.T) {
	for _, tc := range []struct {
		name, qt, want, choice string
	}{
		{"automatic", "0", "auto", "ru"},
		{"english", "1", "en", "auto"},
		{"russian", "4", "ru", "en"},
		{"missing", "", "auto", "en"},
		{"unsupported", "2", "auto", "ru"},
		{"malformed", "1x", "auto", "en"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			path := filepath.Join(t.TempDir(), "library.sqlite")
			open := func() *sql.DB {
				t.Helper()
				db, err := sql.Open("sqlite", path)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { db.Close() })
				return db
			}
			db := open()
			if _, err := db.ExecContext(ctx, "CREATE TABLE settings(key TEXT PRIMARY KEY, value TEXT)"); err != nil {
				t.Fatal(err)
			}
			if tc.qt != "" {
				if _, err := db.ExecContext(ctx, "INSERT INTO settings VALUES('language', ?)", tc.qt); err != nil {
					t.Fatal(err)
				}
			}
			checkQt := func() {
				t.Helper()
				var value string
				err := db.QueryRowContext(ctx, "SELECT value FROM settings WHERE key='language'").Scan(&value)
				if tc.qt == "" && err == sql.ErrNoRows {
					return
				}
				if err != nil || tc.qt == "" || value != tc.qt {
					t.Fatalf("Qt language changed: got %q (err %v), original %q", value, err, tc.qt)
				}
			}

			prev, err := readInterfaceSettings(ctx, db)
			if err != nil {
				t.Fatal(err)
			}
			if prev.Language != tc.want {
				t.Fatalf("imported language = %q, want %q", prev.Language, tc.want)
			}
			checkQt()
			next := prev
			next.Language = tc.choice
			if !writeInterface(ctx, db, prev, next) {
				t.Fatal("saving Simple language failed")
			}
			checkQt()
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}

			db = open()
			got, err := readInterfaceSettings(ctx, db)
			if err != nil {
				t.Fatal(err)
			}
			if got != next {
				t.Fatalf("reopened Simple settings = %+v, want %+v", got, next)
			}
			checkQt()
		})
	}
}

func TestLibraryLanguageOnAttach(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	qtPath := filepath.Join(dir, "qt.sqlite")
	copyPath := filepath.Join(dir, "library.sqlite")
	open := func(path string) *sql.DB {
		t.Helper()
		db, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		db.SetMaxOpenConns(1)
		t.Cleanup(func() { db.Close() })
		return db
	}
	schema, err := os.ReadFile(filepath.Join("..", "..", "..", "experiments", "qt-296", "schema.sql"))
	if err != nil {
		t.Fatal(err)
	}
	qt := open(qtPath)
	if _, err := qt.ExecContext(ctx, string(schema)+`
 INSERT INTO settings VALUES ('language','4'),('inbound_socks_port','17321'),('current_route_id','1');
 INSERT INTO route_profiles(id) VALUES(1);`); err != nil {
		t.Fatal(err)
	}
	if err := qt.Close(); err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(qtPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(copyPath, original, 0600); err != nil {
		t.Fatal(err)
	}

	checkQt := func(db *sql.DB) {
		t.Helper()
		var value string
		if err := db.QueryRowContext(ctx, "SELECT value FROM settings WHERE key='language'").Scan(&value); err != nil {
			t.Fatal(err)
		}
		if value != "4" {
			t.Fatalf("Qt language in copy = %q, want 4", value)
		}
		got, err := os.ReadFile(qtPath)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, original) {
			t.Fatal("original Qt database changed")
		}
	}
	attach := func(want string) *sql.DB {
		t.Helper()
		db := open(copyPath)
		_, err := NewLibrarySource(ctx, db, []byte(librarySettings), LibraryOptions{
			Probe:    func(context.Context, connection.Listener) error { return nil },
			AllowURL: func(string) bool { return false },
		})
		if err != nil {
			t.Fatal(err)
		}
		// readInterfaceSettings can initialize the row itself. Inspect the committed row first.
		var got string
		if err := db.QueryRowContext(ctx, "SELECT language FROM crown_interface WHERE id=1").Scan(&got); err != nil {
			t.Fatalf("reading language immediately after attach: %v", err)
		}
		if got != want {
			t.Fatalf("Simple language on attach = %q, want %q", got, want)
		}
		checkQt(db)
		return db
	}

	db := attach("ru")
	prev, err := readInterfaceSettings(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	next := prev
	next.Language = "en"
	if !writeInterface(ctx, db, prev, next) {
		t.Fatal("saving Simple language failed")
	}
	checkQt(db)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	attach("en")
}
