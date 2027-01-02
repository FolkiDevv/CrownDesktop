package desktop

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"testing"

	"ThroneCore/crown/desktop/catalog"
	"ThroneCore/crown/desktop/connection"
	"ThroneCore/crown/desktop/routing"
)

func protectionTx(t *testing.T, src ProfileSource) *sql.Tx {
	t.Helper()
	tx, err := src.DB.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return tx
}

func TestRemoteProtectionReopen(t *testing.T) {
	for _, kind := range []routing.ChoiceKind{routing.ChoiceAuto, routing.ChoiceServer} {
		src, before := remoteSelectionFixture(t, "NL")
		src.library.options.allowPlan = func(context.Context, []byte) bool {
			t.Fatal("settings invoked the launch policy")
			return false
		}
		if kind == routing.ChoiceServer {
			var err error
			before, err = src.load(t.Context(), &profileChange{current: &before, target: before.view.Servers.Subscriptions[0]})
			if err != nil {
				t.Fatal(err)
			}
		}
		if before.view.Selection.Stored.Kind != kind {
			t.Fatal("unexpected initial choice")
		}
		for _, edit := range []bool{false, true, false} {
			next := before.protection.defaults()
			if edit {
				next.MTU, next.IPv6 = 1401, true
			}
			tx := protectionTx(t, src)
			defer tx.Rollback()
			saved, err := src.writeProtection(t.Context(), tx, before, next, true)
			if err != nil {
				tx.Rollback()
				t.Fatal(err)
			}
			var revision int64
			var raw []byte
			if tx.QueryRow(readLibrarySettings).Scan(&revision, &raw) != nil ||
				revision != saved.generation || sha256.Sum256(raw) != saved.settings {
				t.Fatal("writer ended the caller's transaction or returned an unrelated result")
			}
			if edit {
				if revision != before.generation+1 || saved.settings == before.settings {
					t.Fatal("edit did not advance one revision")
				}
			} else if revision != before.generation || saved.settings != before.settings || saved.protection != before.protection {
				t.Fatal("no-op materialized an unset preference or advanced the revision")
			}
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
			reopened, err := src.load(t.Context(), nil)
			if err != nil || reopened.protection.defaults() != next || reopened.protection.Tun ||
				reopened.system != before.system || reopened.view.Selection != before.view.Selection ||
				reopened.port != before.port || reopened.generation != saved.generation || reopened.settings != saved.settings {
				t.Fatal("committed settings changed the session or did not reload")
			}
			before = reopened
		}
	}
}

func TestRemoteProtectionStand(t *testing.T) {
	w, _ := enabledOwner(t, telemetryOwnerDir(t))
	for _, auto := range []bool{false, true} {
		before := w.list
		if auto {
			choice := routing.AutoChoice()
			var err error
			before, err = w.source.load(t.Context(), &profileChange{current: &before, choice: &choice})
			if err != nil {
				t.Fatal(err)
			}
		}
		next := before.protection.defaults()
		next.IPv6 = !next.IPv6
		tx := protectionTx(t, w.source)
		defer tx.Rollback()
		saved, err := w.source.writeProtection(t.Context(), tx, before, next, true)
		if err != nil || tx.Commit() != nil {
			t.Fatal("stand update failed", err)
		}
		w.list, err = w.source.load(t.Context(), nil)
		if err != nil || saved.settings != w.list.settings || w.list.protection != next ||
			w.list.view.Selection.Stored != before.view.Selection.Stored {
			t.Fatal("stand lost committed settings")
		}
	}
}

func TestRemoteProtectionRollback(t *testing.T) {
	src, before := remoteSelectionFixture(t, "NL")
	next := before.protection.defaults()
	next.MTU = 1280
	tx := protectionTx(t, src)
	saved, err := src.writeProtection(t.Context(), tx, before, next, true)
	if err != nil || saved.generation != before.generation+1 || tx.Rollback() != nil {
		t.Fatal("caller could not roll back")
	}
	reopened, err := src.load(t.Context(), nil)
	if err != nil || reopened.settings != before.settings || reopened.generation != before.generation {
		t.Fatal("rolled-back settings survived")
	}
}

func TestRemoteProtectionGuards(t *testing.T) {
	src, before := remoteSelectionFixture(t, "NL")
	if _, err := src.saveProtection(t.Context(), before, protectionDefaults(), false); !errors.Is(err, catalog.ErrUnsupported) {
		t.Fatal("UI wrote stand settings")
	}
	if _, err := src.saveProtection(t.Context(), before, protectionDefaults(), true); !errors.Is(err, catalog.ErrUnsupported) {
		t.Fatal("UI requested a stand grant")
	}
	for _, tc := range []struct {
		name string
		edit func(*protectionSettings)
	}{
		{"tun", func(p *protectionSettings) { p.Tun = true }},
		{"kill", func(p *protectionSettings) { p.KillSwitch = true }},
		{"strict", func(p *protectionSettings) { p.StrictRoute = !p.StrictRoute }},
		{"direct", func(p *protectionSettings) { p.DirectDNS = "1.1.1.1" }},
		{"remote", func(p *protectionSettings) { p.RemoteDNS = defaultRemoteDNS }},
		{"cache", func(p *protectionSettings) { p.DNSCache = false }},
		{"low", func(p *protectionSettings) { p.MTU = 1279 }},
		{"high", func(p *protectionSettings) { p.MTU = 9001 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tx := protectionTx(t, src)
			defer tx.Rollback()
			next := before.protection.defaults()
			tc.edit(&next)
			if _, err := src.writeProtection(t.Context(), tx, before, next, true); !errors.Is(err, catalog.ErrUnsupported) {
				t.Fatal("accepted out-of-scope change")
			}
		})
	}
	tx := protectionTx(t, src)
	defer tx.Rollback()
	next := before.protection.defaults()
	next.IPv6 = true
	ordinary := src
	library := *src.library
	ordinary.library = &library
	library.options.allowPlan = nil
	if _, err := ordinary.writeProtection(t.Context(), tx, before, next, true); err == nil {
		t.Fatal("ordinary source accepted remote changes")
	}
	if _, err := src.writeProtection(t.Context(), tx, before, next, false); err == nil {
		t.Fatal("ordinary path accepted stand settings")
	}
	stale := before
	routes := *before.routes
	stale.routes = &routes
	routes.vm = false
	if _, err := src.writeProtection(t.Context(), tx, stale, next, true); err == nil {
		t.Fatal("non-VM route accepted")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := src.writeProtection(ctx, tx, before, next, true); err == nil {
		t.Fatal("canceled write")
	}
}

func TestRemoteProtectionRevalidate(t *testing.T) {
	src, before := remoteSelectionFixture(t, "NL")
	for _, damage := range []string{
		"UPDATE crown_library SET revision=revision+1",
		"UPDATE crown_library SET prefs=CAST('{}' AS BLOB)",
		"UPDATE profiles SET name='unrelated' WHERE id=2",
		"UPDATE route_profiles SET custom_dns=1",
		"UPDATE settings SET value='2081' WHERE key='inbound_socks_port'",
		"UPDATE groups SET archive=1 WHERE id=1",
		"PRAGMA user_version=9",
		"PRAGMA application_id=0",
		"CREATE TEMP TRIGGER extra AFTER UPDATE ON crown_library BEGIN SELECT 1; END",
	} {
		tx := protectionTx(t, src)
		if _, err := tx.Exec(damage); err != nil {
			tx.Rollback()
			t.Fatal(err)
		}
		for _, mtu := range []uint16{1500, 9000} {
			next := before.protection.defaults()
			next.MTU = mtu
			if _, err := src.writeProtection(t.Context(), tx, before, next, true); err == nil {
				tx.Rollback()
				t.Fatalf("missed stale state after %s", damage)
			}
		}
		if err := tx.Rollback(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRemoteProtectionGrantSeparate(t *testing.T) {
	f := newProtectionFixture(t)
	f.grant = connection.GrantMissing
	f.b.check(t.Context())
	_, err := f.source.saveProtection(t.Context(), f.list, f.list.protection.defaults(), true)
	if err != nil || f.asks != 1 || f.starts != 0 {
		t.Fatal("ordinary synthetic permission flow changed")
	}
}

func TestRemoteProtectionMethodPreserved(t *testing.T) {
	src, _ := remoteSelectionFixture(t, "NL")
	if _, err := src.DB.Exec(`UPDATE crown_library SET revision=revision+1,
 prefs=CAST(json_set(prefs,'$.connection_method','system_proxy') AS BLOB)`); err != nil {
		t.Fatal(err)
	}
	before, err := src.load(t.Context(), nil)
	if err != nil || !before.system {
		t.Fatal("synthetic system mode not stored")
	}
	next := before.protection.defaults()
	next.MTU = 9000
	tx := protectionTx(t, src)
	defer tx.Rollback()
	saved, err := src.writeProtection(t.Context(), tx, before, next, true)
	if err != nil || !saved.system || tx.Commit() != nil {
		t.Fatal("method changed on save", err)
	}
	after, err := src.load(t.Context(), nil)
	if err != nil || !after.system || after.protection != next || after.view.Selection != before.view.Selection {
		t.Fatal("method changed on reopen")
	}
}
