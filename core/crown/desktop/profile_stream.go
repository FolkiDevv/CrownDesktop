package desktop

import (
	"bytes"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"io"
	"time"
	"unicode/utf8"

	"ThroneCore/crown/desktop/paritypages"
	"ThroneCore/crown/desktop/telemetryclient"
)

// Catalog transport is negotiated per renderer, never per command. v4
// carries v2 state and preserves the existing command and line limits.
const (
	profileProtocol = 4
	profilePartRows = 48
	profileMaxRows  = 32768
)

// One-based selected position (zero means no selection) plus one
// permission bit per row. Even 32,768 rows fit in one bounded line.
type profileFlags struct {
	Selected   int      `json:"selected"`
	Selectable []uint32 `json:"selectable"`
}

func rowFlags(rows []serverView, locked bool) *profileFlags {
	flags := &profileFlags{Selectable: make([]uint32, (len(rows)+31)/32)}
	for i, r := range rows {
		if r.Selected {
			flags.Selected = i + 1
		}
		if r.Selectable && !locked {
			flags.Selectable[i/32] |= 1 << (i % 32)
		}
	}
	return flags
}

func sameCatalog(a, b []serverView) bool {
	if len(a) != len(b) {
		return false
	}
	for i, r := range a {
		if r.ID != b[i].ID || r.Name != b[i].Name || r.Availability != b[i].Availability {
			return false
		}
	}
	return true
}

type profilePacket struct {
	Home      *homeView             `json:"home,omitempty"`
	Pages     *pagesView            `json:"pages,omitempty"`
	Telemetry *telemetryclient.View `json:"telemetry,omitempty"`
	Source    *sourceView           `json:"source,omitempty"`
	Repair    *repairView           `json:"repair,omitempty"`
	Inbox     *inboxView            `json:"inbox,omitempty"`
	Flags     *profileFlags         `json:"flags,omitempty"`
	Version   int                   `json:"version"`
	Revision  uint64                `json:"revision"`
	List      uint64                `json:"list"`
	Count     int                   `json:"count"`
	Offset    *int                  `json:"offset,omitempty"`
	Rows      []serverView          `json:"rows,omitempty"`
	State     *snapshot             `json:"state,omitempty"`
}

// Keep the strict v4 fields usable by older windows. Source is a cached
// offer, so changing the wire label must never alter the owner's copy.
func (p *profilePacket) refreshNotices(issue *refreshProblem) {
	if v := p.Source; v != nil {
		if notice, detail := wireNotice(v.Notice); detail != "" {
			source := *v
			source.Notice = notice
			p.Source = &source
			if p.Pages != nil && p.Pages.SourceID == v.ID && v.ID > 0 {
				p.Pages.SourceFailure = detail
			}
		}
	}
	if p.State.Phase != "failed" {
		return
	}
	var detail string
	switch p.State.Error {
	case refreshTimeoutMessage:
		detail = "timeout"
	case refreshIncompleteMessage:
		detail = "incomplete"
	default:
		return
	}
	p.State.Error = refreshFailedMessage
	// clientViews binds ProblemCard to the current revision and roster.
	if p.Pages != nil && p.Pages.ProblemCard != "" && issue != nil && string(issue.failure) == detail {
		p.Pages.RefreshFailure = detail
	}
}

// Plans are allocated per frame, even when the member lists are reused.
func (p *pagesView) eachPlan(visit func(*planView)) {
	if p.Plan != nil {
		visit(p.Plan)
	}
	for _, section := range p.Sections {
		if plan, _ := section.Plan.(*planView); plan != nil {
			visit(plan)
		}
	}
	for _, section := range p.IndexedSections {
		if plan, _ := section.Plan.(*planView); plan != nil {
			visit(plan)
		}
	}
}

func (p *pagesView) dropUpdateTimes() bool {
	dropped := false
	p.eachPlan(func(plan *planView) {
		if plan.UpdatedUnix != 0 {
			plan.UpdatedUnix = 0
			dropped = true
		}
	})
	return dropped
}

func (p *pagesView) dropFetchHints() bool {
	dropped := p.RefreshFailure != "" || p.SourceFailure != ""
	p.RefreshFailure, p.SourceFailure = "", ""
	p.eachPlan(func(plan *planView) {
		if plan.Failure != "" {
			plan.Failure = ""
			dropped = true
		}
	})
	return dropped
}

// Catalog-only envelope. Keeping these fields out of command preserves
// the strict stand protocol and rejects extensions on an unnegotiated pipe.
type profileWireCommand struct {
	ID       uint64          `json:"id"`
	Action   string          `json:"action"`
	Question json.RawMessage `json:"question,omitempty"`
	Value    json.RawMessage `json:"value,omitempty"`
}

type profileRequest struct {
	value json.RawMessage
	text  string
	page  pageChange
	command
	question int64
	activate bool
}

func profileCommand(line string, last uint64, version int, stream bool) (profileRequest, error) {
	if !stream || last != 0 {
		c, err := parseCommand(line, last, version)
		if err == nil || !stream || version != profileProtocol || last == 0 || len(line) >= jsonLimit || !utf8.ValidString(line) {
			return profileRequest{command: c}, err
		}
		var m profileWireCommand
		if jsonv2.Unmarshal([]byte(line), &m, jsonv2.RejectUnknownMembers(true)) != nil || m.ID <= last {
			return profileRequest{}, errUI
		}
		r := profileRequest{command: command{ID: m.ID, Action: m.Action}}
		switch m.Action {
		case "system", "manual", "diagnose", "sources", "onboarded", "telemetryrefresh", "telemetrysend", "telemetryhistory", "telemetrynext", "telemetryprev", "leaderboard":
			if m.Question != nil || m.Value != nil {
				return profileRequest{}, errUI
			}
		case "confirm", "cancel", "fixport", "stoprepair", "report", "closesources", "refreshsource", "cancelrefresh", "nextsource", "prevsource":
			if m.Value != nil || jsonv2.Unmarshal(m.Question, &r.question) != nil || r.question <= 0 {
				return profileRequest{}, errUI
			}
		case "language", "theme", "gamename":
			if m.Question != nil || len(m.Value) == 0 || m.Value[0] != '"' || jsonv2.Unmarshal(m.Value, &r.text) != nil ||
				m.Action == "language" && !validLanguage(r.text) || m.Action == "theme" && !validTheme(r.text) ||
				m.Action == "gamename" && len(r.text) > 256 {
				return profileRequest{}, errUI
			}
			r.value = m.Value
		case "pages":
			if m.Question != nil || !r.page.decode(m.Value) {
				return profileRequest{}, errUI
			}
		case "game", "routing", "protection", "startup":
			if m.Question != nil || len(m.Value) == 0 || m.Value[0] != '{' {
				return profileRequest{}, errUI
			}
			r.value = m.Value
		default:
			return profileRequest{}, errUI
		}
		return r, nil
	}
	if len(line) >= jsonLimit || !utf8.ValidString(line) {
		return profileRequest{}, errUI
	}
	var hello struct {
		ID       uint64          `json:"id"`
		Action   string          `json:"action"`
		Version  int             `json:"version"`
		Activate json.RawMessage `json:"activate,omitempty"`
	}
	if jsonv2.Unmarshal([]byte(line), &hello, jsonv2.RejectUnknownMembers(true)) != nil ||
		hello.ID != 1 || hello.Action != "hello" || hello.Version != profileProtocol ||
		hello.Activate != nil && string(hello.Activate) != "true" {
		return profileRequest{}, errUI
	}
	return profileRequest{command: command{ID: 1, Action: "hello", Version: profileProtocol}, activate: hello.Activate != nil}, nil
}

// Keep v2 where every possible choice will fit, including escaped labels,
// all lock states, a full error message and maximum counters. The immutable
// snapshot preserves row count, names and availability on every selection.
func needsProfileStream(rows []serverView) bool {
	if len(rows) <= profilePartRows {
		return false
	}
	if len(rows) > 2*jsonLimit/100 {
		return true
	}
	// Two false booleans are the longest encoding of the selection flags.
	copyRows := append([]serverView(nil), rows...)
	for i := range copyRows {
		copyRows[i].Selected, copyRows[i].Selectable = false, false
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	return enc.Encode(copyRows) != nil || buf.Len()+2048 >= jsonLimit
}

// A renderer replacement starts with a
// full transfer. Unchanged counter, error and visibility updates carry just
// a reference to the list committed on this pipe.
func (w *profileWindow) frames(version int) ([]string, error) {
	// Consume on this delivery attempt, including fallback and write failure.
	defer func() { w.addition = nil }()
	if version != profileProtocol {
		b, err := w.frame(version)
		if err != nil || len(b) >= jsonLimit {
			return nil, errProfileList
		}
		return []string{string(b)}, nil
	}
	rows := w.state.Servers
	if len(rows) > profileMaxRows {
		return nil, errProfileList
	}
	w.state.Revision++
	return w.streamFrames(version)
}

func (w *profileWindow) streamFrames(version int) ([]string, error) {
	rows := w.state.Servers
	header := profilePacket{Version: version, Revision: w.state.Revision, List: w.sentList, Count: len(rows)}
	locked := w.lockedRows()
	var lines []string
	encode := func(p profilePacket) error {
		w.scratch.Reset()
		enc := json.NewEncoder(&w.scratch)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(p); err != nil || w.scratch.Len() > jsonLimit {
			return errProfileList
		}
		return nil
	}
	commitLine := func() {
		lines = append(lines, string(w.scratch.Bytes()[:w.scratch.Len()-1]))
	}
	// Lists are immutable. Changes to choices may replace the backing
	// slice without changing a single ID, name or availability.
	different := len(w.sentRows) != len(rows) || (len(rows) > 0 && &w.sentRows[0] != &rows[0])
	if len(rows) == 0 || w.sentList == 0 || (different && !sameCatalog(w.sentRows, rows)) {
		header.List = header.Revision
		lines = make([]string, 0, 1+(len(rows)+profilePartRows-1)/profilePartRows)
		var disabled [profilePartRows]serverView
		for i := 0; i < len(rows); i += profilePartRows {
			p := header
			p.Offset = &i
			p.Rows = rows[i:min(i+profilePartRows, len(rows))]
			if locked {
				copy(disabled[:], p.Rows)
				p.Rows = disabled[:len(p.Rows)]
				for j := range p.Rows {
					p.Rows[j].Selectable = false
				}
			}
			if err := encode(p); err != nil {
				return nil, err
			}
			commitLine()
		}
	} else if different || locked != w.sentLocked {
		header.Flags = rowFlags(rows, locked)
	}
	state := w.state
	state.Version = protocolVersion
	state.Servers = []serverView{}
	header.State = &state
	header.Inbox = w.inboxView()
	header.Repair = w.repairView()
	header.Source = w.sourceView()
	w.clientViews(&header)
	w.importPages(header.Pages)
	header.refreshNotices(w.problem)
	err := encode(header)
	if pages := header.Pages; err != nil && pages != nil && len(pages.Sections) != 0 && len(w.list.ids) >= 64 {
		// Keep the existing fallback order for small catalogs. For larger
		// ones, try compact members before sacrificing warnings or actions.
		if indexed := paritypages.Indexed(pages.Sections, len(w.list.rows), w.layoutHandle); indexed != nil {
			pages.Sections, pages.IndexedSections = nil, indexed
			err = encode(header)
		}
	}
	if err != nil && len(w.list.ids) > maxPersonalHandles && header.Pages != nil && header.Pages.Cards != nil && len(header.Pages.Cards.Personal) != 0 {
		// Extra whitelist controls must not displace grouping or other actions.
		header.Pages.Cards.Personal = nil
		err = encode(header)
	}
	restoreConnect := err != nil && header.Pages != nil && header.Pages.ProviderConnect
	if restoreConnect {
		header.Pages.ProviderConnect = false
		err = encode(header)
	}
	if err != nil && header.Pages != nil && header.Pages.RunningPick != nil {
		header.Pages.RunningPick = nil
		err = encode(header)
	}
	if err != nil && header.Pages != nil && header.Pages.dropUpdateTimes() {
		// The absolute UTC labels remain usable without displacing recovery hints.
		err = encode(header)
	}
	if err != nil && header.Pages != nil && header.Pages.AddFailureDetail != nil {
		// Preserve the original recovery prompt even when its explanation cannot fit.
		header.Pages.AddFailureDetail = nil
		err = encode(header)
	}
	if err != nil && header.Pages != nil && header.Pages.dropFetchHints() {
		// Detailed causes are optional. Preserve grouping and actions first.
		err = encode(header)
	}
	if err != nil && header.Pages != nil && (header.Pages.ProblemSource != nil || header.Pages.PlanSource != nil) {
		// Restore the original packet before any existing fallback drops fields.
		header.Pages.ProblemSource, header.Pages.PlanSource = nil, nil
		err = encode(header)
	}
	retryAddition := false
	if err != nil && header.Pages != nil && (header.Pages.SubscriptionAddFailed != nil || header.Pages.SubscriptionAdded != nil || header.Pages.PersonalAdded != nil) {
		// A transient notification must not displace existing prompts or controls.
		// Keep it available for a full-list retry within this same delivery.
		defer func() { w.addition = nil }()
		header.Pages.SubscriptionAddFailed, header.Pages.SubscriptionAdded, header.Pages.PersonalAdded = nil, nil, nil
		err = encode(header)
		retryAddition = err != nil
	}
	if err != nil && header.Pages != nil && header.Pages.Cards != nil {
		if batch := header.Pages.Cards.Batch; batch != nil && len(batch.FailedIDs) != 0 {
			// Drop optional hints before losing grouping, progress or cancellation.
			batch.FailedIDs = nil
			err = encode(header)
		}
	}
	if err != nil && header.Pages != nil && (len(header.Pages.Sections) != 0 || len(header.Pages.IndexedSections) != 0) {
		// The complete flat list remains usable without optional grouping.
		header.Pages.Sections, header.Pages.IndexedSections = nil, nil
		// Removing the grouping may leave room for the original action.
		header.Pages.ProviderConnect = restoreConnect
		err = encode(header)
		if err != nil && restoreConnect {
			header.Pages.ProviderConnect = false
			err = encode(header)
		}
	}
	if err != nil && header.Pages != nil && header.Pages.Cards != nil {
		cards := header.Pages.Cards
		if cards.Batch != nil && cards.Batch.State != "empty" && cards.Batch.State != "unavailable" {
			header.Pages.Cards = &cardView{Revision: cards.Revision, Batch: cards.Batch}
		} else {
			header.Pages.Cards = nil
		}
		err = encode(header)
	}
	if err != nil && header.Flags != nil {
		// For large catalogs a report plus permission bits can exceed one
		// line. Send the permission bits with the individual rows instead.
		w.sentList = 0
		return w.streamFrames(version)
	}
	if err != nil && header.Pages != nil && header.Pages.Routing != nil {
		// Reports and confirmation prompts remain usable even when the
		// complete rule editor would exceed the negotiated line bound.
		header.Pages.Routing = nil
		err = encode(header)
	}
	if err != nil {
		return nil, err
	}
	// Resolve every higher-priority fallback before validating ownership.
	// The scratch buffer includes the newline. A lowercase hex mask adds
	// exactly its length plus the field syntax, with no JSON escaping.
	if mask := w.flatPersonal(header.Pages); mask != "" {
		p := header.Pages
		if w.scratch.Len()+len(`,"flat_personal":""`)+len(mask) <= jsonLimit {
			p.FlatPersonal = mask
		} else {
			p.FlatOwn = flatOwnRanges(mask)
		}
		if (p.FlatPersonal != "" || len(p.FlatOwn) != 0) && encode(header) != nil {
			// A fragmented set may exceed the remaining space even as spans.
			p.FlatPersonal, p.FlatOwn = "", nil
			if err := encode(header); err != nil {
				return nil, err
			}
		}
	}
	if retryAddition {
		// A later fallback (notably dropping the grouping) freed space.
		// Recheck the committed result only after reserving all row actions.
		p := header.Pages
		w.importPages(p)
		err = encode(header)
		if err != nil && p.AddFailureDetail != nil {
			p.AddFailureDetail = nil
			err = encode(header)
		}
		if err != nil {
			p.SubscriptionAddFailed, p.SubscriptionAdded, p.PersonalAdded = nil, nil, nil
			if err := encode(header); err != nil {
				return nil, err
			}
		}
	}
	commitLine()
	w.sentList, w.sentLocked, w.sentRows = header.List, locked, rows
	return lines, nil
}

// A renderer can be busy creating its first window when the catalog fills
// an anonymous pipe. Only a multi-line snapshot gets startup slack.
// Bound both inactivity and the total transfer, even for a slow reader.
type profileDelivery struct {
	done     chan error
	progress chan struct{}
	began    time.Time
	lines    int
}

func (d profileDelivery) limit(platform string) time.Duration {
	if d.lines > 1 && platform == "windows" {
		return 2 * timeout
	}
	return timeout
}

func sendProfileFrames(out io.Writer, lines []string) profileDelivery {
	d := profileDelivery{done: make(chan error, 1), began: time.Now(), lines: len(lines)}
	if len(lines) > 1 {
		d.progress = make(chan struct{}, 1)
	}
	go func() {
		for _, line := range lines {
			if len(line) == 0 || len(line) >= jsonLimit {
				d.done <- errProfileList
				return
			}
			n, err := io.WriteString(out, line+"\n")
			if err == nil && n != len(line)+1 {
				err = io.ErrShortWrite
			}
			if err != nil {
				d.done <- err
				return
			}
			select {
			case d.progress <- struct{}{}:
			default:
			}
		}
		d.done <- nil
	}()
	return d
}
