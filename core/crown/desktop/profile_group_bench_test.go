package desktop

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"ThroneCore/crown/desktop/game"
	"ThroneCore/crown/desktop/routing"
	"ThroneCore/crown/desktop/telemetryclient"
)

// Model a committed library in memory. The runner is only the clientViews
// gate. No game, database, network transport or connection worker is opened.
func groupedCounterWindow(b testing.TB, n int) *profileWindow {
	const group = 41
	w := &profileWindow{}
	w.source = ProfileSource{library: &profileLibrary{}, systemDir: "synthetic"}
	w.runner = new(game.Runner)
	w.telemetry = telemetryclient.New(b.Context(), telemetryclient.Options{})
	b.Cleanup(w.telemetry.Close)
	w.preferences.current = interfaceSettings{Language: "en", Theme: "light", Onboarded: true, RefreshHours: 6}
	w.preferences.desired = w.preferences.current
	w.browser.frameTime = time.Date(2030, 1, 2, 0, 0, 0, 0, time.UTC)
	w.browser.items = []sourceSummary{{
		group: group, host: "alpine.example.test", records: n,
		updated: w.browser.frameTime.Add(-time.Hour), expiry: w.browser.frameTime.Add(30 * 24 * time.Hour).Unix(),
		hasQuota: true, used: 3 << 30, total: 10 << 30,
	}}
	w.batch.roster = &refreshRoster{ids: []int64{group}}
	l := &w.list
	l.generation, l.port, l.label = 1, 2080, "Auto"
	l.routes = &routeSettings{routePolicy: routePolicy{Mode: routeProxy}}
	l.groups = map[int64]string{group: "Alpine"}
	l.ids = make(map[string]int64, n)
	l.choices = make(map[string]routing.Choice)
	for _, choice := range []routing.Choice{routing.AutoChoice(), routing.CountryChoice(group, "DE"), routing.CountryChoice(group, "NL")} {
		key := serverID("managed:"+choice.Encode(), 0)
		l.choices[key] = choice
		row := serverView{ID: key, Name: "Auto", Availability: "auto", Selected: true}
		if choice.Kind == routing.ChoiceCountry {
			row = serverView{ID: key, Name: choice.Code + " · Alpine", Availability: "country", Selectable: true}
		}
		l.rows = append(l.rows, row)
	}
	// Deliberately reverse natural order and interleave countries.
	for i := n; i > 0; i-- {
		code := [2]string{"DE", "NL"}[i%2]
		name := fmt.Sprintf("%s-%04d", code, i)
		id := int64(i)
		handle := personalHandle(id)
		l.ids[handle] = id
		l.rows = append(l.rows, serverView{ID: handle, Name: name, Availability: available, Selectable: true})
		l.view.Servers.Subscriptions = append(l.view.Servers.Subscriptions, routing.Server{
			ID: id, Group: group, Name: name, Country: code, Type: "socks", Key: "synthetic-" + name,
		})
	}
	l.view.Selection = routing.Resolve(routing.AutoChoice(), l.view.Servers)
	l.view.State.Choice = l.view.Selection.Stored.Encode()
	w.idle()
	w.state.Visible, w.state.Phase = true, "connecting"
	w.cancel = func() {}
	return w
}

func checkGroupedCounterPacket(b *testing.B, w *profileWindow, n int, lines []string) {
	b.Helper()
	var packet profilePacket
	if len(lines) != 1 || len(lines[0])+1 > jsonLimit || json.Unmarshal([]byte(lines[0]), &packet) != nil ||
		packet.Version != profileProtocol || packet.List != 1 || packet.Revision != w.state.Revision ||
		packet.Count != n+3 || packet.Flags != nil || packet.Offset != nil || len(packet.Rows) != 0 {
		b.Fatal("expected a bounded v4 reference to the original catalog")
	}
	state, home, p := packet.State, packet.Home, packet.Pages
	if state == nil || state.Version != protocolVersion || state.Revision != packet.Revision || state.Phase != "connected" ||
		state.Seconds != w.state.Seconds || state.Rx != w.state.Rx || state.Tx != w.state.Tx || len(state.Servers) != 0 ||
		home == nil || home.Downloaded != w.totals.downloaded || home.Uploaded != w.totals.uploaded ||
		packet.Telemetry == nil || packet.Telemetry.Mode == "" || p == nil || p.Subscriptions != n || p.Countries != 2 ||
		p.Auto != w.list.rows[0].ID || p.Cards == nil || !p.Cards.HasSources || p.Cards.Edit {
		b.Fatal("lost grouped client state or counter update")
	}
	if p.Plan == nil || p.Plan.Card != sourceCard(41) || p.Plan.Name != "Alpine" || p.Plan.Used == nil ||
		*p.Plan.Used != 3<<30 || p.Plan.Total != 10<<30 || p.Plan.Updated == "" || p.Plan.Expires == "" {
		b.Fatal("missing Home plan")
	}
	var plan any
	if n == 48 {
		if len(p.Sections) != 1 || len(p.IndexedSections) != 0 || len(p.Sections[0].Countries) != 2 ||
			p.Sections[0].Kind != "subscription" || p.Sections[0].Name != "Alpine" {
			b.Fatal("expected handle sections")
		}
		plan = p.Sections[0].Plan
	} else {
		if len(p.IndexedSections) != 1 || len(p.Sections) != 0 || len(p.IndexedSections[0].Countries) != 2 ||
			p.IndexedSections[0].Kind != "subscription" || p.IndexedSections[0].Name != "Alpine" {
			b.Fatal("expected indexed sections")
		}
		plan = p.IndexedSections[0].Plan
	}
	raw, err := json.Marshal(plan)
	var section planView
	if err != nil || json.Unmarshal(raw, &section) != nil || section.Card != p.Plan.Card || section.Name != p.Plan.Name ||
		section.Total != p.Plan.Total || section.Used == nil || *section.Used != *p.Plan.Used || section.Expires != p.Plan.Expires {
		b.Fatal("section plan disagrees with Home")
	}
	for i, code := range []string{"DE", "NL"} {
		selector := w.list.rows[i+1].ID
		if n == 48 {
			c := p.Sections[0].Countries[i]
			if c.Code != code || c.Selector != selector || len(c.Members) != n/2 {
				b.Fatal("invalid country selector or member count")
			}
			for j, handle := range c.Members {
				if handle != w.list.rows[n+1+i-2*j].ID {
					b.Fatal("wrong member handle or order")
				}
			}
		} else {
			c := p.IndexedSections[0].Countries[i]
			if c.Code != code || c.Selector != selector || len(c.Members) != n/2 {
				b.Fatal("invalid indexed country selector or member count")
			}
			for j, pos := range c.Members {
				if pos != n+1+i-2*j {
					b.Fatal("wrong member position or order")
				}
			}
		}
	}
}

func BenchmarkGroupedCounters(b *testing.B) {
	for _, n := range []int{48, 1002} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			w := groupedCounterWindow(b, n)
			sample := profileSample{
				member: w.list.rows[3].Name, memberID: int64(n), latency: 42,
				seconds: 1, rx: 1024, tx: 512, downloaded: 1024, uploaded: 512,
			}
			w.progress(sample)
			lines, err := w.frames(profileProtocol)
			if err != nil || len(lines) < 2 || w.sentList != 1 {
				b.Fatal("initial catalog was not delivered", err)
			}
			lines, err = w.frames(profileProtocol)
			if err != nil {
				b.Fatal(err)
			}
			checkGroupedCounterPacket(b, w, n, lines)

			// frames advances the revision and calls streamFrames and clientViews
			// once per sample. Keep setup and JSON validation outside the timer.
			var wire uint64
			b.ReportAllocs()
			for b.Loop() {
				sample.seconds++
				sample.rx++
				sample.tx++
				sample.downloaded += sample.rx
				sample.uploaded += sample.tx
				w.progress(sample)
				lines, err = w.frames(profileProtocol)
				if err != nil || len(lines) != 1 {
					b.Fatal("counter tick did not produce one commit", err)
				}
				wire += uint64(len(lines[0]) + 1)
			}
			checkGroupedCounterPacket(b, w, n, lines)
			b.ReportMetric(float64(wire)/float64(b.N), "wire-B/op")
		})
	}
}

func TestRunningPick(t *testing.T) {
	w := groupedCounterWindow(t, 6)
	l := &w.list
	pick := func(id int64) *runningPickView {
		w.progress(profileSample{memberID: id, member: "same"})
		return w.runningPick()
	}
	first := pick(6)
	if first == nil || first.Selector != l.rows[0].ID || first.Member != personalHandle(6) || pick(6) != first {
		t.Fatal("Auto did not retain the current member")
	}
	if next := pick(4); next == nil || next.Member != personalHandle(4) || next.Selector != first.Selector || first.Member != personalHandle(6) {
		t.Fatal("member switch changed the wrong snapshot")
	}
	if pick(0) != nil || pick(99) != nil {
		t.Fatal("unknown member")
	}
	group := routing.CountryChoice(41, "DE")
	next, ok := l.switchSelector(&profileChange{choice: &group})
	if !ok {
		t.Fatal("could not select DE")
	}
	w.list = next
	if w.runningPick() != nil {
		t.Fatal("detached rows")
	}
	w.state.Servers = l.rows
	if got := pick(4); got == nil || got.Selector != l.rows[1].ID || got.Member != personalHandle(4) || pick(3) != nil {
		t.Fatal("wrong country member")
	}
	// The same country in another subscription is not part of this selector.
	l.view.Servers.Subscriptions[0].Group = 42
	l.generation++
	if pick(6) != nil {
		t.Fatal("foreign subscription member")
	}
	if pick(4) == nil {
		t.Fatal("lost valid member")
	}
	l.view.Servers.Subscriptions[2].Group = 42
	l.generation++
	if pick(4) != nil {
		t.Fatal("reused old generation")
	}
	w = groupedCounterWindow(t, 6)
	if pick(6) == nil {
		t.Fatal("no current Auto member")
	}
	w.progress(profileSample{memberID: 6, member: "same", unconfirmed: true})
	if w.runningPick() != nil {
		t.Fatal("unconfirmed path")
	}
	w.list.view.Selection = routing.Resolve(routing.ServerChoice(6), w.list.view.Servers)
	if pick(6) != nil {
		t.Fatal("fixed server")
	}
	w.list.view.Selection = routing.Resolve(routing.AutoChoice(), w.list.view.Servers)
	w.state.Phase = "stopping"
	if w.runningPick() != nil {
		t.Fatal("retained pick while stopping")
	}
	w.state.Phase, w.cancel = "connected", nil
	if w.runningPick() != nil {
		t.Fatal("disconnected session")
	}
}

func TestRunningPickBudget(t *testing.T) {
	w := groupedCounterWindow(t, 1002)
	w.progress(profileSample{memberID: 2, member: "DE-0002"})
	packet := func() (*pagesView, int) {
		t.Helper()
		lines, err := w.streamFrames(profileProtocol)
		var p profilePacket
		if err != nil || len(lines) == 0 || json.Unmarshal([]byte(lines[len(lines)-1]), &p) != nil ||
			p.Pages == nil || len(p.Pages.IndexedSections) != 1 || p.Pages.Plan == nil || p.Pages.Plan.UpdatedUnix == 0 || p.Pages.Cards == nil {
			t.Fatal("lost grouped packet or timestamp")
		}
		return p.Pages, len(lines[len(lines)-1]) + 1
	}
	w.state.Revision = 1
	p, _ := packet()
	if p.RunningPick == nil || p.RunningPick.Selector != w.list.rows[0].ID || p.RunningPick.Member != personalHandle(2) {
		t.Fatal("missing initial selection")
	}
	w.state.Pending = "x"
	_, size := packet()
	w.state.Pending += strings.Repeat("x", jsonLimit-size)
	if p, size := packet(); p.RunningPick == nil || size != jsonLimit {
		t.Fatal("lost selection at limit")
	}
	w.state.Pending += "x"
	if p, size := packet(); p.RunningPick != nil || size >= jsonLimit {
		t.Fatal("selection displaced original content")
	}
	w.state.Pending = ""
	if p, _ := packet(); p.RunningPick == nil {
		t.Fatal("fallback changed future snapshots")
	}
}

func TestWideSubscriptionConnect(t *testing.T) {
	ready := func(n int) *profileWindow {
		w := groupedCounterWindow(t, n)
		w.cancel = nil
		w.idle()
		w.browser.disabled = map[int64]bool{}
		w.state.Revision = 1
		return w
	}
	packet := func(w *profileWindow) (*pagesView, int) {
		t.Helper()
		lines, err := w.streamFrames(profileProtocol)
		var p profilePacket
		if err != nil || len(lines) == 0 || json.Unmarshal([]byte(lines[len(lines)-1]), &p) != nil ||
			p.Count != len(w.list.rows) || p.Pages == nil || p.Pages.Cards == nil || !p.Pages.Cards.Prepare ||
			len(p.Pages.Sections) != 0 || len(lines[len(lines)-1])+1 > jsonLimit {
			t.Fatal("lost the catalog or confirmation controls")
		}
		return p.Pages, len(lines[len(lines)-1]) + 1
	}
	w := ready(2002)
	p, size := packet(w)
	if !p.ProviderConnect || len(p.IndexedSections) != 1 || len(p.IndexedSections[0].Countries) != 2 {
		t.Fatal("large subscription lost its actions or countries")
	}
	for i, country := range p.IndexedSections[0].Countries {
		if len(country.Members) != 1001 || country.Selector != w.list.rows[i+1].ID {
			t.Fatal("missing country members")
		}
		for j, pos := range country.Members {
			if pos != 2003+i-2*j {
				t.Fatal("wrong catalog position")
			}
		}
	}
	// Force the optional groups out of the packet, then fill the flat
	// packet exactly. One additional byte should drop just the action.
	w.state.Pending = strings.Repeat("x", jsonLimit-size+512)
	p, size = packet(w)
	if len(p.IndexedSections) != 0 || !p.ProviderConnect {
		t.Fatal("flat fallback lost the original action")
	}
	w.state.Pending += strings.Repeat("x", jsonLimit-size)
	if p, size := packet(w); !p.ProviderConnect || size != jsonLimit {
		t.Fatal("flat action missing at exact limit")
	}
	w.state.Pending += "x"
	if p, size := packet(w); p.ProviderConnect || size >= jsonLimit {
		t.Fatal("flat action displaced existing content")
	}
	w.state.Pending = ""
	if p, _ := packet(w); !p.ProviderConnect || len(p.IndexedSections) != 1 {
		t.Fatal("fallback changed future packets")
	}
	large := ready(2046) // Three managed choices make 2049 rows.
	if p, _ := packet(large); !p.ProviderConnect || len(p.IndexedSections) != 0 {
		t.Fatal("oversized catalog must retain flat actions")
	}
	large.browser.disabled[41] = true
	if p, _ := packet(large); p.ProviderConnect {
		t.Fatal("disabled subscription gained an action")
	}
}

func TestWidePersonalHandles(t *testing.T) {
	w := groupedCounterWindow(t, 2002)
	move := func() {
		c := &w.list.view.Servers
		row := c.Subscriptions[0]
		c.Subscriptions = c.Subscriptions[1:]
		row.Group, row.Whitelist = 42, true
		c.Own = append(c.Own, row)
	}
	move()
	if ids := w.cardView().Personal; len(ids) != 1 || ids[0] != personalHandle(2002) {
		t.Fatal("lost personal whitelist entry in a large catalog")
	}
	for len(w.list.view.Servers.Own) < maxPersonalHandles {
		move()
	}
	if len(w.cardView().Personal) != maxPersonalHandles {
		t.Fatal("missing ownership at the handle limit")
	}
	move()
	if len(w.cardView().Personal) != 0 {
		t.Fatal("oversized personal map was truncated")
	}
}

func flatPersonalWindow(t *testing.T, n int) *profileWindow {
	t.Helper()
	w := groupedCounterWindow(t, n)
	c := &w.list.view.Servers
	c.Own = []routing.Server{c.Subscriptions[0], c.Subscriptions[n-1]}
	c.Subscriptions = c.Subscriptions[1 : n-1]
	c.Own[0].Group, c.Own[1].Group = 42, 42
	c.Own[1].Whitelist = true
	w.cancel = nil
	w.idle()
	w.browser.disabled = map[int64]bool{}
	w.state.Revision = 1
	return w
}

func flatPersonalPacket(t *testing.T, w *profileWindow) (*pagesView, int) {
	t.Helper()
	lines, err := w.streamFrames(profileProtocol)
	var packet profilePacket
	if err != nil || len(lines) == 0 || json.Unmarshal([]byte(lines[len(lines)-1]), &packet) != nil ||
		packet.Count != len(w.state.Servers) || packet.Pages == nil || packet.Pages.Cards == nil ||
		packet.Pages.FlatPersonal != "" && len(packet.Pages.FlatOwn) != 0 || len(lines[len(lines)-1])+1 > jsonLimit {
		t.Fatal("invalid catalog commit")
	}
	return packet.Pages, len(lines[len(lines)-1]) + 1
}

func TestFlatPersonalRows(t *testing.T) {
	w := flatPersonalWindow(t, 2046)
	p, _ := flatPersonalPacket(t, w)
	// Three managed choices, one personal row, 2044 provider entries
	// and finally a personal whitelist server. The last nibble is padded.
	if p.Own != 2 || !p.ProviderConnect || !p.Cards.Edit || len(p.Sections)+len(p.IndexedSections) != 0 ||
		p.FlatPersonal != "8"+strings.Repeat("0", 511)+"1" {
		t.Fatal("wrong flat ownership or action")
	}
	l := &w.list
	w.state.Servers = append([]serverView(nil), l.rows...)
	if w.flatPersonal(p) != "" {
		t.Fatal("detached catalog")
	}
	w.state.Servers = l.rows
	l.rows[3].Availability = "unsupported"
	if w.flatPersonal(p) != "" {
		t.Fatal("unavailable row")
	}
	l.rows[3].Availability = available
	l.view.Servers.Own[1].ID = l.view.Servers.Subscriptions[0].ID
	if w.flatPersonal(p) != "" {
		t.Fatal("ambiguous ownership")
	}

	w = flatPersonalWindow(t, profileMaxRows-3)
	c := &w.list.view.Servers
	c.Own = append(c.Own, c.Subscriptions...)
	c.Subscriptions = nil
	p, size := flatPersonalPacket(t, w)
	if p.FlatPersonal != "8"+strings.Repeat("f", profileMaxRows/4-1) || p.ProviderConnect {
		t.Fatal("maximum personal catalog was truncated")
	}
	w.state.Pending = strings.Repeat("x", jsonLimit-size+1)
	if p, _ = flatPersonalPacket(t, w); !slices.Equal(p.FlatOwn, [][2]int{{3, profileMaxRows}}) {
		t.Fatal("dense ownership lost the final position")
	}
	w.state.Pending = ""
	w.cancel = func() {}
	if p, _ = flatPersonalPacket(t, w); p.FlatPersonal != "" || len(p.FlatOwn) != 0 || p.Cards.Edit {
		t.Fatal("locked counter update exposed personal actions")
	}
}

func TestFlatPersonalBudget(t *testing.T) {
	w := flatPersonalWindow(t, 1002)
	p, size := flatPersonalPacket(t, w)
	if len(p.IndexedSections) == 0 || p.FlatPersonal != "" || len(p.FlatOwn) != 0 {
		t.Fatal("grouped snapshot should use its existing ownership")
	}
	w.state.Pending = strings.Repeat("x", jsonLimit-size+512)
	p, size = flatPersonalPacket(t, w)
	if len(p.Sections)+len(p.IndexedSections) != 0 || p.FlatPersonal != "8"+strings.Repeat("0", 250)+"1" || !p.ProviderConnect {
		t.Fatal("flat fallback lost ownership or connection")
	}
	w.state.Pending += strings.Repeat("x", jsonLimit-size)
	if p, size := flatPersonalPacket(t, w); p.FlatPersonal == "" || size != jsonLimit {
		t.Fatal("ownership lost at exact limit")
	}
	w.state.Pending += "x"
	want := [][2]int{{3, 4}, {1004, 1005}}
	p, size = flatPersonalPacket(t, w)
	if !slices.Equal(p.FlatOwn, want) || !p.ProviderConnect || !p.Cards.Edit || size >= jsonLimit {
		t.Fatal("sparse ownership missing beyond the mask limit")
	}
	w.state.Pending += strings.Repeat("x", jsonLimit-size)
	if p, size := flatPersonalPacket(t, w); !slices.Equal(p.FlatOwn, want) || size != jsonLimit {
		t.Fatal("sparse ownership lost at exact limit")
	}
	w.state.Pending += "x"
	if p, size := flatPersonalPacket(t, w); p.FlatPersonal != "" || len(p.FlatOwn) != 0 || !p.ProviderConnect || !p.Cards.Edit || size >= jsonLimit {
		t.Fatal("optional ownership displaced existing controls")
	}
	w.state.Pending = ""
	if p, _ := flatPersonalPacket(t, w); len(p.IndexedSections) == 0 || p.FlatPersonal != "" || len(p.FlatOwn) != 0 {
		t.Fatal("fallback changed future packets")
	}
}

func TestFlatPersonalRanges(t *testing.T) {
	w := flatPersonalWindow(t, 2046)
	l := &w.list
	c := &l.view.Servers
	// Place a second run out of ID order, separated by an unavailable row.
	for _, s := range c.Subscriptions[:3] {
		s.Group, s.Whitelist = 42, true
		c.Own = append(c.Own, s)
	}
	c.Subscriptions = c.Subscriptions[3:]
	l.rows = slices.Insert(l.rows, 4, serverView{ID: "unsupported", Availability: "unsupported"})
	w.state.Servers = l.rows
	p, size := flatPersonalPacket(t, w)
	if p.FlatPersonal == "" || len(p.Cards.Personal) != 0 || p.Own != 5 {
		t.Fatal("large flat catalog must use the mask without a separate whitelist")
	}
	w.state.Pending = strings.Repeat("x", jsonLimit-size+1)
	want := [][2]int{{3, 4}, {5, 8}, {2049, 2050}}
	if p, _ = flatPersonalPacket(t, w); !slices.Equal(p.FlatOwn, want) || !p.ProviderConnect {
		t.Fatal("mixed catalog changed display order")
	}
	w.state.Pending = ""
	if p, _ = flatPersonalPacket(t, w); p.FlatPersonal == "" || len(p.FlatOwn) != 0 {
		t.Fatal("compact fallback must restore the mask once space is available")
	}
	w.state.Pending = strings.Repeat("x", jsonLimit-size+1)
	w.state.Servers = slices.Clone(l.rows)
	if p, _ = flatPersonalPacket(t, w); p.FlatPersonal != "" || len(p.FlatOwn) != 0 {
		t.Fatal("detached catalog retained stale ownership")
	}
	if flatOwnRanges(strings.Repeat("5", profileMaxRows/4)) != nil {
		t.Fatal("fragmented ownership should never produce a partial list")
	}
}
