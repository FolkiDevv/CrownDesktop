package desktop

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ThroneCore/crown/desktop/catalog"
	"ThroneCore/crown/desktop/connection"
	_ "modernc.org/sqlite"
)

func profileWindowFixture(t testing.TB) (*profileWindow, *[]byte) {
	t.Helper()
	schema, err := os.ReadFile(filepath.Join("..", "..", "..", "experiments", "qt-296", "schema.sql"))
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	if _, err = db.Exec(string(schema) + `
 INSERT INTO settings VALUES ('inbound_socks_port','17321'),('current_route_id','1');
 INSERT INTO groups(id,name,url,profiles_json) VALUES(1,'My group','https://private.test/secret','[12,13,11]');
 INSERT INTO groups_order VALUES (1,0);
 INSERT INTO route_profiles(id) VALUES(1);
 INSERT INTO profiles(id,gid,name,type,outbound_json) VALUES
 (11,1,'A','shadowsocks','{"type":"shadowsocks","tag":"Same","server":"10.2.0.11","server_port":444,"method":"aes-128-gcm","password":"hidden-token"}'),
 (12,1,'B','shadowsocks','{"type":"shadowsocks","tag":"Same","server":"10.2.0.12","server_port":444,"method":"aes-128-gcm","password":"hidden-token"}'),
 (13,1,'C','shadowsocks','{"type":"shadowsocks","tag":"Disabled","server":"127.0.0.1","server_port":123}');
 `); err != nil {
		t.Fatal(err)
	}
	raw := []byte(`{"server_choice":"server:12","traffic_mode":"custom","connection_method":"proxy_only","future":{"preserve":"hidden-future"}}`)
	src := ProfileSource{DB: db, Settings: func(context.Context) ([]byte, error) { return bytes.Clone(raw), nil },
		Replace: func(_ context.Context, old, next []byte) error {
			if !bytes.Equal(raw, old) {
				return errors.New("concurrent change")
			}
			raw = bytes.Clone(next)
			return nil
		}}
	list, err := src.load(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	w := &profileWindow{list: list, source: src}
	w.idle()
	return w, &raw
}

func TestProfileWindowChoice(t *testing.T) {
	w, raw := profileWindowFixture(t)
	rows := w.state.Servers
	if w.state.Phase != "ready" || w.state.Group != "My group" || w.state.Port != 17321 || len(rows) != 3 || rows[0].Name != "Same" || rows[2].Name != "Same" || rows[0].ID == rows[2].ID || !rows[0].Selected || !rows[2].Selectable || rows[1].Selectable || rows[1].Availability == available {
		t.Fatal("wrong presentation", w.state)
	}
	before := bytes.Clone(*raw)
	for _, key := range []string{"aaaaaaaaaaaaaaaa", rows[1].ID, rows[0].ID} {
		selectAndWait(w, t.Context(), command{Action: "select", Server: key})
		if !bytes.Equal(*raw, before) {
			t.Fatal("invalid selection was saved")
		}
	}
	selectAndWait(w, t.Context(), command{Action: "select", Server: rows[2].ID})
	if w.state.Phase != "ready" || w.state.Servers[0].Selected || !w.state.Servers[2].Selected || w.list.view.Selection.Stored.Server != 11 {
		t.Fatal("switch failed", w.state)
	}
	reopened, err := w.source.load(t.Context(), nil)
	if err != nil || reopened.view.Selection.Stored.Server != 11 || !bytes.Contains(*raw, []byte("hidden-future")) {
		t.Fatal("restart", err)
	}
	for _, version := range []int{1, 2} {
		line, err := w.frame(version)
		if err != nil || len(line) >= jsonLimit || !json.Valid(line) {
			t.Fatal(err)
		}
		for _, fragment := range []string{"hidden", "10.2.0", "private.test", "server:11", reopened.view.Servers.Subscriptions[0].Key} {
			if bytes.Contains(line, []byte(fragment)) {
				t.Fatal("sensitive UI data")
			}
		}
		if bytes.Contains(line, []byte(`"servers":`)) != (version == 2) {
			t.Fatal("wrong protocol")
		}
	}
}

func TestProfileWindowSaveFailure(t *testing.T) {
	for _, failure := range []string{"disk", "changed", "mode", "read-only"} {
		t.Run(failure, func(t *testing.T) {
			w, raw := profileWindowFixture(t)
			switch failure {
			case "disk":
				w.source.Replace = func(context.Context, []byte, []byte) error { return errors.New("hidden-token") }
			case "changed":
				if _, err := w.source.DB.Exec(`UPDATE profiles SET outbound_json=json_set(outbound_json,'$.password','different') WHERE id=11`); err != nil {
					t.Fatal(err)
				}
			case "mode":
				*raw = bytes.ReplaceAll(*raw, []byte("proxy_only"), []byte("tun"))
			case "read-only":
				w.source.Replace = nil
			}
			before := bytes.Clone(*raw)
			selectAndWait(w, t.Context(), command{Action: "select", Server: w.state.Servers[2].ID})
			if !bytes.Equal(*raw, before) || w.list.view.Selection.Stored.Server != 12 || !w.state.Servers[0].Selected || strings.Contains(w.state.Error, "hidden") {
				t.Fatal("previous choice lost")
			}
			if failure != "read-only" && w.state.Phase != "failed" {
				t.Fatal("not refused")
			}
		})
	}
}

func TestProfileWindowProgress(t *testing.T) {
	w, raw := profileWindowFixture(t)
	before := bytes.Clone(*raw)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	w.state.Phase = "connecting"
	w.cancel = cancel
	w.handle(ctx, command{Action: "connect"})
	selectAndWait(w, ctx, command{Action: "select", Server: w.state.Servers[2].ID})
	if w.finished != nil || !bytes.Equal(*raw, before) {
		t.Fatal("second operation")
	}
	w.progress(profileSample{seconds: 4, rx: 22, tx: 32})
	w.handle(ctx, command{Action: "hide"})
	line, err := w.frame(2)
	if err != nil {
		t.Fatal(err)
	}
	var st snapshot
	if json.Unmarshal(line, &st) != nil || st.Visible || st.Phase != "connected" || st.Seconds != 4 || st.Rx != 22 || st.Tx != 32 || st.Servers[2].Selectable {
		t.Fatal("stale frame")
	}
	w.handle(ctx, command{Action: "disconnect"})
	w.progress(profileSample{seconds: 5})
	if ctx.Err() == nil || w.state.Phase != "stopping" {
		t.Fatal("late sample")
	}
	w.finish(context.Canceled)
	if w.state.Phase != "ready" || w.state.Rx != 0 || w.state.Tx != 0 || !w.state.Servers[2].Selectable {
		t.Fatal("stop")
	}
	for _, cause := range []error{ErrProfilePath, catalog.ErrChanged, connection.ErrPortBusy, errors.New("hidden-core-error")} {
		w.cancel = func() {}
		w.state.Phase = "connected"
		w.finish(cause)
		if w.state.Phase != "failed" || w.state.Error == "" || strings.Contains(w.state.Error, "hidden") {
			t.Fatal("failed connection presented unsafely")
		}
	}
}

func TestProfileWindowEntireList(t *testing.T) {
	w, _ := profileWindowFixture(t)
	if _, err := w.source.DB.Exec(`WITH RECURSIVE seq(id) AS (
 SELECT 1000 UNION ALL SELECT id+1 FROM seq WHERE id<1249)
 INSERT INTO profiles(id,gid,name,type,outbound_json)
 SELECT id,1,'Row','shadowsocks',json_object('type','shadowsocks','tag','DE '||id,
 'server','10.2.0.1','server_port',id,'method','aes-128-gcm','password','test') FROM seq;
 UPDATE groups SET profiles_json=(SELECT json_group_array(id) FROM profiles WHERE gid=1) WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	list, err := w.source.load(t.Context(), nil)
	if err != nil || len(list.rows) != 253 || !needsProfileStream(list.rows) {
		t.Fatal("unexpected list", err)
	}
	w.list = list
	w.idle()
	selectAndWait(w, t.Context(), command{Action: "select", Server: list.rows[252].ID})
	saved, err := w.source.load(t.Context(), nil)
	if err != nil || saved.view.Selection.Stored.Server != 1249 || !saved.rows[252].Selected {
		t.Fatal("last row not saved", err)
	}
}

func BenchmarkProfileWindowCounters(b *testing.B) {
	w, _ := profileWindowFixture(b)
	w.cancel = func() {}
	w.state.Phase = "connected"
	for len(w.state.Servers) < 48 {
		w.state.Servers = append(w.state.Servers, serverView{ID: "0123456789abcdef", Name: "Amsterdam", Availability: "available"})
	}
	b.ReportAllocs()
	for b.Loop() {
		w.state.Seconds++
		if _, err := w.frame(2); err != nil {
			b.Fatal(err)
		}
	}
}

func TestProfileFrameMatchesFullSnapshot(t *testing.T) {
	w, _ := profileWindowFixture(t)
	for round := 0; round < 12; round++ {
		id := w.state.Servers[0].ID
		if w.state.Servers[0].Selected {
			id = w.state.Servers[2].ID
		}
		selectAndWait(w, t.Context(), command{Action: "select", Server: id})
		if w.state.Phase != "ready" {
			t.Fatal("choose")
		}
		w.state.Servers[1].Name = "Русский <&>\\\"\u2028"
		for i := 0; i < 20; i++ {
			if i == 3 {
				w.cancel = func() {}
				w.state.Phase = "connecting"
			}
			if i == 4 {
				w.state.Phase = "connected"
			}
			if i == 14 {
				w.state.Phase = "stopping"
			}
			if i == 15 {
				w.finish(context.Canceled)
			}
			w.state.Visible = i%2 == 0
			w.state.Error = "Текст <&>\n\"servers\""
			w.state.Seconds = uint64(i)
			w.state.Tx = ^uint64(i)
			w.state.Rx = uint64(i * i)
			for _, version := range []int{2, 1, 2} {
				got, err := w.frame(version)
				if err != nil {
					t.Fatal(err)
				}
				want := w.state
				if w.cancel != nil {
					want.Servers = append([]serverView{}, want.Servers...)
					for j := range want.Servers {
						want.Servers[j].Selectable = false
					}
				}
				reference, err := profileFrame(want, version)
				if err != nil || !bytes.Equal(got, reference) {
					t.Fatalf("frame drift at round %d event %d protocol %d", round, i, version)
				}
			}
		}
	}
}

func TestProfileGreetingLimit(t *testing.T) {
	for _, os := range []string{"windows", "linux", "darwin"} {
		for _, greeted := range []bool{false, true} {
			limit := profileGreetingLimit(os, greeted)
			want := 10 * time.Second
			if os == "windows" && !greeted {
				want = 20 * time.Second
			}
			if limit != want {
				t.Fatalf("%s greeted %t greeting deadline %v", os, greeted, limit)
			}
		}
	}
}

func TestProfileManualRecovery(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	for _, action := range []string{"SHOW", "QUIT"} {
		w := new(profileWindow)
		w.state.Phase = "connected"
		updates := make(chan profileSample)
		w.updates = updates
		actions := make(chan activation)
		result := make(chan bool, 1)
		go func() { result <- w.serve(ctx, nil, actions, nil, 3) }()
		send := func(action string) {
			t.Helper()
			a := activation{action: action, ack: make(chan struct{})}
			select {
			case actions <- a:
			case <-result:
				t.Fatal("automatic restart after budget exhausted")
			case <-ctx.Done():
				t.Fatal("unresponsive owner")
			}
			select {
			case <-a.ack:
			case <-ctx.Done():
				t.Fatal("no acknowledgement")
			}
		}
		send("TRAY")
		select {
		case updates <- profileSample{seconds: 21, rx: 512, tx: 13}:
		case <-ctx.Done():
			t.Fatal("traffic update blocked")
		}
		send(action)
		select {
		case launch := <-result:
			if launch != (action == "SHOW") || w.state.Rx != 512 || w.state.Phase != "connected" || launch && !w.state.Visible {
				t.Fatal("recovery", action, launch)
			}
		case <-ctx.Done():
			t.Fatal("manual action timed out")
		}
	}
}

func selectAndWait(w *profileWindow, ctx context.Context, cmd command) {
	w.handle(ctx, cmd)
	if w.choiceDone != nil {
		w.finishChoice(<-w.choiceDone)
	}
}

func TestProfileSelectionInFlight(t *testing.T) {
	for _, stop := range []bool{false, true} {
		w, raw := profileWindowFixture(t)
		before := bytes.Clone(*raw)
		entered, release := make(chan struct{}), make(chan struct{})
		replace := w.source.Replace
		w.source.Replace = func(ctx context.Context, old, next []byte) error {
			close(entered)
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-release:
				return replace(ctx, old, next)
			}
		}
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		w.handle(ctx, command{Action: "select", Server: w.list.rows[2].ID})
		select {
		case <-entered:
		case <-ctx.Done():
			t.Fatal("did not reach save")
		}
		inFlight := w.choiceDone
		w.handle(ctx, command{Action: "select", Server: w.list.rows[2].ID})
		w.handle(ctx, command{Action: "connect"})
		w.handle(ctx, command{Action: "hide"})
		if w.choiceDone != inFlight || w.cancel != nil || w.state.Visible || w.list.view.Selection.Stored.Server != 12 {
			t.Fatal("uncommitted choice became active or overlapping operation started")
		}
		if stop {
			w.stopChoice()
			if !bytes.Equal(*raw, before) || w.list.view.Selection.Stored.Server != 12 {
				t.Fatal("cancelled choice installed")
			}
		} else {
			close(release)
			w.finishChoice(<-w.choiceDone)
			if bytes.Equal(*raw, before) || w.list.view.Selection.Stored.Server != 11 || w.state.Visible {
				t.Fatal("choice or visibility lost")
			}
		}
		if w.choiceDone != nil || w.cancelChoice != nil {
			t.Fatal("worker retained")
		}
	}
}
