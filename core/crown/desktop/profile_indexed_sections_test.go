package desktop

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"ThroneCore/crown/desktop/paritypages"
)

func TestIndexedSubscriptionFrames(t *testing.T) {
	for _, n := range []int{1002, 1022, 2002, 2046} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			w := refusalFixture(t, sqliteFixtureDir(t, "copy"))
			var b strings.Builder
			for i := n; i > 0; i-- {
				fmt.Fprintf(&b, "socks://node-%d.example.test:1200#%s-%04d\n", i, []string{"DE", "NL"}[i%2], i)
			}
			request := refusalReply(t, w, 200, responseNoticeHeaders, b.String())
			importText(t, w, parameterURL)
			request()
			var rows []serverView
			var list uint64
			for step := range 3 {
				if step == 1 {
					managedPick(t, w, available, "DE-0002")
				}
				lines, err := w.frames(profileProtocol)
				if err != nil || len(lines) == 0 || (step == 0) != (len(lines) > 1) {
					t.Fatal("wrong transfer mode")
				}
				var header profilePacket
				for j, line := range lines {
					var packet profilePacket
					if len(line)+1 > jsonLimit || strings.Contains(line, "example.test") || strings.Contains(line, "private-response-301") ||
						json.Unmarshal([]byte(line), &packet) != nil || packet.Version != profileProtocol || packet.Count != n+3 {
						t.Fatal("invalid catalog envelope")
					}
					if j == len(lines)-1 {
						header = packet
						break
					}
					if packet.Offset == nil || *packet.Offset != len(rows) || packet.Pages != nil {
						t.Fatal("bad row part")
					}
					rows = append(rows, packet.Rows...)
				}
				if step == 0 {
					list = header.List
				}
				p := header.Pages
				if list == 0 || header.List != list || len(rows) != n+3 || p == nil || p.Auto != rows[0].ID || len(p.Sections) != 0 {
					t.Fatal("wrong catalog or Auto")
				}
				if step == 1 && (header.Flags == nil || header.Flags.Selected != n+2 || rows[header.Flags.Selected-1].Name != "DE-0002") {
					t.Fatal("manual selection lost its flat handle")
				}
				if n+3 > paritypages.MaxRows {
					if len(p.IndexedSections) != 0 {
						t.Fatal("oversized model must stay flat")
					}
					continue
				}
				if len(p.IndexedSections) != 1 || p.IndexedSections[0].Plan == nil || len(p.IndexedSections[0].Countries) != 2 {
					t.Fatal("incomplete subscription")
				}
				seen := map[int]bool{}
				for _, country := range p.IndexedSections[0].Countries {
					selector := 1
					if country.Code == "NL" {
						selector = 2
					}
					if country.Selector != rows[selector].ID || len(country.Members) != n/2 {
						t.Fatal("selector changed")
					}
					for j, i := range country.Members {
						want := fmt.Sprintf("%s-%04d", country.Code, 2*j+3-selector)
						if i < 3 || i >= len(rows) || seen[i] || rows[i].Name != want || w.list.ids[rows[i].ID] == 0 {
							t.Fatal("incorrect natural order or row reference")
						}
						seen[i] = true
					}
				}
			}
			if n == 1002 {
				checkIndexedReuse(t, w)
			}
		})
	}
}

// The membership alone fits. Only the complete commit including the
// transient confirmation needs the smaller representation.
func TestIndexedCommitBudget(t *testing.T) {
	w := refusalFixture(t, sqliteFixtureDir(t, "copy"))
	var b strings.Builder
	for i := range 64 {
		fmt.Fprintf(&b, "socks://nl-%d.example.test:1200#NL-%d\n", i, i)
	}
	request := refusalReply(t, w, 200, responseNoticeHeaders, b.String())
	importText(t, w, parameterURL)
	request()
	lines, err := w.frames(profileProtocol)
	if err != nil || len(lines) < 2 {
		t.Fatal("missing full transfer")
	}
	header := lines[len(lines)-1]
	if !strings.Contains(header, `"sections":`) || strings.Contains(header, `"indexed_sections":`) {
		t.Fatal("compact encoding used without pressure")
	}
	lines, err = w.frames(profileProtocol)
	if err != nil || len(lines) != 1 {
		t.Fatal("missing incremental commit")
	}
	w.state.Pending = strings.Repeat("x", jsonLimit-len(lines[0]))
	lines, err = w.streamFrames(profileProtocol)
	if err != nil || len(lines) != 1 || len(lines[0])+1 > jsonLimit {
		t.Fatal("unbounded incremental commit")
	}
	var packet profilePacket
	if json.Unmarshal([]byte(lines[0]), &packet) != nil || packet.Pages == nil || packet.State == nil ||
		packet.State.Pending != w.state.Pending || packet.Pages.Cards == nil || len(packet.Pages.Sections) != 0 ||
		len(packet.Pages.IndexedSections) != 1 || packet.Pages.IndexedSections[0].Plan == nil ||
		len(packet.Pages.IndexedSections[0].Countries) != 1 || len(packet.Pages.IndexedSections[0].Countries[0].Members) != 64 {
		t.Fatal("a full header displaced the card, plan or prompt")
	}
}

func checkIndexedReuse(t *testing.T, w *profileWindow) {
	t.Helper()
	view := func() profilePacket {
		var p profilePacket
		w.clientViews(&p)
		return p
	}
	first := view()
	saved := w.layout
	if saved == nil || len(saved.indexed) != 1 || saved.indexed[0].Plan != nil || len(first.Pages.IndexedSections) != 1 {
		t.Fatal("missing clean indexed layout")
	}
	w.totals.downloaded, w.totals.uploaded = 81, 23
	w.browser.items[0].used = 42
	next := view()
	if w.layout != saved || next.Home.Downloaded != 81 || next.Home.Uploaded != 23 ||
		next.Pages.Plan == nil || next.Pages.Plan.Used == nil || *next.Pages.Plan.Used != 42 ||
		len(next.Pages.IndexedSections) != 1 {
		t.Fatal("counter update rebuilt membership or reused old values")
	}
	plan, ok := next.Pages.IndexedSections[0].Plan.(*planView)
	if !ok || plan == nil || plan.Used == nil || *plan.Used != 42 {
		t.Fatal("stale section plan")
	}
	id := w.browser.items[0].group
	w.browser.disabled[id] = true
	hidden := view()
	delete(w.browser.disabled, id)
	old, ok := first.Pages.IndexedSections[0].Plan.(*planView)
	if hidden.Pages.Plan != nil || len(hidden.Pages.IndexedSections) != 1 || hidden.Pages.IndexedSections[0].Plan != nil ||
		!ok || old == nil || old.Used == nil || *old.Used != 11 || saved.indexed[0].Plan != nil {
		t.Fatal("plan leaked between projections")
	}

	oldName := w.list.groups[id]
	w.list.groups[id] = "New label"
	renamed := view().Pages
	if len(renamed.IndexedSections) != 1 || renamed.IndexedSections[0].Name != "New label" || w.layout == saved {
		t.Fatal("stale subscription name")
	}
	w.list.groups[id] = oldName

	rows := w.state.Servers
	w.state.Servers = append([]serverView(nil), rows...)
	w.state.Servers[3], w.state.Servers[4] = rows[4], rows[3]
	bad := view().Pages
	if len(bad.Sections)+len(bad.IndexedSections) != 0 {
		t.Fatal("published offsets for reordered rows")
	}
	w.state.Servers = rows
	restored := view().Pages
	if len(restored.IndexedSections) != 1 || restored.IndexedSections[0].Plan == nil ||
		len(restored.IndexedSections[0].Countries) != 2 || restored.Auto != rows[0].ID {
		t.Fatal("grouping did not recover")
	}
}

func TestSectionReuseRefresh(t *testing.T) {
	w := refusalFixture(t, sqliteFixtureDir(t, "copy"))
	request := refusalReply(t, w, 200, responseNoticeHeaders,
		"socks://a.example.test:1200#DE-Old\nsocks://b.example.test:1200#NL-Keep")
	importText(t, w, parameterURL)
	request()
	view := func() *pagesView {
		t.Helper()
		var p profilePacket
		w.clientViews(&p)
		if p.Pages == nil || len(p.Pages.Sections) != 1 || p.Pages.Plan == nil || p.Pages.Plan.Used == nil {
			t.Fatal("missing membership or plan")
		}
		return p.Pages
	}
	initial := view()
	layout := w.layout
	if layout == nil || view().Sections[0].Name != "Alpine" || w.layout != layout ||
		len(layout.sections) != 1 || layout.sections[0].Plan != nil {
		t.Fatal("ordinary membership not reused independently of plans")
	}
	managedPick(t, w, available, "NL-Keep")
	w.scheduleRefresh(t.Context())
	selected := view()
	rows := w.state.Servers
	if len(rows) != 5 || !rows[4].Selected || rows[4].Name != "NL-Keep" || w.layout == layout ||
		selected.Plan.Card != initial.Plan.Card {
		t.Fatal("selection did not advance to the new generation")
	}
	layout = w.layout
	request = refusalReply(t, w, 200, strings.Replace(responseNoticeHeaders, "download=7", "download=9", 1),
		"socks://b.example.test:1200#NL-Renamed\nsocks://c.example.test:1200#DE-New")
	eligibilityManual(t, w)
	importWait(t, w)
	request()
	refreshed := view()
	now := w.state.Servers
	countries := refreshed.Sections[0].Countries
	if w.layout == layout || len(now) != 5 || now[3].Name != "NL-Renamed" || now[3].ID != rows[4].ID ||
		!now[3].Selected || now[4].Name != "DE-New" || now[4].ID == rows[3].ID ||
		len(countries) != 2 || countries[0].Code != "NL" || countries[1].Code != "DE" ||
		len(countries[0].Members) != 1 || countries[0].Members[0] != now[3].ID ||
		len(countries[1].Members) != 1 || countries[1].Members[0] != now[4].ID ||
		*refreshed.Plan.Used != 13 || *initial.Plan.Used != 11 {
		t.Fatal("refresh reused stale members, selection or quota")
	}
}
