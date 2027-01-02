package desktop

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode"

	"ThroneCore/crown/desktop/game"
	"ThroneCore/crown/desktop/paritypages"
	"ThroneCore/crown/desktop/routing"
	"ThroneCore/crown/desktop/telemetryclient"
	"ThroneCore/crown/repair"
	"ThroneCore/crown/subscription"
)

// The UI receives only committed display settings and aggregate counters.
// In particular, never serialize a subscription, a config or an RPC reply.
type homeView struct {
	interfaceSettings
	Downloaded uint64 `json:"downloaded"`
	Uploaded   uint64 `json:"uploaded"`
	Latency    uint64 `json:"latency"`
	VM         bool   `json:"vm"`
	SaveFailed bool   `json:"save_failed"`
}

type planView struct {
	group   int64   // local lookup only, never sent to the renderer
	Card    string  `json:"card,omitempty"`
	Name    string  `json:"name"`
	Updated string  `json:"updated,omitempty"`
	Used    *uint64 `json:"used,omitempty"`
	Total   uint64  `json:"total,omitempty"`
	Expires string  `json:"expires,omitempty"`
	Notice  string  `json:"notice,omitempty"`
	Failure string  `json:"failure,omitempty"`

	// Seconds for relative labels. Older windows still display Updated in UTC.
	UpdatedUnix int64 `json:"updated_unix,omitempty"`
}

// Older v4 windows know only the generic failure label. Detail belongs
// in the extensible pages payload, never in the strict source object.
func wireNotice(notice string) (string, string) {
	switch notice {
	case "timeout", "incomplete":
		return "failed", notice
	}
	return notice, ""
}

// The source browser can be looking at a different provider. Bind Home
// to the selected group by ID, never by a matching name or hostname.
func (w *profileWindow) homePlan() *planView {
	choice := w.list.view.Selection.Effective
	group := choice.Group
	server := choice.Server
	if choice.Kind == routing.ChoiceAuto {
		server = w.totals.memberID
	}
	if server != 0 {
		s, ok := w.list.view.Servers.Find(server)
		if !ok {
			return nil
		}
		group = s.Group
	}
	return w.sourcePlan(group)
}

// A zero ID chooses the first enabled subscription for Auto until
// the core reports which member it is actually using.
func (w *profileWindow) sourcePlan(group int64) *planView {
	for _, s := range w.browser.items {
		if w.browser.disabled[s.group] || group != 0 && s.group != group {
			continue
		}
		name := w.list.groups[s.group]
		if name == "" {
			name = s.host
		}
		plan := &planView{group: s.group, Card: sourceCard(s.group), Name: name, Updated: sourceTime(s.updated)}
		if stamp := s.updated.Unix(); plan.Updated != "" && stamp > 0 {
			plan.UpdatedUnix = stamp
		}
		plan.Notice, plan.Failure = wireNotice(s.planNotice(w.browser.planNow()))
		if s.hasQuota {
			plan.Used = &s.used
			plan.Total = s.total
		}
		if s.expiry > 0 {
			plan.Expires = sourceTime(time.Unix(s.expiry, 0))
		}
		return plan
	}
	return nil
}

// Position and count follow sourceView, including disabled neighbours.
// These describe a warning. Only the existing card handles address actions.
type warningSourceView struct {
	Position int    `json:"position"`
	Count    int    `json:"count"`
	Name     string `json:"name,omitempty"`
}

// Do not repeat the host fallback, links, opaque identifiers or formatting
// controls in notifications. A position alone still identifies the source.
func warningName(name, host string) string {
	if !cardName(name) || strings.EqualFold(name, displayName(host)) {
		return ""
	}
	hasLetter := false
	for _, word := range strings.Split(name, " ") {
		ascii := true
		for _, r := range word {
			if r > unicode.MaxASCII {
				ascii = false
			}
			if unicode.IsLetter(r) {
				hasLetter = true
			} else if !unicode.IsDigit(r) && r != '-' {
				return ""
			}
		}
		if ascii && (len(word) > 24 || len(word) >= 16 && strings.Trim(word, "0123456789abcdefABCDEF") == "") {
			return ""
		}
	}
	if !hasLetter {
		return ""
	}
	return name
}

func (w *profileWindow) warningSource(group int64) *warningSourceView {
	b := &w.browser
	if group <= 0 || b.unavailable || b.disabled[group] || len(b.items) < 2 {
		return nil
	}
	for i, s := range b.items {
		if s.group == group && s.host != "" && s.planNotice(b.planNow()) != "" {
			return &warningSourceView{Position: i + 1, Count: len(b.items), Name: warningName(w.list.groups[group], s.host)}
		}
	}
	return nil
}

// Both IDs already occur in the committed catalog. Never forward a member
// tag, database ID, endpoint or a name reported by the child.
type runningPickView struct {
	Selector string `json:"selector"`
	Member   string `json:"member"`
}

type cachedPick struct {
	first      *serverView
	generation int64
	choice     routing.Choice
	member     int64
	view       *runningPickView
}

func (w *profileWindow) runningPick() *runningPickView {
	l, sample := &w.list, &w.totals
	selection := l.view.Selection
	if w.state.Phase != "connected" || w.cancel == nil || sample.unconfirmed || w.state.Error == "path_unconfirmed" ||
		sample.memberID <= 0 || sample.member == "" || selection.Lost != "" || selection.Stored != selection.Effective ||
		selection.Effective.Kind == routing.ChoiceServer || !w.source.supportsSelectors() || l.generation <= 0 ||
		len(l.rows) == 0 || len(l.rows) != len(w.state.Servers) || &l.rows[0] != &w.state.Servers[0] {
		w.pick = cachedPick{}
		return nil
	}
	// The catalog is immutable. Recheck tiers only when the member or
	// committed selection changes, not for each one-second traffic sample.
	p := &w.pick
	if p.first != &l.rows[0] || p.generation != l.generation || p.choice != selection.Effective || p.member != sample.memberID {
		*p = cachedPick{first: &l.rows[0], generation: l.generation, choice: selection.Effective, member: sample.memberID}
		p.view = l.resolvePick(p.choice, p.member)
	}
	return p.view
}

func (l *profileList) resolvePick(choice routing.Choice, id int64) *runningPickView {
	key, member := serverID("managed:"+choice.Encode(), 0), personalHandle(id)
	if c, ok := l.choices[key]; !ok || c != choice || l.ids[member] != id {
		return nil
	}
	selector, err := l.view.Selector()
	if err != nil || !slices.ContainsFunc(selector.Spec.Tiers, func(tier []int64) bool { return slices.Contains(tier, id) }) {
		return nil
	}
	var selected, present bool
	for _, row := range l.rows {
		switch row.ID {
		case key:
			selected = row.Selected && (row.Availability == "auto" || row.Availability == "country")
		case member:
			present = row.Availability == available && !row.Selected
		}
	}
	if !selected || !present {
		return nil
	}
	return &runningPickView{Selector: key, Member: member}
}

type pagesView struct {
	// Transient results occur only in the final packet for the current generation.
	SubscriptionAddFailed *subscriptionAddFailedView `json:"subscription_add_failed,omitempty"`
	AddFailureDetail      *addFailureDetailView      `json:"add_failure_detail,omitempty"`
	SubscriptionAdded     *subscriptionAddedView     `json:"subscription_added,omitempty"`
	PersonalAdded         *personalAddedView         `json:"personal_added,omitempty"`

	Parameters         *parameterView        `json:"source_parameters,omitempty"`
	ParameterResult    *parameterResult      `json:"source_parameters_result,omitempty"`
	CanRemoveSource    bool                  `json:"can_remove_source,omitempty"`
	RemoveSourceToken  string                `json:"remove_source_token,omitempty"`
	Updates            *updateView           `json:"updates,omitempty"`
	Hotkeys            *hotkeyView           `json:"hotkeys,omitempty"`
	Experience         *experienceView       `json:"experience,omitempty"`
	OwnGroup           bool                  `json:"own_group,omitempty"`
	Cards              *cardView             `json:"cards,omitempty"`
	RepairDetails      *repairDetails        `json:"repair_details,omitempty"`
	Startup            *startupView          `json:"startup,omitempty"`
	Protection         *protectionView       `json:"protection,omitempty"`
	Routing            *routeView            `json:"routing,omitempty"`
	RepairStage        string                `json:"repair_stage,omitempty"`
	RepairVPN          repair.Status         `json:"repair_vpn,omitempty"`
	RepairProxy        repair.Status         `json:"repair_proxy,omitempty"`
	RepairFirewall     repair.Status         `json:"repair_firewall,omitempty"`
	ProblemSource      *warningSourceView    `json:"problem_source,omitempty"`
	PlanSource         *warningSourceView    `json:"plan_source,omitempty"`
	ProblemCard        string                `json:"problem_card,omitempty"`
	RefreshFailure     string                `json:"refresh_failure,omitempty"`
	SourceFailure      string                `json:"source_failure,omitempty"`
	Plan               *planView             `json:"plan,omitempty"`
	PendingCount       int                   `json:"pending_count"`
	PendingUnavailable int                   `json:"pending_unavailable"`
	SourceID           int64                 `json:"source_id,omitempty"`
	Disabled           bool                  `json:"disabled"`
	CanToggle          bool                  `json:"can_toggle"`
	ProviderConnect    bool                  `json:"subscription_connect,omitempty"`
	FlatPersonal       string                `json:"flat_personal,omitempty"`
	FlatOwn            [][2]int              `json:"flat_own,omitempty"`
	RunningPick        *runningPickView      `json:"running_pick,omitempty"`
	Auto               string                `json:"auto"`
	Subscriptions      int                   `json:"subscriptions"`
	Own                int                   `json:"own"`
	Countries          int                   `json:"countries"`
	Route              string                `json:"route"`
	Editable           bool                  `json:"editable"`
	RefreshHours       int                   `json:"refresh_hours"`
	Port               uint16                `json:"port"`
	Sections           []paritypages.Section `json:"sections,omitempty"`

	IndexedSections []paritypages.IndexedSection `json:"indexed_sections,omitempty"`
}

type pageChange struct {
	welcome    welcomeReply
	parameters parameterEdit
	removal    providerChange
	updates    updateEdit
	hotkey     hotkeyEdit
	experience experienceChange
	card       cardChange
	sourceID   int64
	disable    bool
	port       uint16
	hours      int
}

func (p *pageChange) decode(raw json.RawMessage) bool {
	var fields map[string]json.RawMessage
	if jsonv2.Unmarshal(raw, &fields) != nil || len(fields) != 1 {
		return false
	}
	if value, ok := fields["welcome"]; ok {
		return p.welcome.decode(value)
	}
	if value, ok := fields["save_source_parameters"]; ok {
		return p.parameters.decode(value)
	}
	if raw, ok := fields["updates"]; ok {
		return p.updates.decode(raw)
	}
	if hotkey, ok := fields["hotkeys"]; ok {
		return p.hotkey.decode(hotkey)
	}
	if exp, ok := fields["experience"]; ok {
		return p.experience.decode(exp)
	}
	if card, ok := fields["card"]; ok {
		return p.card.decode(card)
	}
	for _, key := range []string{"request_remove_source", "confirm_remove_source", "cancel_remove_source"} {
		if value, ok := fields[key]; ok {
			return p.removal.decode(key, value)
		}
	}
	for _, key := range []string{"disable_source", "restore_source"} {
		if id, ok := fields[key]; ok {
			p.disable = key == "disable_source"
			return jsonv2.Unmarshal(id, &p.sourceID) == nil && p.sourceID > 0
		}
	}
	if port, ok := fields["port"]; ok {
		return jsonv2.Unmarshal(port, &p.port) == nil && p.port >= firstLibraryPort && p.port <= lastLibraryPort
	}
	hours := fields["refresh_hours"]
	return len(hours) > 0 && hours[0] != 'n' && jsonv2.Unmarshal(hours, &p.hours) == nil && validHours(p.hours)
}

type profileClient struct {
	pick       cachedPick
	layout     *profileLayout
	appUpdates updateOwner
	hotkeys    hotkeyOwner
	cards      cardClient
	startupClient
	protectionClient
	routeClient
	preferences profilePreferences
	totals      profileSample
	runner      *game.Runner
	telemetry   *telemetryclient.Client
	stand       *profileStand
	peer        *profileTelemetryPeer
}

func (w *profileWindow) openClient(ctx context.Context) error {
	// Only RunLibrary has a verified private root. No files or background
	// clients are created by the detached catalog or the old stand.
	if !w.source.supportsSelectors() {
		return nil
	}
	p, err := readInterfaceSettings(ctx, w.source.DB)
	if err != nil {
		return err
	}
	w.preferences = profilePreferences{current: p, desired: p}
	// The private Simple preview has no release version or approved feed.
	// Neither a renderer preference nor a VM flag grants network access.
	w.appUpdates.open(ctx, w.source.DB, "", nil)
	w.openStartup(ctx)
	w.runner = game.New(w.source.systemDir)
	// No live backend in a test bundle. Never borrow the VPN control
	// socket or accept identity, upload data or a server from the UI.
	w.telemetry = telemetryclient.New(ctx, telemetryclient.Options{})
	w.openTelemetryStand(ctx)
	w.prepareTelemetryPeer(ctx)
	return nil
}

func (w *profileWindow) closeClient() {
	if w.runner != nil {
		w.runner.Close()
	}
	if w.peer != nil {
		w.peer.cancel()
		w.peer.wg.Wait()
		w.peer = nil
	}
	if w.telemetry != nil {
		w.saveStandReceipt()
		w.closeTelemetryStand()
		w.telemetry.Close()
	}
	w.flushSettings()
	w.closeStartup()
	w.appUpdates.close()
}

// profileRows and the managed selectors publish an immutable catalog. A new
// selection or import replaces the rows, even if its display names are equal.
// Keep the layout on the window, out of the copies sent to profile workers.
type profileLayout struct {
	generation int64
	first      *serverView
	count      int
	groups     map[int64]string
	sections   []paritypages.Section
	indexed    []paritypages.IndexedSection
}

func (w *profileWindow) pageLayout() ([]paritypages.Section, []paritypages.IndexedSection) {
	l := &w.list
	n := len(l.rows)
	if n == 0 || n > paritypages.MaxRows || len(w.state.Servers) != n {
		w.layout = nil
		return nil, nil
	}
	// Detached snapshots must pass the full row checks on every projection.
	first := &l.rows[0]
	if &w.state.Servers[0] != first {
		w.layout = nil
		return paritypages.Layout(l.view.Servers, l.groups, l.ids, l.choices, n, w.layoutHandle)
	}
	p := w.layout
	if p == nil || p.first != first || p.count != n || p.generation != l.generation || !maps.Equal(p.groups, l.groups) {
		sections, indexed := paritypages.Layout(l.view.Servers, l.groups, l.ids, l.choices, n, w.layoutHandle)
		if len(sections) == 0 && len(indexed) == 0 {
			w.layout = nil
			return nil, nil
		}
		p = &profileLayout{
			generation: l.generation, first: first, count: n, groups: maps.Clone(l.groups),
			sections: sections, indexed: indexed,
		}
		w.layout = p
	}
	// Only the outer sections receive per-frame plans. Members and country
	// selectors remain read-only, including during compact encoding retries.
	return slices.Clone(p.sections), slices.Clone(p.indexed)
}

func (w *profileWindow) layoutHandle(i int) string {
	l := &w.list
	if len(l.rows) != len(w.state.Servers) {
		return ""
	}
	r := l.rows[i]
	_, member := l.ids[r.ID]
	choice, selector := l.choices[r.ID]
	if r.ID != w.state.Servers[i].ID || r.Availability != w.state.Servers[i].Availability ||
		member != (r.Availability == available) || selector != (r.Availability == "auto" || r.Availability == "country") ||
		selector && (choice.Kind == routing.ChoiceAuto) != (r.Availability == "auto") {
		return ""
	}
	return r.ID
}

// Flat lists have no section for "My servers". Encode one bit per row,
// including selectors and unavailable records, in committed display order.
// This only describes the menu. cardCommand still checks ownership on use.
func (w *profileWindow) flatPersonal(p *pagesView) string {
	l := &w.list
	n := len(l.rows)
	if p == nil || len(p.Sections) != 0 || len(p.IndexedSections) != 0 ||
		p.Cards == nil || !p.Cards.Edit || p.Cards.Revision == "" || p.Own == 0 ||
		n == 0 || n > profileMaxRows || n != len(w.state.Servers) || &l.rows[0] != &w.state.Servers[0] {
		return ""
	}
	catalog := &l.view.Servers
	if p.Own != len(catalog.Own) || len(l.ids) != p.Own+len(catalog.Subscriptions) || len(l.ids) > n {
		return ""
	}
	// Match each available handle exactly once. Never expose a partial map.
	personal := make(map[int64]bool, len(l.ids))
	for _, s := range catalog.Subscriptions {
		personal[s.ID] = false
	}
	for _, s := range catalog.Own {
		if s.ID <= 0 || s.Key == "" || s.Reason != "" || l.ids[personalHandle(s.ID)] != s.ID {
			return ""
		}
		personal[s.ID] = true
	}
	if len(personal) != len(l.ids) {
		return ""
	}
	mask := make([]byte, (n+3)/4)
	for i, row := range l.rows {
		key := w.layoutHandle(i)
		if key == "" {
			return ""
		}
		if row.Availability != available {
			continue
		}
		id := l.ids[key]
		own, found := personal[id]
		if !found || id <= 0 {
			return ""
		}
		delete(personal, id)
		if own {
			mask[i/4] |= 1 << (i % 4)
		}
	}
	if len(personal) != 0 {
		return ""
	}
	for i, bits := range mask {
		mask[i] = "0123456789abcdef"[bits]
	}
	return string(mask)
}

// flatOwnRanges converts a verified mask to maximal [start, end) spans.
// Each additional pair costs at least six bytes including the comma.
// Stop as soon as the spans cannot be smaller than the original mask,
// even with the shorter field name. Never send a partial list.
func flatOwnRanges(mask string) [][2]int {
	var spans [][2]int
	for i := 0; i < len(mask); i++ {
		bits := strings.IndexByte("0123456789abcdef", mask[i])
		if bits < 0 {
			return nil
		}
		for j := 0; bits != 0; j, bits = j+1, bits>>1 {
			if bits&1 == 0 {
				continue
			}
			pos, n := 4*i+j, len(spans)
			if n > 0 && spans[n-1][1] == pos {
				spans[n-1][1]++
				continue
			}
			if 6*n >= len(mask) {
				return nil
			}
			spans = append(spans, [2]int{pos, pos + 1})
		}
	}
	return spans
}

func (w *profileWindow) clientViews(p *profilePacket) {
	if w.runner == nil {
		return
	}
	l := &w.list
	p.Home = &homeView{interfaceSettings: w.preferences.current, SaveFailed: w.preferences.saveFailed,
		VM: w.source.library.options.allowPlan != nil, Downloaded: w.totals.downloaded, Uploaded: w.totals.uploaded, Latency: w.totals.latency}
	p.Pages = &pagesView{Subscriptions: len(l.view.Servers.Subscriptions), Own: len(l.view.Servers.Own),
		Port: l.port, RefreshHours: w.preferences.current.RefreshHours, Route: "unavailable",
		Editable: w.canEditPages()}
	p.Pages.Sections, p.Pages.IndexedSections = w.pageLayout()
	p.Pages.Plan = w.homePlan()
	p.Pages.RunningPick = w.runningPick()
	if plan := p.Pages.Plan; plan != nil && plan.Notice != "" {
		p.Pages.PlanSource = w.warningSource(plan.group)
	}
	// The failed provider may differ from both Home and the open browser.
	// Reuse the read-only section handle only for this exact committed roster.
	if issue, roster := w.problem, w.batch.roster; issue != nil && roster != nil &&
		w.state.Phase == "failed" && !w.browser.unavailable && issue.revision == l.generation &&
		issue.records == roster.records && issue.group > 0 && !w.browser.disabled[issue.group] {
		p.Pages.ProblemCard = sourceCard(issue.group)
		p.Pages.ProblemSource = w.warningSource(issue.group)
	}
	for i := range p.Pages.Sections {
		section := &p.Pages.Sections[i]
		if section.Group > 0 {
			if plan := w.sourcePlan(section.Group); plan != nil {
				section.Plan = plan
			}
		}
	}
	for i := range p.Pages.IndexedSections {
		section := &p.Pages.IndexedSections[i]
		if section.Group > 0 {
			if plan := w.sourcePlan(section.Group); plan != nil {
				section.Plan = plan
			}
		}
	}
	if p.Repair != nil {
		p.Pages.RepairStage = p.Repair.Status
		p.Pages.RepairVPN = w.result.checks[repair.OtherVPN].Status
		p.Pages.RepairProxy = w.result.checks[repair.ProxyPort].Status
		p.Pages.RepairFirewall = w.result.checks[repair.Firewall].Status
	}
	p.Pages.OwnGroup = w.ownGroup()
	p.Pages.Cards = w.cardView()
	// Keep the new capability outside the strict v4 cards object.
	if c := p.Pages.Cards; c != nil && c.Prepare && !w.browser.unavailable && w.browser.disabled != nil {
		for _, s := range l.view.Servers.Subscriptions {
			if s.Group > 0 && !w.browser.disabled[s.Group] {
				p.Pages.ProviderConnect = true
				break
			}
		}
	}
	p.Pages.RepairDetails = w.repairDetails()
	if w.pending != nil && w.pending.Kind == subscription.PlanServers {
		p.Pages.PendingCount = len(w.pending.Entries)
		p.Pages.PendingUnavailable = w.pendingUnavailable
	}
	if v := p.Source; v != nil && v.group > 0 {
		p.Pages.SourceID = v.ID
		p.Pages.Disabled = w.browser.disabled[v.group]
		p.Pages.CanToggle = w.canToggleSource(v.ID)
		p.Pages.CanRemoveSource, p.Pages.RemoveSourceToken = w.providerOffer(v)
	}
	w.parameterPages(p.Source, p.Pages)
	if l.port != 0 {
		p.Pages.Route = "proxy"
	}
	for id, c := range l.choices {
		switch c.Kind {
		case routing.ChoiceAuto:
			p.Pages.Auto = id
		case routing.ChoiceCountry:
			p.Pages.Countries++
		}
	}
	view := w.telemetry.View()
	p.Telemetry = &view
	w.routePages(p.Pages)
	w.protectionPages(p.Pages)
	w.startupPages(p.Pages)
	w.hotkeys.pages(p.Pages)
	if v := w.appUpdates.view; v.Revision != "" {
		p.Pages.Updates = &v
	}
	p.Pages.Experience = w.experienceView()
}

func (w *profileWindow) canEditPages() bool {
	return w.state.Visible && !w.lockedRows() && w.choiceDone == nil && w.list.port != 0
}

func (w *profileWindow) clientCommand(ctx context.Context, cmd profileRequest) {
	if w.runner == nil || !w.state.Visible {
		return
	}
	next := w.preferences.desired
	switch cmd.Action {
	case "language":
		next.Language = cmd.text
	case "theme":
		next.Theme = cmd.text
	case "onboarded":
		if w.list.port == 0 {
			return
		}
		next.Onboarded = true
	case "startup":
		w.startupCommand(ctx, cmd.value)
		return
	case "protection":
		w.protectionCommand(ctx, cmd.value)
		return
	case "routing":
		w.routeCommand(ctx, cmd.value)
		return
	case "pages":
		if cmd.page.welcome.token != "" {
			w.replyWelcome(ctx, cmd.page.welcome)
			return
		}
		if cmd.page.parameters.Token != "" {
			w.saveParameters(ctx, cmd.page.parameters)
			return
		}
		if cmd.page.updates.key != "" {
			w.appUpdates.edit(ctx, cmd.page.updates)
			return
		}
		if cmd.page.hotkey.Action != "" {
			w.editHotkey(ctx, cmd.page.hotkey)
			return
		}
		if cmd.page.experience.action != "" {
			w.experienceCommand(ctx, cmd.page.experience)
			return
		}
		if cmd.page.card.Action != "" {
			w.cardCommand(ctx, cmd.page.card)
			return
		}
		if cmd.page.removal.action != "" {
			w.providerCommand(ctx, cmd.page.removal)
			return
		}
		if cmd.page.sourceID != 0 {
			w.toggleSource(ctx, cmd.page)
			return
		}
		if !w.canEditPages() {
			return
		}
		if cmd.page.port != 0 {
			if cmd.page.port != w.list.port {
				w.saveChoice(ctx, profileChange{port: cmd.page.port})
			}
			return
		}
		next.RefreshHours = cmd.page.hours
	case "telemetryrefresh", "telemetrysend", "telemetryhistory", "telemetrynext", "telemetryprev", "leaderboard", "gamename":
		w.telemetry.Command(cmd.Action, cmd.value)
		return
	default:
		return
	}
	w.saveSettings(next)
}

// Only the lab fixture has a synthetic effective HWID. Ordinary library
// fetches send no HWID and cannot opt into the stand by changing a URL.
func (w *profileWindow) subscriptionsChanged(groups []subscription.Group) {
	w.cardProviders(groups)
	if w.stand != nil {
		w.standSubscriptions(groups)
	}
}

func (w *profileWindow) finishedRun(scores <-chan int, score int) {
	if score > 0 && w.importDone == nil && w.choiceDone == nil {
		w.telemetry.FinishedRun(scores, score)
	}
}
