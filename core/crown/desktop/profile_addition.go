package desktop

import (
	"crypto/sha256"
	"strconv"
	"time"

	"ThroneCore/crown/desktop/catalog"
	"ThroneCore/crown/desktop/routing"
)

// Private evidence, never a renderer handle. A failed initial download
// refers to the unchanged roster. Only committed additions have a group.
type importAddition struct {
	revision, group int64
	personal        int
	failed          bool
	reason          string
	records         [sha256.Size]byte
}

type subscriptionAddFailedView struct {
	Generation string `json:"generation"`
	Attempt    string `json:"attempt"`
}

// A separate hint keeps the original two-field event readable by older windows.
type addFailureDetailView struct {
	Generation string `json:"generation"`
	Attempt    string `json:"attempt"`
	Reason     string `json:"reason"`
}

type personalAddedView struct {
	Generation string `json:"generation"`
	Servers    int    `json:"servers"`
}

type subscriptionAddedView struct {
	Generation   string  `json:"generation"`
	Sole         bool    `json:"sole"`
	Servers      int     `json:"servers"`
	Countries    int     `json:"countries,omitempty"`
	Host         string  `json:"host,omitempty"`
	Used         *uint64 `json:"used,omitempty"`
	Total        *uint64 `json:"total,omitempty"`
	Expires      string  `json:"expires,omitempty"`
	Auto         bool    `json:"auto,omitempty"`
	RefreshHours int     `json:"refresh_hours,omitempty"`
}

// Project only the approved result into the final catalog packet. A later
// choice, replacement roster or failed verification invalidates the result.
func (w *profileWindow) importPages(p *pagesView) {
	a, r := w.addition, w.batch.roster
	if a == nil || p == nil || p.Experience == nil || r == nil || w.browser.unavailable ||
		w.state.Error != "" || w.importDone != nil || a.revision != w.list.generation || a.revision <= 0 {
		return
	}
	generation := strconv.FormatInt(a.revision, 10)
	if p.Experience.Revision != generation {
		return
	}
	if a.failed {
		if (w.state.Phase == "empty" || w.state.Phase == "ready") && a.records == r.records && w.failedAttempts > 0 {
			attempt := strconv.FormatInt(w.failedAttempts, 10)
			p.SubscriptionAddFailed = &subscriptionAddFailedView{Generation: generation, Attempt: attempt}
			if a.reason != "" {
				p.AddFailureDetail = &addFailureDetailView{Generation: generation, Attempt: attempt, Reason: a.reason}
			}
		}
		return
	}
	if w.state.Phase != "ready" || a.group <= 0 || a.group == w.list.view.State.Registry.Group || w.browser.disabled[a.group] {
		return
	}
	if a.personal > 0 {
		if a.records == r.records && a.personal <= profileMaxRows {
			p.PersonalAdded = &personalAddedView{Generation: generation, Servers: a.personal}
		}
		return
	}
	f := w.lastFetch
	if f == nil || f.origin != confirmedImport || f.revision != a.revision || f.group != a.group || f.records != r.records {
		return
	}
	// The browser omits personal groups. Count even an active subscription
	// with no selectable servers, as OnlySubscription does.
	var source sourceSummary
	sole := true
	for _, item := range w.browser.items {
		if w.browser.disabled[item.group] || item.group == w.list.view.State.Registry.Group {
			continue
		}
		if item.group == a.group {
			source = item
		} else {
			sole = false
		}
	}
	if source.group == 0 || source.notice != "" {
		return
	}
	v := &subscriptionAddedView{Generation: generation, Sole: sole, Host: source.host}
	// Match ServerList even when optional page sections exceed the line limit.
	// Whitelist servers contribute to the total but have no country row.
	countries := make(map[string]bool)
	for _, s := range w.list.view.Servers.Subscriptions {
		if s.Group != a.group {
			continue
		}
		v.Servers++
		if s.Whitelist {
			continue
		}
		if code := catalog.Country("", s.Country); code != "" {
			countries[code] = true
		}
	}
	if v.Servers == 0 || v.Servers > profileMaxRows {
		return
	}
	v.Countries = len(countries)
	if source.hasQuota {
		v.Used, v.Total = &source.used, &source.total
	}
	if source.expiry > 0 {
		v.Expires = sourceTime(time.Unix(source.expiry, 0))
	}
	v.Auto = w.list.view.Selection.Stored.Kind == routing.ChoiceAuto && w.list.view.Selection.Lost == ""
	// Use the actual deadline, including provider overrides and global Off.
	for _, d := range w.deadlines {
		if d.source.id == a.group && w.refreshInterval() > 0 {
			interval := d.at.Sub(source.updated)
			if interval > 0 && interval <= 8784*time.Hour && interval%time.Hour == 0 {
				v.RefreshHours = int(interval / time.Hour)
			}
			break
		}
	}
	p.SubscriptionAdded = v
}
