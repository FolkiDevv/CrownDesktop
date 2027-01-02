package desktop

import (
	"context"
	"time"

	"ThroneCore/crown/subscription"
)

// Only display data from committed subscription records. Never retain the
// raw document, provider links, device identity, or provider-supplied prose.
type sourceSummary struct {
	group       int64
	host        string
	records     int
	updated     time.Time
	expiry      int64
	used, total uint64
	hasQuota    bool
	notice      string
}

type sourceView struct {
	revision int64
	group    int64
	Host     string  `json:"host,omitempty"`
	Records  int     `json:"records,omitempty"`
	Updated  string  `json:"updated,omitempty"`
	Expires  string  `json:"expires,omitempty"`
	Used     *uint64 `json:"used,omitempty"`
	Total    uint64  `json:"total,omitempty"`
	Notice   string  `json:"notice,omitempty"`
	ID       int64   `json:"id"`
	Position int     `json:"position"`
	Count    int     `json:"count"`
	Action   string  `json:"action"`
}

type sourceBrowser struct {
	frameTime     time.Time
	planClock     *time.Timer
	planDue       <-chan time.Time
	planScheduled bool
	parameters    *parameterOffer
	result        *parameterResult
	removal       *providerPrompt
	disabled      map[int64]bool
	items         []sourceSummary
	index         int
	open          bool
	nonce         int64
	offer         *sourceView
	running       int64
	stopping      bool
	outcome       string
	unavailable   bool
}

const planWarningPeriod = 72 * time.Hour

func (s sourceSummary) expiryNotice(now time.Time) string {
	switch {
	case s.expiry <= 0:
		return ""
	case s.expiry <= now.Unix():
		return "expired"
	case s.expiry <= now.Add(planWarningPeriod).Unix():
		return "expiring"
	}
	return ""
}

func (s sourceSummary) trafficNotice() string {
	if !s.hasQuota || s.total == 0 {
		return ""
	}
	if s.used >= s.total {
		return "exhausted"
	}
	// Strictly under 10%, without rounding or multiplying large counters.
	if left := s.total - s.used; left < 1<<30 || left <= (s.total-1)/10 {
		return "low"
	}
	return ""
}

// Display only. The committed refresh result remains available to the
// importer and scheduler independently of the current time and traffic.
func (s sourceSummary) planNotice(now time.Time) string {
	expiry, traffic := s.expiryNotice(now), s.trafficNotice()
	switch {
	case expiry == "expired":
		return expiry
	case traffic == "exhausted":
		return traffic
	case s.notice != "":
		return s.notice
	case expiry != "":
		return expiry
	}
	return traffic
}

// Only the first transition that can change a visible notice matters.
// A failed refresh or exhausted quota masks the 72-hour warning.
func (b *sourceBrowser) nextPlanNotice(now time.Time) time.Time {
	var next time.Time
	if b.unavailable {
		return next
	}
	for _, s := range b.items {
		if b.disabled[s.group] || s.expiry <= 0 || s.expiry <= now.Unix() {
			continue
		}
		at := time.Unix(s.expiry, 0)
		if !at.After(now) {
			continue // outside the range representable by time.Time
		}
		if soon := at.Add(-planWarningPeriod); soon.After(now) && s.notice == "" && s.trafficNotice() != "exhausted" {
			at = soon
		}
		if next.IsZero() || at.Before(next) {
			next = at
		}
	}
	return next
}

func (b *sourceBrowser) stopPlanTimer() {
	if b.planDue != nil {
		b.planClock.Stop()
		b.planDue = nil
	}
	b.planScheduled = false
}

// Cache the absence of a deadline too. Ordinary input, game and status
// events must neither scan the provider list nor restart the timer.
func (b *sourceBrowser) planTimer(visible bool, now time.Time) <-chan time.Time {
	if !visible {
		b.stopPlanTimer()
	} else if !b.planScheduled {
		b.planScheduled = true
		if at := b.nextPlanNotice(now); !at.IsZero() {
			if b.planClock == nil {
				b.planClock = time.NewTimer(at.Sub(now))
			} else {
				b.planClock.Reset(at.Sub(now))
			}
			b.planDue = b.planClock.C
		}
	}
	return b.planDue
}

func (b *sourceBrowser) planNow() time.Time {
	if !b.frameTime.IsZero() {
		return b.frameTime
	}
	return time.Now()
}

func sourceTime(t time.Time) string {
	t = t.UTC()
	if t.IsZero() || t.Year() < 1 || t.Year() > 9999 {
		return ""
	}
	return t.Format("2006-01-02 15:04")
}

// validLibrary already checked the ASCII hostname against Preview(URL).
// Apply the same bounded display contract as the renderer, even for an
// escaped whitespace character in an IPv6 zone.
func sourceHost(s string) string {
	if len(s) > 255 {
		return ""
	}
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c <= ' ', c >= 127, c == '/', c == '?', c == '#', c == '@':
			return ""
		}
	}
	return s
}

func summarizeSource(g *subscription.Group) sourceSummary {
	x := sourceSummary{group: g.ID, records: len(g.Records), updated: g.UpdatedAt, expiry: g.Info.Expire}
	x.host = sourceHost(g.Host)
	if g.Info.HasQuota && g.Info.Upload >= 0 && g.Info.Download >= 0 && g.Info.Total >= 0 {
		x.used = uint64(g.Info.Upload) + uint64(g.Info.Download)
		x.hasQuota = true
		x.total = uint64(g.Info.Total)
	}
	switch g.Notice {
	case subscription.NoticeDeviceBlocked:
		x.notice = "deviceblocked"
	case subscription.NoticeDeviceRequired:
		x.notice = "devicerequired"
	case subscription.NoticeDeviceLimit:
		x.notice = "limit"
	case subscription.NoticePlaceholders:
		x.notice = "placeholders"
	case subscription.NoticeUnsupported:
		x.notice = "unsupported"
	case subscription.NoticeFetchFailed:
		switch g.Failure {
		case subscription.FailTimeout:
			x.notice = "timeout"
		case subscription.FailIncomplete:
			x.notice = "incomplete"
		default:
			x.notice = "failed"
		}
	case subscription.NoticeEmpty:
		x.notice = "empty"
	case "":
	default:
		x.notice = "failed"
	}
	return x
}

// Refresh the cache while the scheduler already has the records decoded.
// Navigation never needs to open SQLite or send a whole group list over IPC.
func (b *sourceBrowser) replace(groups []subscription.Group) {
	b.stopPlanTimer()
	var selected int64
	if b.index < len(b.items) {
		selected = b.items[b.index].group
	}
	b.offer, b.index, b.outcome, b.unavailable = nil, 0, "", false
	if cap(b.items) < len(groups) || cap(b.items) > 2*len(groups) {
		b.items = make([]sourceSummary, 0, len(groups))
	} else {
		clear(b.items)
		b.items = b.items[:0]
	}
	for i := range groups {
		g := &groups[i]
		if g.Own {
			continue
		}
		if g.ID == selected {
			b.index = len(b.items)
		}
		b.items = append(b.items, summarizeSource(g))
	}
}

func (b *sourceBrowser) close() {
	b.open = false
	b.offer = nil
	b.parameters = nil
	b.result = nil
}

func (w *profileWindow) sourceAction() string {
	b := &w.browser
	switch {
	case b.unavailable:
		return "unavailable"
	case len(b.items) == 0:
		return "none"
	case b.running != 0 && b.stopping:
		return "stopping"
	case b.running != 0:
		return "running"
	case w.lockedRows() || w.choiceDone != nil || b.items[b.index].host == "" || b.disabled[b.items[b.index].group]:
		return "blocked"
	default:
		return "refresh"
	}
}

func (w *profileWindow) sourceView() *sourceView {
	return w.sourceViewAt(w.browser.planNow())
}

func (w *profileWindow) sourceViewAt(now time.Time) *sourceView {
	b := &w.browser
	if !b.open || !w.state.Visible || w.pending != nil {
		b.offer = nil
		return nil
	}
	action := w.sourceAction()
	if b.offer == nil || b.offer.Action != action || b.offer.revision != w.list.generation {
		b.nonce++
		v := &sourceView{revision: w.list.generation, ID: b.nonce, Action: action, Count: len(b.items)}
		if v.Count > 0 {
			v.Position = b.index + 1
			x := b.items[b.index]
			v.group, v.Host, v.Records = x.group, x.host, x.records
			v.Updated = sourceTime(x.updated)
			if x.expiry > 0 {
				v.Expires = sourceTime(time.Unix(x.expiry, 0))
			}
			if x.hasQuota {
				used := x.used
				v.Used, v.Total = &used, x.total
			}
		}
		b.offer = v
	}
	// A clock transition changes only the message. Keep the same offer
	// and ID so an outstanding action still targets the displayed source.
	if b.offer.Count > 0 {
		notice := b.items[b.index].planNotice(now)
		if notice == "" || b.outcome != "" && b.outcome != "updated" {
			notice = b.outcome
		}
		b.offer.Notice = notice
	}
	return b.offer
}

// The renderer can only operate on the displayed page. A late click cannot
// select by URL, refresh another source, or cancel an unrelated import.
func (w *profileWindow) browse(ctx context.Context, action string, id int64) {
	b := &w.browser
	if w.source.library == nil || !w.state.Visible || w.pending != nil {
		return
	}
	if w.batch.confirmed != nil {
		return
	}
	if action == "sources" {
		b.open = true
		return
	}
	v := b.offer
	if !b.open || v == nil || id <= 0 || v.ID != id || v.Action != w.sourceAction() {
		return
	}
	switch action {
	case "closesources":
		b.close()
	case "cancelrefresh":
		if v.Action == "running" && w.importCancel != nil {
			b.stopping = true
			w.state.Phase = "stopping"
			w.importCancel()
		}
	case "refreshsource":
		if v.Action != "refresh" || v.group <= 0 || w.cancel != nil || w.importDone != nil {
			return
		}
		b.result = nil
		b.running, b.outcome = v.group, ""
		w.beginImport(ctx, subscription.Plan{}, v.group)
	case "prevsource", "nextsource":
		if b.running != 0 {
			return
		}
		if action == "prevsource" && b.index > 0 {
			b.index--
		} else if action == "nextsource" && b.index+1 < len(b.items) {
			b.index++
		} else {
			return
		}
		b.outcome = ""
		b.result = nil
	default:
		return
	}
	b.offer = nil
}
