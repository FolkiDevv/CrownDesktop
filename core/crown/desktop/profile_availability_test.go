package desktop

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"ThroneCore/crown/desktop/routing"
	"ThroneCore/crown/subscription"
)

func TestProfileAvailabilityCategories(t *testing.T) {
	for _, tc := range []struct{ reason, want string }{
		{subscription.ReasonMalformed, "invalid"},
		{subscription.ReasonBadLink, "invalid"},
		{subscription.ReasonPlaceholder, "unreachable"},
		{subscription.ReasonUnroutable, "unreachable"},
		{subscription.ReasonProtocol, "unsupported"},
		{subscription.ReasonOption, "unsupported"},
		{subscription.ReasonStale, "unsupported"},
		{"future-reason", "unsupported"},
		{"", "unsupported"},
	} {
		if unavailableReason(tc.reason) != tc.want {
			t.Errorf("unexpected unavailable category for %q", tc.reason)
		}
	}
}

func TestProfileAvailabilityMixed(t *testing.T) {
	const bad = "vless://not-a-uuid@bad.example.test:443#Bad"
	const revised = "vless://01234567-89ab-4cde-8f01-23456789abcd@192.0.2.2:443#Bad"
	const body = "socks://west.example.test:1081#West\n" +
		"socks://192.0.2.1:1081#Doc\n" + bad + "\n" +
		"ssh://hidden@third.example.test:22#Other\n" +
		"socks://0.0.0.0:1#Expired"
	const title = "Profile-Title: Alpine\r\n"
	dir := sqliteFixtureDir(t, "copy")
	w := clientFixture(t, dir)
	first := intervalReply(&w.source.library.options.Fetcher, 200, title, body)
	importText(t, w, parameterURL)

	reopen := func() {
		t.Helper()
		w.closeClient()
		w.runner, w.telemetry = nil, nil
		if err := w.source.DB.Close(); err != nil {
			t.Fatal(err)
		}
		w = clientFixture(t, dir)
	}
	var ids []string
	check := func(changed bool) {
		t.Helper()
		want := []string{"auto", available, "unreachable", "invalid", "unsupported", "unreachable"}
		names := []string{"Auto", "West", "Doc", "Bad", "Other", "Expired"}
		reasons := []string{"", subscription.ReasonUnroutable, subscription.ReasonMalformed, subscription.ReasonProtocol, subscription.ReasonPlaceholder}
		raw := strings.Split(body, "\n")
		if changed {
			raw[2] = revised
			reasons[2] = subscription.ReasonUnroutable
			want[3] = "unreachable"
		}
		g := ownerState(t, w).Groups[0]
		if g.Name != "Alpine" || len(g.Records) != len(raw) || len(w.list.ids) != 1 || len(w.list.choices) != 1 || len(w.list.view.Servers.Unavailable) != 4 ||
			w.list.view.Selection.Stored != routing.ServerChoice(g.Records[0].ID) || w.list.label != "West" || w.list.port == 0 {
			t.Fatal("mixed subscription changed the usable selection")
		}
		// A reason-only change must send a new list, not a reference to the old rows.
		lines := mustParameterFrames(t, w)
		var rows, commit profilePacket
		if len(lines) != 2 || json.Unmarshal([]byte(lines[0]), &rows) != nil || json.Unmarshal([]byte(lines[1]), &commit) != nil ||
			rows.Version != profileProtocol || rows.Offset == nil || *rows.Offset != 0 || rows.State != nil ||
			rows.Count != len(want) || len(rows.Rows) != len(want) || rows.List != rows.Revision ||
			commit.Revision != rows.Revision || commit.List != rows.List || commit.Count != rows.Count ||
			commit.State == nil || commit.State.Version != protocolVersion || commit.State.Phase != "ready" || commit.Pages == nil ||
			commit.Pages.Subscriptions != 1 || commit.Pages.Countries != 0 || commit.Pages.Own != 0 {
			t.Fatal("missing full catalog or invalid mixed commit")
		}
		for _, line := range lines {
			for _, private := range []string{
				parameterURL, "?test=private", "socks://", "vless://", "ssh://", "192.0.2.", "0.0.0.0", "example.test",
				"not-a-uuid", "01234567-89ab", "hidden@", "user:uuid", subscription.ReasonProtocol, subscription.ReasonMalformed, subscription.ReasonUnroutable,
			} {
				if strings.Contains(line, private) {
					t.Fatal("raw subscription data in renderer packet")
				}
			}
		}
		current := make([]string, len(want))
		for i, r := range rows.Rows {
			if r.Name != names[i] || r.Availability != want[i] || r.Selected != (i == 1) || r.Selectable != (i == 0) || r.ID == "" {
				t.Fatalf("unexpected display or permissions at row %d", i)
			}
			current[i] = r.ID
			if i == 0 {
				if r.ID != commit.Pages.Auto || w.list.choices[r.ID] != routing.AutoChoice() {
					t.Fatal("missing Auto choice")
				}
				continue
			}
			record := g.Records[i-1]
			if record.Raw != raw[i-1] || record.Reason != reasons[i-1] || r.ID != personalHandle(record.ID) {
				t.Fatalf("row %d does not match the stored entry", i)
			}
			if i > 1 {
				w.handle(t.Context(), command{Action: "select", Server: r.ID})
				if w.choiceDone != nil || w.cancel != nil || w.list.ids[r.ID] != 0 {
					t.Fatal("unavailable row became actionable")
				}
			}
		}
		if ids == nil {
			ids = current
		} else if !slices.Equal(ids, current) {
			t.Fatal("record handles changed across reopen or refresh")
		}
	}
	check(false)
	reopen()
	check(false)
	next := intervalReply(&w.source.library.options.Fetcher, 200, title, strings.Replace(body, bad, revised, 1))
	eligibilityManual(t, w)
	importWait(t, w)
	check(true)
	reopen()
	check(true)
	if first.Load() != 1 || next.Load() != 1 {
		t.Fatal("unexpected subscription fetch count")
	}
}

// The detached reader has only Qt tables and must use the native outbound.
func TestProfileAvailabilityDetached(t *testing.T) {
	w, _ := profileWindowFixture(t)
	for _, tc := range []struct{ raw, want string }{
		{`{"type":"shadowsocks","tag":"Disabled","server":"192.0.2.1","server_port":444,"method":"aes-128-gcm","password":"hidden-token"}`, "unreachable"},
		{`{"type":"shadowsocks","tag":"Disabled","server":"10.2.0.13","server_port":444,"method":"aes-128-gcm","password":""}`, "invalid"},
		{`{"type":"unavailable","tag":"Disabled"}`, "unsupported"},
	} {
		if !changedOne(w.source.DB.Exec("UPDATE profiles SET outbound_json=? WHERE id=13", tc.raw)) {
			t.Fatal("detached fixture")
		}
		list, err := w.source.load(t.Context(), nil)
		if err != nil || len(list.rows) != 3 || len(list.ids) != 2 || len(list.choices) != 0 ||
			!list.rows[0].Selected || list.rows[0].Availability != available || !list.rows[2].Selectable ||
			list.rows[1].Name != "Disabled" || list.rows[1].Availability != tc.want || list.rows[1].Selectable || list.rows[1].Selected {
			t.Fatalf("detached %s row changed selection or category", tc.want)
		}
	}
}

func TestProfileAvailabilityDamaged(t *testing.T) {
	const body = "socks://west.example.test:1081#West\nvless://not-a-uuid@bad.example.test:443#Bad"
	for _, damage := range []string{"record ID", "duplicate ID", "group ID", "record name", "profile name", "projection", "unknown reason"} {
		t.Run(damage, func(t *testing.T) {
			w := clientFixture(t, sqliteFixtureDir(t, "copy"))
			calls := intervalReply(&w.source.library.options.Fetcher, 200, "Profile-Title: Alpine\r\n", body)
			importText(t, w, parameterURL)
			state := ownerState(t, w)
			g := &state.Groups[0]
			if len(g.Records) != 2 || g.Records[1].Reason != subscription.ReasonMalformed || len(w.list.rows) != 3 || w.list.rows[2].Availability != "invalid" {
				t.Fatal("missing initial reason")
			}
			r := &g.Records[1]
			id := r.ID
			choice := w.list.view.Selection.Stored
			// Each case breaks just one part of the match. Keep the underlying
			// unavailable outbound inert even when it carries an unexpected field.
			switch damage {
			case "record ID":
				r.ID = state.NextID
				state.NextID++
			case "duplicate ID":
				g.Records = append(g.Records, *r)
			case "group ID":
				g.ID = state.NextID
				state.NextID++
			case "record name":
				r.Name = "private-canary"
			case "profile name":
				if !changedOne(w.source.DB.Exec("UPDATE profiles SET name=? WHERE id=?", "private-canary", id)) {
					t.Fatal("alter profile name")
				}
			case "projection":
				if !changedOne(w.source.DB.Exec("UPDATE profiles SET outbound_json=json_set(outbound_json,'$.extra','private-canary') WHERE id=?", id)) {
					t.Fatal("alter projection")
				}
			case "unknown reason":
				r.Reason = "private-canary"
			}
			if damage != "profile name" && damage != "projection" {
				raw, err := json.Marshal(state)
				if err != nil || !changedOne(w.source.DB.Exec("UPDATE crown_records SET records=? WHERE id=1", raw)) {
					t.Fatal("alter evidence")
				}
			}
			list, err := w.source.load(t.Context(), nil)
			if err != nil {
				t.Fatal("failed to reload display")
			}
			w.list = list
			w.idle()
			lines := mustParameterFrames(t, w)
			var packet profilePacket
			if len(lines) != 2 || json.Unmarshal([]byte(lines[0]), &packet) != nil || len(packet.Rows) != 3 ||
				packet.Rows[0].Availability != "auto" || !packet.Rows[0].Selectable ||
				packet.Rows[1].Availability != available || packet.Rows[1].Name != "West" || !packet.Rows[1].Selected ||
				packet.Rows[2] != (serverView{ID: personalHandle(id), Name: "Bad", Availability: "unsupported"}) {
				t.Fatal("unbound reason exposed or usable rows changed")
			}
			for _, line := range lines {
				for _, private := range []string{"private-canary", subscription.ReasonMalformed, "user:uuid", "not-a-uuid", "example.test", "?test=private", "vless://", "socks://"} {
					if strings.Contains(line, private) {
						t.Fatal("private evidence in renderer packet")
					}
				}
			}
			key := packet.Rows[2].ID
			w.handle(t.Context(), command{Action: "select", Server: key})
			if w.choiceDone != nil || w.cancel != nil || w.list.view.Selection.Stored != choice || len(w.list.choices) != 1 || len(w.list.ids) != 1 || w.list.ids[key] != 0 || calls.Load() != 1 {
				t.Fatal("unavailable row gained selection privileges or caused a fetch")
			}
		})
	}
}
