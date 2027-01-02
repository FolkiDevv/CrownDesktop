package desktop

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"ThroneCore/crown/desktop/routing"
	"ThroneCore/crown/subscription"
	"ThroneCore/crown/telemetry/remote"
)

// Exercise the real private projection without a fetch, renderer or connection.
func remoteSelectionFixture(t *testing.T, other string) (ProfileSource, profileList) {
	t.Helper()
	ctx := t.Context()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(freshSchema); err != nil {
		t.Fatal(err)
	}
	src, err := NewLibrarySource(ctx, db, []byte(freshPreferences), freshOptions(true))
	if err != nil {
		t.Fatal(err)
	}
	src.systemDir = t.TempDir()
	record := func(id int64, tag string) subscription.Record {
		data, err := json.Marshal(map[string]any{
			"type": "shadowsocks", "tag": tag, "server": "test.example.test",
			"server_port": 8000 + id, "method": "aes-128-gcm", "password": "fixture",
		})
		if err != nil {
			t.Fatal(err)
		}
		return subscription.Record{ID: id, Entry: subscription.Entry{Scheme: "sing-box", Name: tag, Raw: string(data)}}
	}
	state := subscription.State{Version: subscription.StateVersion, NextID: 8, Groups: []subscription.Group{
		{ID: 1, URL: standSubscription, Host: "127.0.0.1", Name: "Test", Records: []subscription.Record{
			record(2, "DE"), record(3, other), {ID: 4, Entry: subscription.Entry{Name: "Unavailable", Reason: subscription.ReasonFormat}},
		}},
		{ID: 5, Name: "Personal", Own: true, Records: []subscription.Record{record(6, "DE"), record(7, "Personal")}},
	}}
	data, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for i := range state.Groups {
		if _, err := projectSubscription(ctx, tx, nil, &state.Groups[i]); err != nil {
			t.Fatal(err)
		}
	}
	if !changedOne(tx.Exec("UPDATE crown_records SET records=? WHERE id=1", data)) || tx.Commit() != nil {
		t.Fatal("fixture not committed")
	}
	list, err := src.load(ctx, nil)
	if err != nil || list.port == 0 {
		t.Fatal("fixture unavailable")
	}
	return src, list
}

func TestRemoteSelectionExact(t *testing.T) {
	long := strings.Repeat("Б", maxNameSize) + " №2"
	src, list := remoteSelectionFixture(t, long)
	if displayName(long) == long {
		t.Fatal("expected a shortened display name")
	}
	for _, step := range []struct {
		server remote.Server
		want   routing.Choice
		write  bool
	}{
		{remote.Server{Auto: true}, routing.AutoChoice(), false},
		{remote.Server{Name: long}, routing.ServerChoice(3), true},
		{remote.Server{Name: long}, routing.ServerChoice(3), false},
		{remote.Server{Name: "DE"}, routing.ServerChoice(2), true},
		{remote.Server{Auto: true}, routing.AutoChoice(), true},
	} {
		tx, err := src.DB.BeginTx(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		change, write, err := list.remoteSelection(t.Context(), tx, 1, &step.server)
		if tx.Rollback() != nil || err != nil || step.write != write {
			t.Fatalf("unexpected selection result: %v %t", err, write)
		}
		if write {
			change.current = &list
			next, err := src.load(t.Context(), &change)
			if err != nil || next.generation != list.generation+1 {
				t.Fatal("normal owner did not save the selected target")
			}
			list = next
		} else if change != (profileChange{}) {
			t.Fatal("unchanged target produced a write")
		}
		if list.view.Selection.Stored != step.want || list.view.Selection.Effective != step.want {
			t.Fatal("incorrect selection")
		}
	}
}

func TestRemoteSelectionRefusals(t *testing.T) {
	long := strings.Repeat("Б", maxNameSize) + " №2"
	src, list := remoteSelectionFixture(t, long)
	name := &remote.Server{Name: "DE"}
	auto := &remote.Server{Auto: true}
	for _, tc := range []struct {
		label  string
		group  int64
		target *remote.Server
		edit   string
	}{
		{"nil", 1, nil, ""},
		{"empty", 1, &remote.Server{}, ""},
		{"mixed", 1, &remote.Server{Name: "DE", Auto: true}, ""},
		{"case", 1, &remote.Server{Name: "de"}, ""},
		{"trimmed", 1, &remote.Server{Name: " DE"}, ""},
		{"invalid encoding", 1, &remote.Server{Name: "\xff"}, ""},
		{"short", 1, &remote.Server{Name: displayName(long)}, ""},
		{"unavailable", 1, &remote.Server{Name: "Unavailable"}, ""},
		{"wrong source", 1, &remote.Server{Name: "Personal"}, ""},
		{"personal", 5, name, ""},
		{"no group", 0, auto, ""},
		{"missing group", 12, auto, ""},
		{"archived", 1, auto, "UPDATE groups SET archive=1 WHERE id=1"},
		{"substitution", 1, name, "UPDATE groups SET url=url||'?changed' WHERE id=1"},
		{"stale order", 1, name, "UPDATE groups SET profiles_json='[3,2,4]' WHERE id=1"},
		{"other exact name", 1, name, "UPDATE profiles SET name='de' WHERE id=2"},
		{"ambiguous SQL", 1, name, "UPDATE profiles SET name='DE' WHERE id=4"},
		{"changed plan", 1, name, "UPDATE profiles SET outbound_json=json_set(outbound_json,'$.server_port',9001) WHERE id=2"},
		{"stale auto", 1, auto, "UPDATE profiles SET outbound_json='{}' WHERE id=2"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			tx, err := src.DB.Begin()
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			if tc.edit != "" {
				if _, err := tx.Exec(tc.edit); err != nil {
					t.Fatal(err)
				}
			}
			if change, write, err := list.remoteSelection(t.Context(), tx, tc.group, tc.target); err == nil || write || change != (profileChange{}) {
				t.Fatal("unsafe change accepted")
			}
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, write, err := list.remoteSelection(ctx, nil, 1, auto); !errors.Is(err, context.Canceled) || write {
		t.Fatal("ignored cancellation")
	}
}

func TestRemoteSelectionDuplicate(t *testing.T) {
	for _, name := range []string{"DE", "Unavailable"} {
		src, list := remoteSelectionFixture(t, name)
		tx, err := src.DB.Begin()
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if _, write, err := list.remoteSelection(t.Context(), tx, 1, &remote.Server{Name: name}); err == nil || write {
			t.Fatal("ambiguous target accepted")
		}
	}
}

func TestRemoteSelectionStand(t *testing.T) {
	w := repairFixture(t, telemetryOwnerDir(t))
	localSubscriptionFixture(t, w)
	if _, err := w.source.DB.Exec("UPDATE crown_records SET records=CAST(json_set(records,'$.groups[0].url',?) AS BLOB)", standSubscription); err != nil {
		t.Fatal(err)
	}
	if _, err := w.source.DB.Exec("UPDATE groups SET url=?", standSubscription); err != nil {
		t.Fatal(err)
	}
	tx, err := w.source.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	s := w.list.view.Servers.Subscriptions[0]
	var exact string
	if tx.QueryRow("SELECT name FROM profiles WHERE gid=? AND id=?", s.Group, s.ID).Scan(&exact) != nil || exact != "DE" {
		t.Fatal("synthetic name changed")
	}
	if _, write, err := w.list.remoteSelection(t.Context(), tx, s.Group, &remote.Server{Name: exact}); err != nil || write {
		t.Fatal("stand selection should be unchanged")
	}
	if change, write, err := w.list.remoteSelection(t.Context(), tx, s.Group, &remote.Server{Auto: true}); err != nil || !write ||
		change.choice == nil || *change.choice != routing.AutoChoice() {
		t.Fatal("stand auto unavailable")
	}
}
