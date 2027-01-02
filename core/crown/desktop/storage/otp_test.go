package storage

import (
	"fmt"
	"strings"
	"testing"
)

func TestPreflightChecksOTPWithoutIssuingIt(t *testing.T) {
	dir := makeProfile(t, tempDir(t), "upgrade")
	setLive(t, dir, `UPDATE profiles SET type='openvpn', outbound_json='{"type":"openvpn","username":"u","password":"private{otp}","otp_profile_id":1}' WHERE id=11`)
	setLive(t, dir, `CREATE TABLE otp_profiles(id INTEGER PRIMARY KEY,secret TEXT,algorithm INTEGER,type INTEGER,digits INTEGER,period INTEGER,counter INTEGER,updated_at INTEGER)`)
	check := func(active, broken bool) {
		t.Helper()
		before := treeHash(t, dir)
		rep, err := Preflight(dir, tempDir(t), testSupport())
		if err != nil || rep.DB == nil {
			t.Fatalf("preflight failed: %v", err)
		}
		if got := treeHash(t, dir); got != before {
			t.Fatal("preflight wrote data")
		}
		findings := rep.DB.Findings
		if hasCode(findings, "active_otp") != (active && broken) || hasCode(findings, "profile_otp") != broken || active && !rep.Blocked() || !active && rep.Blocked() {
			t.Fatalf("unexpected binding decision %+v", findings)
		}
		if strings.Contains(fmt.Sprint(findings), "private") {
			t.Fatal("credential in finding")
		}
	}
	check(true, true)
	for _, typ := range []string{"'openvpn-client'", "CAST('openvpn' AS BLOB)", "CAST('openvpn-client' AS BLOB)"} {
		setLive(t, dir, "UPDATE profiles SET type="+typ+" WHERE id=11")
		check(true, true)
	}
	setLive(t, dir, `UPDATE settings SET value='-1' WHERE key='remember_id'`)
	check(false, true)
	setLive(t, dir, `INSERT INTO otp_profiles VALUES(1,'GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ',0,1,6,30,4,0)`)
	setLive(t, dir, `UPDATE settings SET value='11' WHERE key='remember_id'`)
	check(true, false)
	if qtRead(t, dir, "SELECT counter FROM otp_profiles WHERE id=1") != "4" {
		t.Fatal("counter advanced during check")
	}
}
