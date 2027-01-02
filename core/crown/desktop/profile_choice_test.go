package desktop

import (
	"bytes"
	"reflect"
	"testing"

	"ThroneCore/crown/desktop/routing"
)

func TestProfileChoiceMatchesReload(t *testing.T) {
	w, raw := profileWindowFixture(t)
	if _, err := w.source.DB.Exec(`INSERT INTO groups(id,name,url,profiles_json) VALUES(2,'Second','https://example.test/second','[14]');
 INSERT INTO groups_order VALUES (2,1);
 INSERT INTO profiles(id,gid,name,type,outbound_json) VALUES
 (14,2,'D','shadowsocks','{"type":"shadowsocks","tag":"Another","server":"10.2.0.14","server_port":444,"method":"aes-128-gcm","password":"hidden-token"}')`); err != nil {
		t.Fatal(err)
	}
	list, err := w.source.load(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	w.list = list
	w.idle()
	for _, id := range []int64{11, 12, 14, 12, 11, 14, 11} {
		var key string
		for k, n := range w.list.ids {
			if n == id {
				key = k
			}
		}
		selectAndWait(w, t.Context(), command{Action: "select", Server: key})
		fresh, err := w.source.load(t.Context(), nil)
		if err != nil || fresh.view.Selection.Stored.Server != id || !reflect.DeepEqual(fresh, w.list) {
			t.Fatalf("choice %d differs from reload, error %v", id, err)
		}
	}
	*raw = bytes.ReplaceAll(*raw, []byte("hidden-future"), []byte("different"))
	previous := bytes.Clone(*raw)
	selectAndWait(w, t.Context(), command{Action: "select", Server: w.list.rows[0].ID})
	if !bytes.Equal(previous, *raw) || w.state.Phase != "failed" || w.list.view.Selection.Stored.Server != 11 {
		t.Fatal("stale preferences overwritten")
	}
}

func BenchmarkCatalogChoice(b *testing.B) {
	for _, mode := range []string{"reload", "reuse"} {
		b.Run(mode, func(b *testing.B) {
			w, _ := profileWindowFixture(b)
			if _, err := w.source.DB.Exec(`WITH RECURSIVE seq(id) AS (
   SELECT 1000 UNION ALL SELECT id+1 FROM seq WHERE id<1998)
   INSERT INTO profiles(id,gid,name,type,outbound_json)
   SELECT id,1,'Row','shadowsocks',json_object('type','shadowsocks','tag','DE '||id,
   'server','10.2.0.1','server_port',id,'method','aes-128-gcm','password','test') FROM seq;
   UPDATE groups SET profiles_json=(SELECT json_group_array(id) FROM (SELECT id FROM profiles WHERE gid=1 ORDER BY id)) WHERE id=1`); err != nil {
				b.Fatal(err)
			}
			list, err := w.source.load(b.Context(), nil)
			if err != nil || len(list.rows) != 1002 {
				b.Fatal(err)
			}
			w.list = list
			w.idle()
			if lines, err := w.frames(profileProtocol); err != nil || len(lines) != 22 {
				b.Fatal("first list", err)
			}
			b.ReportAllocs()
			for b.Loop() {
				id := int64(1998)
				if w.list.view.Selection.Stored.Server == id {
					id = 11
				}
				target, ok := w.list.view.Servers.Find(id)
				if !ok {
					b.Fatal("target")
				}
				prior := w.list
				if mode == "reload" {
					// Exercise the full reconstruction branch with the same DB and
					// saved settings. Only suppress the previous in-memory choice.
					prior.view.Selection = routing.Resolved{}
				}
				next, err := w.source.load(b.Context(), &profileChange{current: &prior, target: target})
				if err != nil || next.view.Selection.Stored.Server != id {
					b.Fatal("choice", err)
				}
				w.list = next
				w.idle()
				if lines, err := w.frames(profileProtocol); err != nil || len(lines) != 1 {
					b.Fatal("frames", err)
				}
			}
		})
	}
}
