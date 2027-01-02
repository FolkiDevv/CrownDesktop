package storage

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func restoreFixture(t *testing.T, dst, src string, parts Parts) error {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(src, "crown.db"))
	if err != nil {
		t.Fatal(err)
	}
	archive := qtArchive(2, map[string]any{"parts": AllParts}, map[string][]byte{"database": data})
	s, err := Open(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	before := treeHash(t, dst)
	err = s.RestoreArchive(archive, parts, tempDir(t), testSupport())
	if err != nil && treeHash(t, dst) != before {
		t.Fatal("refused restore changed local data")
	}
	return err
}

func checkSelections(t *testing.T, dir, remember, group, route string) {
	t.Helper()
	for key, want := range map[string]string{"remember_id": remember, "current_group": group, "current_route_id": route} {
		if got := qtRead(t, dir, "SELECT value FROM settings WHERE key=?", key); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
}

func TestRestoreSelectionOwnership(t *testing.T) {
	src := makeProfile(t, tempDir(t), "subscriptions")
	setLive(t, src, "UPDATE profiles SET name='Unrelated' WHERE id=11")
	setLive(t, src, "UPDATE settings SET value='12' WHERE key='remember_id'")
	for _, tt := range []struct {
		name                   string
		parts                  Parts
		remember, group, route string
	}{
		{"profiles", Parts{Profiles: true}, "-1919", "2", "6"},
		{"routes", Parts{Routes: true}, "11", "1", "5"},
		{"settings", Parts{Settings: true}, "11", "1", "6"},
		{"paired", Parts{Profiles: true, Routes: true, Settings: true}, "12", "1", "5"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dst := makeProfile(t, tempDir(t), "subscriptions")
			setLive(t, dst, "UPDATE settings SET value='6' WHERE key='current_route_id'")
			if err := restoreFixture(t, dst, src, tt.parts); err != nil {
				t.Fatal(err)
			}
			checkSelections(t, dst, tt.remember, tt.group, tt.route)
		})
	}
}

func TestRestoreMissingSelectionsAndMarkers(t *testing.T) {
	src := makeProfile(t, tempDir(t), "subscriptions")
	dst := makeProfile(t, tempDir(t), "upgrade")
	setLive(t, src, "DELETE FROM settings WHERE key IN ('remember_id','current_group','current_route_id')")
	setLive(t, src, "INSERT INTO groups_order VALUES (99,-1)")
	setLive(t, dst, "CREATE TABLE markers(key TEXT PRIMARY KEY); INSERT INTO markers VALUES ('migrated')")
	if err := restoreFixture(t, dst, src, Parts{Profiles: true, Routes: true, Settings: true}); err != nil {
		t.Fatal(err)
	}
	if qtRead(t, dst, "SELECT COUNT(*) FROM markers") != "0" ||
		qtRead(t, dst, "SELECT COUNT(*) FROM settings WHERE key='remember_id'") != "0" ||
		qtRead(t, dst, "SELECT value FROM settings WHERE key='current_group'") != "2" ||
		qtRead(t, dst, "SELECT value FROM settings WHERE key='current_route_id'") != "5" {
		t.Fatal("legacy settings did not get Qt's selection defaults and migration state")
	}
}

func TestRestoreLegacySelections(t *testing.T) {
	src := makeProfile(t, tempDir(t), "subscriptions")
	dst := makeProfile(t, tempDir(t), "subscriptions")
	setLive(t, src, "DROP TABLE settings; DELETE FROM groups_order")
	setLive(t, dst, "UPDATE settings SET value='2' WHERE key='current_group'; UPDATE settings SET value='99' WHERE key='current_route_id'")
	if err := restoreFixture(t, dst, src, Parts{Profiles: true, Routes: true, Settings: true}); err != nil {
		t.Fatal(err)
	}
	checkSelections(t, dst, "-1919", "1", "5")
}

func TestRestoreSelectionWriteFailure(t *testing.T) {
	src := makeProfile(t, tempDir(t), "subscriptions")
	dst := makeProfile(t, tempDir(t), "upgrade")
	setLive(t, dst, `CREATE TRIGGER refuse_group BEFORE INSERT ON settings WHEN NEW.key='current_group'
		BEGIN SELECT RAISE(ABORT, 'group write failed'); END`)
	if err := restoreFixture(t, dst, src, Parts{Profiles: true}); err == nil {
		t.Fatal("ignored a failed selection update")
	}
}

func TestRestoreUnknownRouteConditions(t *testing.T) {
	src := makeProfile(t, tempDir(t), "subscriptions")
	dst := makeProfile(t, tempDir(t), "subscriptions")
	setLive(t, src, `ALTER TABLE route_rules ADD COLUMN "new""condition" TEXT;
		ALTER TABLE route_rules ADD COLUMN other INTEGER;
		UPDATE route_rules SET "new""condition" = CASE rule_order WHEN 0 THEN '[]' WHEN 1 THEN 'restricted' ELSE '' END;
		INSERT INTO route_rules(route_profile_id,rule_order,other,outbound_id) VALUES (6,0,1,-2),(6,1,0,-3)`)
	if err := restoreFixture(t, dst, src, Parts{Routes: true}); err != nil {
		t.Fatal(err)
	}
	got := qtRead(t, dst, `SELECT group_concat(route_profile_id || '/' || rule_order || '/' || outbound_id)
		FROM (SELECT * FROM route_rules ORDER BY route_profile_id,rule_order)`)
	if got != "5/0/-3,5/1/-2,6/0/-3" {
		t.Fatalf("restored rules %s", got)
	}
}

func TestRestoreOTPBindingOwnership(t *testing.T) {
	for _, typ := range []string{"openvpn", "openvpn-client", "openconnect"} {
		for _, storage := range []string{"TEXT", "BLOB"} {
			t.Run(typ+"/"+storage, func(t *testing.T) {
				testRestoreOTPBindingOwnership(t, typ, storage)
			})
		}
	}
}

func testRestoreOTPBindingOwnership(t *testing.T, typ, storage string) {
	src := makeProfile(t, tempDir(t), "upgrade")
	dst := makeProfile(t, tempDir(t), "upgrade")
	for _, dir := range []string{src, dst} {
		setLive(t, dir, `CREATE TABLE otp_profiles(id INTEGER PRIMARY KEY,secret TEXT,algorithm INTEGER,type INTEGER,digits INTEGER,period INTEGER,counter INTEGER,updated_at INTEGER);
			INSERT INTO otp_profiles VALUES(0,'GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ',0,1,6,30,4,0);
			UPDATE settings SET value='-1' WHERE key='remember_id';
			UPDATE profiles SET type=CAST('`+typ+`' AS `+storage+`), outbound_json='{"type":"`+typ+`","username":"u","password":"private{otp}","otp_profile_id":0}'`)
	}
	setLive(t, src, "UPDATE profiles SET name='Imported'; UPDATE otp_profiles SET secret='JBSWY3DPEHPK3PXP', counter=7")
	for _, parts := range []Parts{{Profiles: true}, {OTP: true}} {
		if err := restoreFixture(t, dst, src, parts); !errors.Is(err, ErrBlocked) {
			t.Errorf("partial restore %+v: %v", parts, err)
		}
	}
	if err := restoreFixture(t, dst, src, Parts{Profiles: true, OTP: true}); err != nil {
		t.Fatal(err)
	}
	if qtRead(t, dst, "SELECT name FROM profiles") != "Imported" ||
		qtRead(t, dst, "SELECT upper(typeof(type)) FROM profiles") != storage ||
		qtRead(t, dst, "SELECT counter FROM otp_profiles WHERE id=0") != "7" ||
		qtRead(t, dst, "SELECT outbound_json FROM profiles") != qtRead(t, src, "SELECT outbound_json FROM profiles") {
		t.Fatal("paired restore lost the binding or advanced the counter")
	}
	// Part flags alone cannot vouch for a pairing when a table is missing.
	setLive(t, src, "DROP TABLE otp_profiles")
	if err := restoreFixture(t, dst, src, Parts{Profiles: true, OTP: true}); !errors.Is(err, ErrBlocked) {
		t.Fatalf("missing OTP table: %v", err)
	}
	setLive(t, src, `UPDATE profiles SET outbound_json='{"type":"`+typ+`"}'`)
	if err := restoreFixture(t, dst, src, Parts{Profiles: true}); err != nil {
		t.Fatal(err)
	}
	if qtRead(t, dst, "SELECT counter FROM otp_profiles WHERE id=0") != "7" {
		t.Fatal("unbound profile restore changed the local OTP record")
	}
}
