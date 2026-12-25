package storage

import (
	"bytes"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"
	"unicode/utf16"
)

// The synthetic Qt profiles of experiments/qt-296/fixtures.py, built from the same schema.sql.
var fixtureUI = map[string]any{
	"connection_method": "proxy_only", "traffic_mode": "custom", "update_check_auto": false,
	"onboarding_method_done": true, "onboarding_routing_done": true, "tray_hint_shown": true,
	"future_ui": map[string]any{"version": 42},
}

func schemaSQL(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "experiments", "qt-296", "schema.sql"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func mustExec(t *testing.T, db *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := db.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

func populate(t *testing.T, db *sql.DB, kase string) {
	t.Helper()
	mustExec(t, db, schemaSQL(t))
	if kase != "upgrade" {
		mustExec(t, db, "ALTER TABLE profiles ADD COLUMN latency_at INTEGER NOT NULL DEFAULT 0")
	}
	settings := map[string]string{
		"inbound_socks_port": "12080", "remember_enable": "false", "remember_id": "11", "current_group": "1",
		"current_route_id": "5", "direct_dns": "192.0.2.53", "remote_dns": "198.51.100.53", "sub_auto_update": "0",
		"vpn_mtu": "1280", "vpn_strict_route": "true", "future_setting": "keep me", "device_id": "dev-fixture",
	}
	if kase == "upgrade" {
		settings["direct_dns_strategy"] = "ipv4_only"
		settings["ntp_interval"] = "5 мин."
	}
	for k, v := range settings {
		mustExec(t, db, "INSERT INTO settings VALUES (?,?)", k, v)
	}
	type prof struct {
		gid int
		ob  map[string]any
	}
	profiles := map[int]prof{11: {1, map[string]any{"type": "shadowsocks", "tag": "North", "server": "127.0.0.1",
		"server_port": 18388, "method": "aes-128-gcm", "password": "crown-test", "future": map[string]any{"enabled": true}}}}
	multi := kase == "subscriptions"
	if multi || kase == "dependencies" {
		g := 1
		if multi {
			g = 2
		}
		profiles[12] = prof{g, map[string]any{"type": "socks", "tag": "East", "server": "203.0.113.12", "server_port": 1081}}
	}
	if kase == "dependencies" {
		profiles[13] = prof{1, map[string]any{"type": "chain", "name": "Both", "list": []int{11, 12}}}
		profiles[14] = prof{1, map[string]any{"type": "chain", "name": "Missing", "list": []int{11, 99}}}
	}
	groups := []int{1}
	if multi {
		groups = []int{1, 2}
	}
	for _, gid := range groups {
		var ids []int
		for pid, p := range profiles {
			if p.gid == gid {
				ids = append(ids, pid)
			}
		}
		sort.Ints(ids)
		idsJSON, _ := json.Marshal(ids)
		url, route := "", -1
		if multi {
			url = fmt.Sprintf("https://example.invalid/sub/%d", gid)
			if gid == 1 {
				route = 6
			}
		}
		mustExec(t, db, `INSERT INTO groups (id,name,url,skip_auto_update,profiles_json,route_id,created_at,updated_at)
			VALUES (?,?,?,1,?,?,1,1)`, gid, fmt.Sprintf("Group %d", gid), url, string(idsJSON), route)
		mustExec(t, db, "INSERT INTO groups_order VALUES (?,?)", gid, 2-gid)
	}
	for pid, p := range profiles {
		ob, _ := json.Marshal(p.ob)
		name, _ := p.ob["tag"].(string)
		if name == "" {
			name, _ = p.ob["name"].(string)
		}
		mustExec(t, db, "INSERT INTO profiles (id,type,name,gid,outbound_json,created_at,updated_at) VALUES (?,?,?,?,?,1,1)",
			pid, p.ob["type"], name, p.gid, string(ob))
	}
	mustExec(t, db, "INSERT INTO route_profiles (id,name,created_at,updated_at) VALUES (5,'Global',1,1)")
	for i, r := range [][2]any{{"192.0.2.11/32", -3}, {"192.0.2.0/24", -1}, {"127.0.0.1/32", -2}} {
		cidr, _ := json.Marshal([]any{r[0]})
		mustExec(t, db, "INSERT INTO route_rules (route_profile_id,rule_order,ip_cidr_json,outbound_id) VALUES (5,?,?,?)", i, string(cidr), r[1])
	}
	if multi {
		mustExec(t, db, "INSERT INTO route_profiles (id,name,default_outbound_id,created_at,updated_at) VALUES (6,'Group override',-2,1,1)")
	}
	maxProfile, lastGroup, lastRoute := 0, 1, 5
	for pid := range profiles {
		maxProfile = max(maxProfile, pid)
	}
	if multi {
		lastGroup, lastRoute = 2, 6
	}
	mustExec(t, db, "INSERT INTO entity_ids (profile_last_id,group_last_id,route_profile_last_id) VALUES (?,?,?)", maxProfile, lastGroup, lastRoute)
}

// makeProfile builds <root>/config like fixtures.py and returns the config directory. Qt keeps crown.db in WAL.
func makeProfile(t *testing.T, root, kase string) string {
	t.Helper()
	config := filepath.Join(root, "config")
	if err := os.MkdirAll(config, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(config, "crown.db")
	if kase == "clean" {
		os.WriteFile(path, nil, 0o600)
		return config
	}
	db, err := openSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, "PRAGMA journal_mode = WAL")
	populate(t, db, kase)
	db.Close()
	ui, _ := json.Marshal(fixtureUI)
	os.WriteFile(filepath.Join(config, "crown.json"), ui, 0o600)
	os.WriteFile(filepath.Join(config, "hwid"), []byte("0123456789abcdef0123456789abcdef"), 0o600)
	os.MkdirAll(filepath.Join(config, "crown", "telemetry"), 0o700)
	os.WriteFile(filepath.Join(config, "crown", "telemetry", "queue.json"), []byte(`[{"event":"once"}]`), 0o600)
	os.WriteFile(filepath.Join(config, "crown", "auto-memory.json"), []byte(`{}`), 0o600)
	os.WriteFile(filepath.Join(config, "future-file.bin"), []byte{1, 2, 3}, 0o600)
	if kase == "repair" {
		os.WriteFile(filepath.Join(config, "repair-journal.json"), []byte(`{"version":1,"changes":[]}`), 0o600)
	}
	return config
}

// qtArchive encodes a THRN file as fixtures.py does, independently of WriteArchive.
func qtArchive(version uint32, meta map[string]any, files map[string][]byte) []byte {
	var b bytes.Buffer
	u32 := func(n uint32) { binary.Write(&b, binary.LittleEndian, n) }
	str := func(s string) {
		u := utf16.Encode([]rune(s))
		u32(uint32(2 * len(u)))
		binary.Write(&b, binary.LittleEndian, u)
	}
	b.WriteString("THRN")
	u32(version)
	m, _ := json.Marshal(meta)
	str(string(m))
	keys := sortedKeys(files)
	u32(uint32(len(keys)))
	for _, k := range keys {
		str(k)
		u32(uint32(len(files[k])))
		b.Write(files[k])
	}
	return b.Bytes()
}

// qtRead opens a config directory's crown.db as the Qt client would after a return and reads one value.
func qtRead(t *testing.T, config, q string, args ...any) string {
	t.Helper()
	db, err := openSQLite(filepath.Join(config, "crown.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var s sql.NullString
	if err := db.QueryRow(q, args...).Scan(&s); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return s.String
}

// tempDir is t.TempDir with a patient cleanup: on Windows a scanner may hold a just-deleted -wal or -shm for a
// moment, which leaves it "delete pending" and fails t.TempDir's cleanup.
func tempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "crown-storage-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for i := 0; i < 50; i++ {
			if os.RemoveAll(dir) == nil {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Logf("could not remove %s", dir)
	})
	return dir
}
