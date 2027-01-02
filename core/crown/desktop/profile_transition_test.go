package desktop

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"ThroneCore/crown/desktop/catalog"
	"ThroneCore/crown/desktop/routing"
	"ThroneCore/crown/desktop/storage"
	services "ThroneCore/crown/routing"
)

// Only materialize Qt's starting files, without the other fixture's pin,
// backup or .lock. No test in this file launches a renderer.
func transitionFixture(t *testing.T) (string, qtClientCase) {
	t.Helper()
	parent := filepath.Join(t.TempDir(), "Профили")
	for _, key := range []string{"LOCALAPPDATA", "HOME", "XDG_CONFIG_HOME"} {
		t.Setenv(key, parent)
	}
	t.Setenv("CROWN_LIBRARY_TEST_VM", "1")
	dir, err := libraryParent()
	qtClientOK(t, err)
	if !strings.HasPrefix(dir, parent) {
		t.Fatal("refusing non-fixture profile")
	}
	root := filepath.Join(dir, libraryName(true)+"-transition")
	c := qtClientCase{dir: filepath.Join(root, "config")}
	for name, data := range qtClientSeed(t).files(t) {
		if !strings.HasPrefix(name, "crown/return/") {
			qtClientWrite(t, c.dir, name, data)
		}
	}
	return root, c
}

func TestQtTransitionArchiveNames(t *testing.T) {
	for _, name := range []string{"снимок_42.thrn", "a-1.thrn", strings.Repeat("a", 195) + ".thrn"} {
		if !ValidQtArchiveName(name) {
			t.Errorf("refused %q", name)
		}
	}
	for _, name := range []string{"", ".thrn", "a", "path/.thrn", "../x.thrn", "subfolder\\file.thrn", "/a.thrn",
		"C:x.thrn", "a:b.thrn", "a.b.thrn", "a b.thrn", "a\n.thrn", "r\x00.thrn", "x\u202e.thrn", "\xff.thrn",
		"a.THRN", "Con.thrn", "nUl.thrn", "PRN.thrn", "aux.thrn", "COM1.thrn", "LPT9.thrn", "LPT².thrn",
		strings.Repeat("a", 196) + ".thrn"} {
		if ValidQtArchiveName(name) {
			t.Errorf("accepted %q", name)
		}
	}
}

func TestQtTransitionReadOnly(t *testing.T) {
	root, c := transitionFixture(t)
	ctx := t.Context()
	before := c.files(t)
	handover, err := RunQtTransition(ctx, "check", 0, 0, "")
	qtClientOK(t, err)
	if handover || !reflect.DeepEqual(before, c.files(t)) {
		t.Fatal("check wrote to the profile or authorized a handover")
	}
	for _, v := range []struct {
		action string
		a, b   int64
		name   string
	}{
		{"", 0, 0, ""}, {"check", 0, 0, "x.thrn"}, {"check", 1, 0, ""},
		{"select", 0, 602, ""}, {"select", 41, -1, ""}, {"select", 41, 41, ""},
		{"select", 1 << 31, 41, ""}, {"select", 41, 1 << 31, ""}, {"select", 41, 602, "x.thrn"},
		{"return", 1, 0, "x.thrn"}, {"return", 0, 0, "../x.thrn"}, {"return", 0, 0, "x.thrn"},
	} {
		ok, err := runQtTransition(ctx, v.action, v.a, v.b, v.name,
			func(*QtReturn, context.Context, string) (bool, error) {
				t.Fatal("unexpected dialog")
				return false, nil
			})
		if ok || err != errProfileData {
			t.Errorf("unexpected result for %v: %v %v", v, ok, err)
		}
	}
	for _, env := range []string{"", "true", "0"} {
		t.Setenv("CROWN_LIBRARY_TEST_VM", env)
		if ok, err := RunQtTransition(ctx, "select", 41, 602, ""); ok || err != errProfileData {
			t.Fatal("selection outside VM")
		}
	}
	t.Setenv("CROWN_LIBRARY_TEST_VM", "1")
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if ok, err := RunQtTransition(cancelled, "select", 41, 602, ""); ok || err != context.Canceled {
		t.Fatal("cancelled selection")
	}
	if !reflect.DeepEqual(before, c.files(t)) {
		t.Fatal("rejected action modified data")
	}
	qtClientWrite(t, c.dir, "crown.json", []byte(strings.Replace(qtClientPrefs, "proxy_only", "tun", 1)))
	before = c.files(t)
	for _, call := range []struct {
		action string
		a, b   int64
	}{{"check", 0, 0}, {"select", 41, 602}} {
		if ok, err := RunQtTransition(ctx, call.action, call.a, call.b, ""); ok || err != storage.ErrBlocked {
			t.Fatalf("unsupported dependency: %v %v", ok, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(c.dir, storage.LockFileName)); !os.IsNotExist(err) || !reflect.DeepEqual(before, c.files(t)) {
		t.Fatal("preflight modified the profile")
	}
	items, err := os.ReadDir(root)
	qtClientOK(t, err)
	if len(items) != 1 || items[0].Name() != "config" {
		t.Fatal("unexpected preflight leftovers")
	}
}

func TestQtTransitionResume(t *testing.T) {
	root, c := transitionFixture(t)
	ctx := t.Context()
	pin := filepath.Join(root, "return.ref")
	before := c.files(t)
	rival, err := storage.Acquire(c.dir, "gui")
	qtClientOK(t, err)
	defer rival.Release()
	if ok, err := RunQtTransition(ctx, "select", 41, 602, ""); ok || err != storage.ErrBusy {
		t.Fatalf("busy: %v %v", ok, err)
	}
	qtClientOK(t, rival.Release())
	if !reflect.DeepEqual(before, c.files(t)) {
		t.Fatal("busy profile modified")
	}
	for _, ids := range [][2]int64{{41, 602}, {602, 9009}} {
		ok, err := RunQtTransition(ctx, "select", ids[0], ids[1], "")
		qtClientOK(t, err)
		ref, err := readTransitionPin(pin)
		qtClientOK(t, err)
		if ok || ref == "" || c.ref != "" && c.ref != ref {
			t.Fatal("missing or replaced pin")
		}
		c.ref = ref
		s, q := c.open(t)
		if q.returnPhase(ctx) != "ready" {
			t.Fatal("cannot read pinned backup")
		}
		saved := c.files(t)
		for name, data := range before {
			// VACUUM INTO creates a self-contained database, not a byte copy.
			if name == "crown.db" {
				if !bytes.Equal(data, saved[name]) {
					t.Fatal("live database changed")
				}
				continue
			}
			if !bytes.Equal(data, saved["crown/return/"+filepath.Base(q.point.Dir)+"/files/"+name]) {
				t.Fatalf("original lost: %s", name)
			}
		}
		qtClientOK(t, s.Close())
	}
	c.refuse(t, func() error { _, err := RunQtTransition(ctx, "select", 41, 602, ""); return err })
	// An unrelated pre-existing file is never used as a backup.
	qtClientWrite(t, root, "taken.thrn", []byte("unrelated"))
	dialog := func(q *QtReturn, ctx context.Context, dest string) (bool, error) {
		if dest != filepath.Join(root, "снимок_42.thrn") || q.point.Reference() != c.ref {
			t.Fatal("wrong dialog arguments")
		}
		if owner, err := storage.Open(c.dir); !errors.Is(err, storage.ErrBusy) {
			if owner != nil {
				owner.Close()
			}
			t.Fatalf("missing exclusive owner: %v", err)
		}
		return true, nil
	}
	if ok, err := runQtTransition(ctx, "return", 0, 0, "taken.thrn", dialog); ok || err == nil {
		t.Fatal("existing destination accepted")
	}
	old, err := os.ReadFile(filepath.Join(root, "taken.thrn"))
	qtClientOK(t, err)
	if string(old) != "unrelated" {
		t.Fatal("existing destination overwritten")
	}
	for _, expected := range []error{nil, errors.New("private profile diagnostic")} {
		ok, err := runQtTransition(ctx, "return", 0, 0, "снимок_42.thrn", func(q *QtReturn, ctx context.Context, path string) (bool, error) {
			dialog(q, ctx, path)
			return false, expected
		})
		if ok || (expected == nil && err != nil) || (expected != nil && err != errProfileData) {
			t.Fatal("leaked diagnostic or unintended authorization")
		}
		ref, err := readTransitionPin(pin)
		qtClientOK(t, err)
		if ref != c.ref {
			t.Fatal("pin changed after refusal")
		}
	}
	previous := c.files(t)
	ok, err := runQtTransition(ctx, "return", 0, 0, "снимок_42.thrn", dialog)
	qtClientOK(t, err)
	if _, err := os.Lstat(pin); !os.IsNotExist(err) || !ok || !reflect.DeepEqual(previous, c.files(t)) {
		t.Fatal("handover did not retire only the pin")
	}
	s, _ := c.open(t)
	qtClientOK(t, s.Close())
	c.refuse(t, func() error { _, err := RunQtTransition(ctx, "select", 9009, 41, ""); return err })
}

func TestQtTransitionPinGuards(t *testing.T) {
	root, c := transitionFixture(t)
	ctx := t.Context()
	pin := filepath.Join(root, "return.ref")
	_, err := RunQtTransition(ctx, "select", 41, 602, "")
	qtClientOK(t, err)
	if saveTransitionPin(pin, "replacement") == nil {
		t.Fatal("overwrote a reference")
	}
	untouched := c.files(t)
	ok, err := runQtTransition(ctx, "return", 0, 0, "new.thrn", func(*QtReturn, context.Context, string) (bool, error) {
		qtClientWrite(t, root, "return.ref", []byte("changed"))
		return true, nil
	})
	if ok || err == nil || !reflect.DeepEqual(untouched, c.files(t)) {
		t.Fatal("changed pin accepted")
	}
	for _, raw := range []string{"changed", "", strings.Repeat("x", 257), qtClientSeed(t).ref} {
		qtClientWrite(t, root, "return.ref", []byte(raw))
		c.refuse(t, func() error { _, err := RunQtTransition(ctx, "select", 602, 41, ""); return err })
		data, err := os.ReadFile(pin)
		qtClientOK(t, err)
		if string(data) != raw {
			t.Fatal("overwrote an invalid pin")
		}
	}
}

func TestQtTransitionLinks(t *testing.T) {
	root, c := transitionFixture(t)
	ctx := t.Context()
	alias := filepath.Join(root, "alias")
	qtClientOK(t, os.Link(filepath.Join(c.dir, "crown.json"), alias))
	if ok, err := RunQtTransition(ctx, "select", 41, 602, ""); ok || err != errProfileData {
		t.Fatal("accepted hard linked settings")
	}
	qtClientOK(t, os.Remove(alias))
	_, err := RunQtTransition(ctx, "select", 41, 602, "")
	qtClientOK(t, err)
	pin := filepath.Join(root, "return.ref")
	qtClientOK(t, os.Link(pin, alias))
	c.refuse(t, func() error { _, err := RunQtTransition(ctx, "select", 602, 41, ""); return err })
	qtClientOK(t, os.Remove(alias))
	t.Run("symlink", func(t *testing.T) {
		if err := os.Symlink(pin, filepath.Join(c.dir, "link")); err != nil {
			t.Skip(err)
		}
		if ok, err := RunQtTransition(ctx, "select", 602, 41, ""); ok || err != errProfileData {
			t.Fatal("accepted linked entry")
		}
	})
}

// Obtain the expected ordered rules from the real Go planner for a
// synthetic fixed server. Convert its rule-set tags back to Qt's storage
// spelling. No listener, RPC, URL lookup or selector is involved.
func qtAutoFixture(t *testing.T, bare bool) (string, qtClientCase) {
	t.Helper()
	root, c := transitionFixture(t)
	db, err := sql.Open("sqlite", filepath.Join(c.dir, "crown.db"))
	qtClientOK(t, err)
	defer db.Close()
	tx, err := db.Begin()
	qtClientOK(t, err)
	defer tx.Rollback()
	ctx := t.Context()
	prefs := []byte(qtClientPrefs)
	v, err := catalog.FromQt(ctx, tx, prefs, nil)
	qtClientOK(t, err)
	req, err := v.ProxyRequest(ctx, tx, prefs)
	qtClientOK(t, err)
	config, err := (routePolicy{Mode: routing.ModeAuto, Detect: true}).compose(v, req.Config)
	qtClientOK(t, err)
	var plan struct {
		Route struct {
			Final string
			Rules []routeObject
			Sets  []struct{ Tag, URL string } `json:"rule_set"`
		}
	}
	qtClientOK(t, json.Unmarshal(config, &plan))
	rules := plan.Route.Rules
	if plan.Route.Final != "proxy" || len(rules) <= 4 || rules[0]["outbound"] != "proxy" ||
		rules[1]["protocol"] != "dns" || rules[2]["ip_is_private"] != true || !reflect.DeepEqual(rules[3]["rule_set"], []any{"geosite-steam"}) {
		t.Fatal("expected the pinned probe, DNS, private networks, bundled services and Bypass_Russia")
	}
	rules = rules[1:]
	if bare {
		// Before Qt receives its first list there are only three rules.
		// The Go planner above always adds Steam (and the other services).
		rules = []routeObject{rules[0], rules[1], rules[len(rules)-1]}
	}
	_, err = tx.Exec(`INSERT INTO route_profiles(id,name,remote_rules) VALUES(1,'Default','[]');
 UPDATE route_profiles SET name='Crown · Standard',remote_rules='[]' WHERE id=3;
 INSERT INTO settings VALUES ('language','4'),('core_dns_in_port','5533'),('core_dns_in_lan','false');`)
	qtClientOK(t, err)
	for i, r := range rules {
		r["name"], r["type"] = fmt.Sprintf("Rule %d", i), "custom"
		out, private := -2, 0
		if r["outbound"] == "proxy" {
			out = -1
		}
		if r["ip_is_private"] == true {
			private = 1
		}
		protocol, _ := r["protocol"].(string)
		names, _ := r["process_name"].([]any)
		sets, _ := r["rule_set"].([]any)
		for j, tag := range sets {
			for _, s := range plan.Route.Sets {
				if s.Tag == tag && strings.HasPrefix(s.Tag, "roscomvpn-") {
					sets[j] = s.URL
				}
			}
		}
		encode := func(values []any) string {
			data, err := json.Marshal(append([]any{}, values...))
			qtClientOK(t, err)
			return string(data)
		}
		_, err = tx.Exec(`INSERT INTO route_rules
 (route_profile_id,rule_order,name,action,outbound_id,protocol,ip_is_private,process_name_json,rule_set_json,
 ip_version,network,inbound_json,domain_json,domain_suffix_json,domain_keyword_json,domain_regex_json,
 source_ip_cidr_json,ip_cidr_json,source_port_json,source_port_range_json,port_json,port_range_json,
 process_path_json,process_path_regex_json,reject_method,override_address,override_port,sniffers_json,
 strategy,wifi_ssid_json,wifi_bssid_json,tls_spoof,tls_spoof_method,package_name_json,tls_fragment_fallback_delay)
 VALUES (3,?,?,?,?,?,?,?,?,
 '','','[]','[]','[]','[]','[]',
 '[]','[]','[]','[]','[]','[]',
 '[]','[]','','','','[]',
 '','[]','[]','','','[]','')`, i, r["name"], r["action"], out, protocol, private, encode(names), encode(sets))
		qtClientOK(t, err)
	}
	fingerprint, err := json.Marshal(routeObject{"name": "Crown · Standard", "default": -1, "raw": false, "rawRoute": "", "rules": rules, "dns": nil})
	qtClientOK(t, err)
	keys := routeObject{"managed_route_smart": 3, "routing_smart_template": fmt.Sprintf("%x", sha256.Sum256(fingerprint))}
	if !bare {
		keys["routing_services"] = qtServiceCache()
	}
	data, err := json.Marshal(keys)
	qtClientOK(t, err)
	raw := strings.Replace(qtClientPrefs, `"custom"`, `"auto",`+string(data[1:len(data)-1]), 1)
	if !bare {
		v, err = catalog.FromQt(ctx, tx, []byte(raw), nil)
		qtClientOK(t, err)
		if v.Mode != routing.ModeAuto || v.Selection.Stored != routing.ServerChoice(41) {
			t.Fatal("did not resolve Auto traffic with a fixed server")
		}
		if _, err := v.QtChoicePort(ctx, tx, []byte(raw)); err != nil {
			t.Fatal("planner and Qt selection disagree", err)
		}
		if req, err := v.ProxyRequest(ctx, tx, []byte(raw)); !errors.Is(err, catalog.ErrUnsupported) || req.Config != nil {
			t.Fatal("selection authorized a Go launch")
		}
	}
	qtClientOK(t, tx.Commit())
	qtClientOK(t, db.Close())
	qtClientWrite(t, c.dir, "crown.json", []byte(raw))
	return root, c
}

// Serialize the synthetic Qt RPC cache independently of the SQL route.
func qtServiceCache() routeObject {
	list := services.Bundled().ForOS(runtime.GOOS)
	var groups, items []routeObject
	for _, g := range list.Groups {
		groups = append(groups, routeObject{"title": g.Title, "id": g.ID, "subtitle": g.Subtitle})
	}
	for _, s := range list.Services {
		var rules []routeObject
		for _, r := range s.Rules {
			sets := []routeObject{}
			for _, set := range r.RuleSets {
				sets = append(sets, routeObject{"url": set.URL(), "listName": set.ListName()})
			}
			rule := routeObject{"processNames": append([]string{}, r.Processes.For(runtime.GOOS)...), "ruleSets": sets}
			if r.Fixed != "" {
				rule["fixed"] = r.Fixed
			}
			rules = append(rules, rule)
		}
		items = append(items, routeObject{"title": s.Title, "id": s.ID, "group": s.Group,
			"subtitle": s.Subtitle, "rules": rules, "default": s.Default})
	}
	return routeObject{"version": list.Version, "services": items, "groups": groups}
}

func TestQtTransitionAuto(t *testing.T) {
	root, c := qtAutoFixture(t, false)
	ctx := t.Context()
	before := c.files(t)
	report, err := storage.Preflight(c.dir, root, storage.DefaultSupport())
	qtClientOK(t, err)
	if !report.DB.Blocked() || len(report.Findings) == 0 || report.Findings[0].Code != "traffic_mode" {
		t.Fatal("Auto escaped the detached picker")
	}
	if ok, err := RunQtTransition(ctx, "check", 0, 0, ""); err != nil || ok || !reflect.DeepEqual(before, c.files(t)) {
		t.Fatal("check refused or changed the fixture", err)
	}
	w := qtWizard{}
	if w.inspect(root) != "intro" || w.lang != "ru" {
		t.Fatal("wrong initial phase or language", w.lang)
	}
	trial := wizardTrial{root: root}
	trial.run(t, "intro -> begin", wizardPage("pick", "First #41", "Middle #602", 1, 2)+" -> select",
		wizardPage("changed", "Middle #602", "First #41", 1, 2)+" -> exit")
	first := c.files(t)
	want := bytes.Replace(before["crown.json"], []byte("\n  \"server_choice\" : \"server:41\""), []byte("\n  \"server_choice\" : \"server:602\""), 1)
	originals := c.files(t)
	for path := range originals {
		if strings.HasPrefix(path, "crown/return/") {
			delete(originals, path)
		}
	}
	original := before["crown.json"]
	before["crown.json"] = want
	if !reflect.DeepEqual(originals, before) {
		t.Fatal("selection changed more than the top-level server_choice")
	}
	if w.inspect(root) != "resume" || w.lang != "ru" {
		t.Fatal("lost the pin or language")
	}
	c.ref, err = readTransitionPin(filepath.Join(root, "return.ref"))
	qtClientOK(t, err)
	s, q := c.open(t)
	if q.returnPhase(ctx) != "ready" || q.dialogLanguage() != "ru" {
		t.Fatal("Qt return unavailable")
	}
	// Even a caller supplying a permissive callback cannot approve a
	// target whose checked outbound cannot be built.
	c.refuse(t, func() error {
		return s.ChangeReturnChoice(ctx, q.point, 602, 77, func(*sql.DB, []byte) error {
			t.Fatal("invalid target reached authorization")
			return nil
		})
	})
	qtClientOK(t, s.Close())
	c.refuse(t, func() error { _, err := RunQtTransition(ctx, "select", 602, 77, ""); return err })
	ok, err := RunQtTransition(ctx, "select", 602, 41, "")
	qtClientOK(t, err)
	first["crown.json"] = original
	if ok || !reflect.DeepEqual(first, c.files(t)) {
		t.Fatal("reverse selection changed other files or the return point")
	}
}

func TestQtTransitionAutoBlocked(t *testing.T) {
	for name, statement := range map[string]string{
		"before first service list": "",
		"same group override":       "UPDATE groups SET route_id=3",
		"other group override":      "UPDATE groups SET route_id=1",
		"chain":                     "UPDATE groups SET landing_proxy_id=602",
		"wrong route":               "UPDATE settings SET value='1' WHERE key='current_route_id'",
		"host DNS":                  "INSERT INTO settings VALUES('dns_final_out','direct')",
		"unknown DNS":               "INSERT INTO settings VALUES('dns_future','true')",
		"remembered launch":         "UPDATE settings SET value='true' WHERE key='remember_enable'",
		"imported route":            "UPDATE groups SET import_sub_route=1",
		"remote":                    "UPDATE route_profiles SET is_remote=1 WHERE id=3",
		"raw":                       "UPDATE route_profiles SET is_raw=1 WHERE id=3",
		"endpoint":                  "UPDATE route_profiles SET endpoint_profile_ids='[41]' WHERE id=3",
		"own DNS":                   "UPDATE route_profiles SET custom_dns=1 WHERE id=3",
		"final":                     "UPDATE route_profiles SET default_outbound_id=-2 WHERE id=3",
		"disabled":                  "UPDATE route_rules SET disabled=1 WHERE rule_order=0",
		"unknown column":            "ALTER TABLE route_rules ADD COLUMN new_match TEXT",
		"unknown action":            "UPDATE route_rules SET action='future' WHERE rule_order=0",
		"unknown outbound":          "UPDATE route_rules SET outbound_id=-9 WHERE rule_order=1",
		"extra condition":           "UPDATE route_rules SET network='udp' WHERE rule_order=1",
		"corrupt list":              "UPDATE route_rules SET domain_json='[}' WHERE rule_order=2",
		"blob":                      "UPDATE route_rules SET rule_set_json=CAST(rule_set_json AS BLOB)",
		"service direction":         "UPDATE route_rules SET outbound_id=-1 WHERE rule_order=2",
		"additional rule":           "INSERT INTO route_rules(route_profile_id,rule_order,disabled) VALUES(3,99,1)",
		"gap":                       "UPDATE route_rules SET rule_order=99 WHERE rule_order=2",
		"missing":                   "DELETE FROM route_rules WHERE rule_order=2",
	} {
		t.Run(name, func(t *testing.T) {
			root, c := qtAutoFixture(t, statement == "")
			if statement != "" {
				qtClientSQL(t, c.dir, statement)
			}
			qtRefuseAuto(t, root, c)
		})
	}
	root, c := qtAutoFixture(t, false)
	raw := string(c.files(t)["crown.json"])
	for _, bad := range []string{
		`"managed_route_whitelist":1`, `"managed_route_smart":3`, `"routing_own_rules":null`,
		`"routing_service_choices":["steam:vpn"]`, `"routing_future":true`, `"smart_route_link":"other"`,
		`"simple_routing":{}`, `"traffic_mod\u0065":"auto"`,
	} {
		qtClientWrite(t, c.dir, "crown.json", []byte("{"+bad+","+raw[1:]))
		qtRefuseAuto(t, root, c)
	}
	for from, to := range map[string]string{
		`"auto"`: `"new"`, `"proxy_only"`: `"proxy"`, `"server:41"`: `"auto"`,
		`"managed_route_smart":3`: `"managed_route_smart":1`, `"routing_smart_template":"`: `"routing_smart_template":"0`,
		`"geosite-steam"`: `"geosite-other"`, `"version":1`: `"version":2`,
	} {
		qtClientWrite(t, c.dir, "crown.json", []byte(strings.ReplaceAll(raw, from, to)))
		qtRefuseAuto(t, root, c)
	}
}

func qtRefuseAuto(t *testing.T, root string, c qtClientCase) {
	t.Helper()
	before := c.files(t)
	for _, action := range []string{"check", "select"} {
		var a, b int64
		if action == "select" {
			a, b = 41, 602
		}
		if ok, err := RunQtTransition(t.Context(), action, a, b, ""); ok || err != storage.ErrBlocked {
			t.Fatal("unsupported Auto profile", action, err)
		}
	}
	_, lockErr := os.Lstat(filepath.Join(c.dir, storage.LockFileName))
	if _, err := os.Lstat(filepath.Join(root, "return.ref")); !os.IsNotExist(err) || !os.IsNotExist(lockErr) || !reflect.DeepEqual(before, c.files(t)) {
		t.Fatal("blocked check created a pin, lock or changed data")
	}
}
