package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ThroneCore/crown/desktop/storage"
)

// fixture writes one case shaped like experiments/qt-296/fixtures.py "upgrade"/"repair": an active shadowsocks
// profile, a route with rules, unknown settings, columns and crown.json keys, and a device identity.
func fixture(t *testing.T, input, name string) {
	t.Helper()
	config := filepath.Join(input, name, "config")
	if err := os.MkdirAll(config, 0o700); err != nil {
		t.Fatal(err)
	}
	schema, err := os.ReadFile(filepath.Join("..", "..", "..", "experiments", "qt-296", "schema.sql"))
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(config, "crown.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{string(schema),
		"ALTER TABLE profiles ADD COLUMN latency_at INTEGER NOT NULL DEFAULT 0",
		`INSERT INTO settings VALUES ('inbound_socks_port','12080'),('remember_enable','false'),('remember_id','11'),
			('current_group','1'),('current_route_id','5'),('future_setting','keep me'),('device_id','dev-fixture')`,
		`INSERT INTO groups (id,name,profiles_json,created_at,updated_at) VALUES (1,'Group 1','[11,12]',1,1)`,
		`INSERT INTO groups_order VALUES (1,1)`,
		`INSERT INTO profiles (id,type,name,gid,outbound_json,created_at,updated_at) VALUES
			(11,'shadowsocks','North',1,'{"type":"shadowsocks","tag":"North","server":"127.0.0.1","server_port":18388,"method":"aes-128-gcm","password":"crown-test","future":{"enabled":true}}',1,1),
			(12,'socks','East',1,'{"type":"socks","tag":"East","server":"203.0.113.12","server_port":1081}',1,1)`,
		`INSERT INTO route_profiles (id,name,created_at,updated_at) VALUES (5,'Global',1,1)`,
		`INSERT INTO route_rules (route_profile_id,rule_order,ip_cidr_json,outbound_id) VALUES (5,0,'["192.0.2.0/24"]',-1)`,
		`INSERT INTO entity_ids (profile_last_id,group_last_id,route_profile_last_id) VALUES (12,1,5)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	ui := `{"connection_method":"proxy_only","traffic_mode":"custom","future_ui":{"version":42}}`
	os.WriteFile(filepath.Join(config, "crown.json"), []byte(ui), 0o600)
	os.WriteFile(filepath.Join(config, "hwid"), []byte("0123456789abcdef0123456789abcdef"), 0o600)
}

func lab(t *testing.T, args ...string) (int, string) {
	t.Helper()
	var out bytes.Buffer
	code := run(args, &out, time.Now)
	return code, out.String()
}

func newLab(t *testing.T, cases ...string) string {
	t.Helper()
	root := t.TempDir()
	input := filepath.Join(root, "input")
	for _, c := range cases {
		fixture(t, input, c)
	}
	scratch := filepath.Join(root, "run")
	if code, out := lab(t, "init", "-scratch", scratch, "-input", input, "-cases", strings.Join(cases, ",")); code != exitOK {
		t.Fatalf("init: %d %s", code, out)
	}
	return scratch
}

func TestGuardRefusesAnythingButAFreshMarkedCase(t *testing.T) {
	scratch := newLab(t, "upgrade")
	input := filepath.Join(filepath.Dir(scratch), "input")
	if code, _ := lab(t, "init", "-scratch", scratch, "-input", input, "-cases", "upgrade"); code != exitRefused {
		t.Fatalf("an existing scratch directory was reused: %d", code)
	}
	appdata := filepath.Join(scratch, "upgrade")
	if _, err := labConfig(appdata, time.Now()); err != nil {
		t.Fatal(err)
	}
	// The fixture source itself, a stale scratch directory and a case with another nonce are refused.
	if _, err := labConfig(filepath.Join(input, "upgrade"), time.Now()); err == nil {
		t.Fatal("the unmarked input was accepted")
	}
	if _, err := labConfig(appdata, time.Now().Add(maxScratchAge+time.Hour)); err == nil {
		t.Fatal("a stale scratch directory was accepted")
	}
	os.WriteFile(filepath.Join(appdata, appdataMarker), []byte(strings.Repeat("0", 32)), 0o600)
	if code, _ := lab(t, "probe", "-appdata", appdata); code != exitRefused {
		t.Fatal("a case with another nonce was accepted")
	}
	if insideScratch(appdata, filepath.Join(filepath.Dir(scratch), "x.json")) == nil ||
		insideScratch(appdata, filepath.Join(appdata, "config", "x.json")) == nil ||
		insideScratch(appdata, filepath.Join(scratch, "evidence.json")) != nil {
		t.Fatal("insideScratch")
	}
	if validName("../x") || validName("") || !validName("repair") {
		t.Fatal("validName")
	}
}

func TestQtHoldingTheLockStopsEveryGoWrite(t *testing.T) {
	scratch := newLab(t, "upgrade")
	appdata := filepath.Join(scratch, "upgrade")
	config := filepath.Join(appdata, "config")
	if code, out := lab(t, "inspect", "-appdata", appdata, "-work", filepath.Join(scratch, "w"), "-out", filepath.Join(scratch, "a.json")); code != exitOK {
		t.Fatal(out)
	}
	qt, err := storage.Acquire(config, "gui")
	if err != nil {
		t.Fatal(err)
	}
	if code, out := lab(t, "probe", "-appdata", appdata); code != exitBusy || !strings.Contains(out, `"gui"`) {
		t.Fatalf("probe: %d %s", code, out)
	}
	if code, _ := lab(t, "edit", "-appdata", appdata, "-work", filepath.Join(scratch, "we"), "-out", filepath.Join(scratch, "e.json")); code != exitBusy {
		t.Fatalf("edit under Qt's lock: %d", code)
	}
	qt.Release()
	lab(t, "inspect", "-appdata", appdata, "-work", filepath.Join(scratch, "w"), "-out", filepath.Join(scratch, "b.json"))
	if code, out := lab(t, "compare", "-mode", "unchanged", "-appdata", appdata, "-before", filepath.Join(scratch, "a.json"),
		"-after", filepath.Join(scratch, "b.json"), "-out", filepath.Join(scratch, "c.json")); code != exitOK {
		t.Fatal(out)
	}
}

func TestGoHoldingTheLockKeepsQtOut(t *testing.T) {
	scratch := newLab(t, "upgrade")
	appdata := filepath.Join(scratch, "upgrade")
	ready, release := filepath.Join(scratch, "ready.json"), filepath.Join(scratch, "release")
	done := make(chan int)
	go func() {
		code, _ := lab(t, "hold", "-appdata", appdata, "-ready", ready, "-release", release, "-timeout", "30s")
		done <- code
	}()
	for i := 0; i < 100; i++ {
		if _, err := os.Stat(ready); err == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if _, err := storage.Acquire(filepath.Join(appdata, "config"), "gui"); err != storage.ErrBusy {
		t.Fatalf("Qt's mode got the lock while Go held it: %v", err)
	}
	if o, _ := storage.ReadOwner(filepath.Join(appdata, "config")); o.Mode != storage.LockMode {
		t.Fatalf("owner %+v", o)
	}
	os.WriteFile(release, nil, 0o600)
	if code := <-done; code != exitOK {
		t.Fatalf("hold: %d", code)
	}
}

func TestHandoverKeepsIdentityUnknownDataAndEdits(t *testing.T) {
	scratch := newLab(t, "upgrade")
	appdata := filepath.Join(scratch, "upgrade")
	p := func(n string) string { return filepath.Join(scratch, n) }
	lab(t, "inspect", "-appdata", appdata, "-work", p("w"), "-out", p("before.json"))
	if code, out := lab(t, "edit", "-appdata", appdata, "-work", p("we"), "-out", p("edit.json")); code != exitOK {
		t.Fatalf("edit: %s", out)
	}
	var e EditReport
	readJSON(p("edit.json"), &e)
	if e.Renamed != 11 || e.Added != 13 || !e.ReturnHWID || !e.ReturnPlanOK {
		t.Fatalf("edit report %+v", e)
	}
	// Stand-in for Qt's -dump-configs manifest (the VM run uses the real one).
	// The Qt display name comes from the tag, not the name column.
	db, err := sql.Open("sqlite", filepath.Join(appdata, "config", "crown.db"))
	if err != nil {
		t.Fatal(err)
	}
	var tag string
	err = db.QueryRow("SELECT json_extract(outbound_json,'$.tag') FROM profiles WHERE id=11").Scan(&tag)
	db.Close()
	if err != nil || tag != "North · Go" {
		t.Fatalf("Qt would show a stale outbound name: %v", err)
	}
	dump := p("dump")
	os.Mkdir(dump, 0o700)
	manifest, _ := json.Marshal(map[string]any{"format": 1, "profiles": []map[string]any{
		{"id": 11, "name": tag, "config": map[string]any{"file": "profile-11.json"}},
		{"id": 12, "name": "East", "config": map[string]any{"file": "profile-12.json"}},
		{"id": 13, "name": "Из Go", "config": map[string]any{"file": "profile-13.json"}},
	}})
	os.WriteFile(filepath.Join(dump, "manifest.json"), manifest, 0o600)
	if code, out := lab(t, "inspect", "-appdata", appdata, "-work", p("w"), "-dump", dump, "-out", p("after.json")); code != exitOK {
		t.Fatal(out)
	}
	code, out := lab(t, "compare", "-mode", "handover", "-appdata", appdata, "-before", p("before.json"),
		"-after", p("after.json"), "-edit", p("edit.json"), "-out", p("result.json"))
	if code != exitOK {
		t.Fatal(out)
	}
	// No credential or setting value of the fixture reaches a report.
	for _, f := range []string{"before.json", "after.json", "edit.json", "result.json"} {
		data, _ := os.ReadFile(p(f))
		for _, secret := range []string{"crown-test", "keep me", "dev-fixture", "0123456789abcdef", "203.0.113.12"} {
			if strings.Contains(string(data), secret) {
				t.Fatalf("%s carries %q", f, secret)
			}
		}
	}
	if strings.Contains(out, "crown-test") {
		t.Fatal("stdout carries a credential")
	}
	// A lost unknown setting fails the comparison.
	var a Report
	readJSON(p("after.json"), &a)
	delete(a.DB.Settings, "future_setting")
	var b Report
	readJSON(p("before.json"), &b)
	if compareHandover(&b, &a, &e, true).passed() {
		t.Fatal("a lost unknown setting passed")
	}
}

func TestBlockedTransferLeavesNoTrace(t *testing.T) {
	scratch := newLab(t, "dependencies")
	appdata := filepath.Join(scratch, "dependencies")
	p := func(n string) string { return filepath.Join(scratch, n) }
	lab(t, "inspect", "-appdata", appdata, "-work", p("w"), "-out", p("before.json"))
	// DefaultSupport does not apply routes yet: the active route blocks the transfer.
	if code, out := lab(t, "edit", "-appdata", appdata, "-support", "default", "-work", p("we"), "-out", p("edit.json")); code != exitBlocked {
		t.Fatalf("edit: %d %s", code, out)
	}
	lab(t, "inspect", "-appdata", appdata, "-work", p("w"), "-out", p("after.json"))
	if code, out := lab(t, "compare", "-mode", "unchanged", "-appdata", appdata, "-before", p("before.json"),
		"-after", p("after.json"), "-out", p("result.json")); code != exitOK {
		t.Fatal(out)
	}
}
