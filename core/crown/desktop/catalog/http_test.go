package catalog

import (
	"bytes"
	"errors"
	"testing"

	"ThroneCore/crown/launchplan"
	"ThroneCore/crown/subscription"
)

func TestNativeHTTPSelection(t *testing.T) {
	const base = `{"type":"http","tag":"same","server":"node.example.test","server_port":444,"headers":{"X-Example":"`
	rows := subscription.ParseBody([]byte(`{"outbounds":[` + base + `first"}},` + base + `second"}}]}`))
	if len(rows) != 2 || rows[0].Check().Key == rows[1].Check().Key {
		t.Fatal("distinct plans collapsed")
	}
	tx, _ := proxyFixture(t)
	for i, e := range rows {
		kind, raw, ok := ImportedOutbound(e)
		if !ok || kind != "http" {
			t.Fatal("projection failed")
		}
		if _, err := tx.Exec("UPDATE profiles SET type=?,outbound_json=? WHERE id=?", kind, raw, 11+i); err != nil {
			t.Fatal("fixture update failed")
		}
	}
	v, err := FromQt(t.Context(), tx, []byte(proxyChoice), nil)
	if err != nil {
		t.Fatal("cannot read catalog")
	}
	r, err := v.ProxyRequest(t.Context(), tx, []byte(proxyChoice))
	want, planErr := rows[1].Plan(launchplan.Settings{LocalPort: 17321, Stats: true})
	if err != nil || planErr != nil || r.ProfileID != 12 || !bytes.Equal(r.Config, want) || !bytes.Contains(r.Config, []byte(`"second"`)) || bytes.Contains(r.Config, []byte(`"first"`)) {
		t.Fatal("wrong selected plan")
	}
	run(t, tx, "UPDATE profiles SET outbound_json=(SELECT outbound_json FROM profiles WHERE id=11) WHERE id=12")
	r, err = v.ProxyRequest(t.Context(), tx, []byte(proxyChoice))
	if !errors.Is(err, ErrChanged) || len(r.Config) != 0 {
		t.Fatal("stale plan accepted")
	}
}

func TestNativeHTTPDoesNotEnableLinkProjection(t *testing.T) {
	rows := subscription.ParseBody([]byte("http://node.example.test:444?headers=X-Example,first,X-Example,second"))
	if len(rows) != 1 || !rows[0].Check().Available() {
		t.Fatal("link fixture changed")
	}
	if _, _, ok := ImportedOutbound(rows[0]); ok {
		t.Fatal("lossy link projection")
	}
}
