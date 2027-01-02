package desktop

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"ThroneCore/crown/desktop/routing"
	"ThroneCore/crown/subscription"
)

func TestClientDeviceLimitRefresh(t *testing.T) {
	const west = "socks://west.example.test:1081#West"
	const east = "socks://east.example.test:1082#East"
	const title = "Profile-Title: Alpine\r\n"
	for _, tc := range []struct {
		name          string
		status        int
		headers, body string
		failure       subscription.FailureKind
	}{
		{"numeric header", 200, "X-Hwid-Limit: 1\r\n", west, ""},
		{"forbidden body", 403, "", "Device limit reached\nprovider-private-301", subscription.FailStatus},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := sqliteFixtureDir(t, "copy")
			w := clientFixture(t, dir)
			initial := intervalReply(&w.source.library.options.Fetcher, 200, title, west+"\n"+east)
			importText(t, w, parameterURL)
			// Select the very server the plausible but incomplete 200 would remove.
			managedPick(t, w, available, "East")
			w.scheduleRefresh(t.Context())
			before := ownerState(t, w)
			old := before.Groups[0]
			saved := w.list.view.Selection
			rows := slices.Clone(w.list.rows)
			if initial.Load() != 1 || len(old.Records) != 2 || old.Records[1].Raw != east ||
				saved.Stored != routing.ServerChoice(old.Records[1].ID) || saved.Effective != saved.Stored || saved.Lost != "" {
				t.Fatal("missing initial selection")
			}
			refresh := func(status int, headers, body, notice string) {
				t.Helper()
				generation := w.list.generation
				calls := intervalReply(&w.source.library.options.Fetcher, status, headers, body)
				eligibilityManual(t, w)
				r := eligibilityResult(t, w)
				w.finishImport(t.Context(), r)
				if r.err != nil || r.notice != notice || calls.Load() != 1 || w.list.generation != generation+1 {
					t.Fatal("unexpected refresh result")
				}
			}
			check := func(recovered bool) {
				t.Helper()
				state := ownerState(t, w)
				g := state.Groups[0]
				if state.NextID != before.NextID || g.ID != old.ID || g.URL != old.URL || w.list.view.Selection != saved || w.list.label != "East" || w.list.port == 0 || w.cancel != nil {
					t.Fatal("refresh changed subscription identity or selection")
				}
				sourceNotice, planNotice := "limit", "limit"
				if recovered {
					sourceNotice, planNotice = "updated", ""
					if g.Info.DeviceLimit || g.Notice != "" || g.Failure != "" || !g.TriedAt.IsZero() || w.problem != nil || w.state.Phase != "ready" ||
						len(g.Records) != 2 || g.Records[0].ID != old.Records[1].ID || g.Records[1].ID != old.Records[0].ID {
						t.Fatal("successful retry did not replace the list and clear the limit")
					}
				} else if !g.Info.DeviceLimit || g.Notice != subscription.NoticeDeviceLimit || g.Failure != tc.failure || g.TriedAt.IsZero() || !g.UpdatedAt.Equal(old.UpdatedAt) ||
					!reflect.DeepEqual(g.Records, old.Records) || !slices.Equal(w.list.rows, rows) {
					t.Fatal("device limit changed the working list or lost its status")
				}
				lines := mustParameterFrames(t, w)
				for _, line := range lines {
					for _, private := range []string{"Device limit reached", "provider-private-301", "?test=private", "socks://", "example.test", "X-Hwid"} {
						if strings.Contains(line, private) {
							t.Fatal("provider data reached renderer")
						}
					}
				}
				var list, packet profilePacket
				if len(lines) != 2 || json.Unmarshal([]byte(lines[0]), &list) != nil || !slices.Equal(list.Rows, w.list.rows) {
					t.Fatal("renderer lost server IDs, order or selection")
				}
				if json.Unmarshal([]byte(lines[1]), &packet) != nil || packet.List != list.List || packet.Source == nil ||
					packet.Source.Notice != sourceNotice || packet.Source.Records != 2 || packet.Source.Action != "refresh" ||
					packet.Pages == nil || packet.Pages.Plan == nil || packet.Pages.Plan.Notice != planNotice {
					t.Fatal("incorrect source or Home status")
				}
			}
			refresh(tc.status, tc.headers, tc.body, subscription.NoticeDeviceLimit)
			check(false)
			w.closeClient()
			w.runner, w.telemetry = nil, nil
			if err := w.source.DB.Close(); err != nil {
				t.Fatal(err)
			}
			w = clientFixture(t, dir)
			w.browse(t.Context(), "sources", 0)
			check(false)
			refresh(200, title, east+"\n"+west, "")
			check(true)
		})
	}
}
