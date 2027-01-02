package desktop

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"slices"
	"strconv"
	"strings"
)

// The private store and scheduler both use whole hours. Qt's upper bound
// is 525600 minutes. Zero inherits the provider interval, then the global
// setting. A disabled global timer stays disabled.
const maxParameterHours = 525600 / 60

type parameterEdit struct {
	Token string `json:"token"`
	Mode  string `json:"agent_mode"`
	Agent string `json:"agent"`
	Hours int    `json:"interval_hours"`
}

func (e *parameterEdit) decode(raw json.RawMessage) bool {
	var fields map[string]json.RawMessage
	if jsonv2.Unmarshal(raw, &fields) != nil || len(fields) != 4 ||
		jsonv2.Unmarshal(raw, e, jsonv2.RejectUnknownMembers(true)) != nil {
		return false
	}
	for _, key := range []string{"token", "agent_mode", "agent", "interval_hours"} {
		if len(fields[key]) == 0 || string(fields[key]) == "null" {
			return false
		}
	}
	return string(fields["interval_hours"]) == strconv.Itoa(e.Hours) && e.valid()
}

func (e parameterEdit) valid() bool {
	if len(e.Token) != 32 || strings.Trim(e.Token, "0123456789abcdef") != "" || e.Hours < 0 || e.Hours > maxParameterHours {
		return false
	}
	switch e.Mode {
	case "keep", "inherit":
		return e.Agent == ""
	case "set":
		return requestValue(e.Agent)
	}
	return false
}

type parameterView struct {
	Token    string `json:"token"`
	Custom   bool   `json:"custom_agent"`
	Hours    int    `json:"interval_hours"`
	Provider int    `json:"provider_hours"`
}
type parameterResult struct {
	Token  string `json:"token"`
	Status string `json:"status"`
	group  int64
}
type parameterOffer struct {
	view   parameterView
	source *sourceView
	roster *refreshRoster
}

// Never retain a User-Agent, URL or identity in a renderer offer. The
// source pointer expires on pagination, hide, refresh or renderer restart.
func (w *profileWindow) parameterTarget(v *sourceView) bool {
	b, r := &w.browser, w.batch.roster
	if v == nil || v != b.offer || v.Action != "refresh" || v.revision != w.list.generation ||
		!w.canToggleSource(v.ID) || b.removal != nil || b.unavailable || b.disabled == nil || b.disabled[v.group] ||
		b.index < 0 || b.index >= len(b.items) || b.items[b.index].group != v.group ||
		r == nil || !slices.Contains(r.ids, v.group) || w.batch.confirmed != nil || w.finished != nil ||
		w.routeJob != nil || w.traffic != nil || w.startupPending || w.startupDone != nil || w.startupState.Connect ||
		w.protectionPending || w.restoring || w.savedBlocked != nil || w.question != 0 || w.queue != nil && w.queue.Len() != 0 ||
		w.preferences.written != nil || w.preferences.reschedule || w.source.library.telemetryStand != nil || w.stand != nil {
		return false
	}
	_, ok := r.parameters[v.group]
	return ok && (w.state.Phase == "ready" || w.state.Phase == "failed" || w.state.Phase == "empty")
}

func (w *profileWindow) parameterPages(v *sourceView, p *pagesView) {
	b := &w.browser
	if v == nil || b.result != nil && b.result.group != v.group {
		b.result = nil
	}
	p.ParameterResult = b.result
	if !w.parameterTarget(v) {
		b.parameters = nil
		return
	}
	if b.parameters == nil || b.parameters.source != v || b.parameters.roster != w.batch.roster {
		r := w.batch.roster
		view := r.parameters[v.group]
		view.Token = batchHandle() + batchHandle()
		b.parameters = &parameterOffer{view, v, r}
	}
	p.Parameters = &b.parameters.view
}

func (w *profileWindow) saveParameters(ctx context.Context, e parameterEdit) {
	b := &w.browser
	offer := b.parameters
	if offer == nil || offer.view.Token != e.Token || !e.valid() || ctx.Err() != nil {
		return
	}
	b.parameters = nil
	if offer.roster != w.batch.roster || !w.parameterTarget(offer.source) {
		return
	}
	result := &parameterResult{Token: e.Token, Status: "saving", group: offer.source.group}
	b.result = result
	src, prior := w.source, w.list
	op, cancel := context.WithCancel(ctx)
	done := make(chan choiceResult, 1)
	w.choiceDone, w.cancelChoice = done, cancel
	go func() {
		next, err := src.writeParameters(op, prior, offer, e)
		done <- choiceResult{list: next, err: err, parameters: result, sourcesChanged: err == nil}
	}()
}

// Apply a committed write even if the submitting renderer has gone away.
// Only the original browser session can see the completion.
func (w *profileWindow) finishParameters(r choiceResult) {
	if w.browser.result == r.parameters {
		result := *r.parameters
		result.Status = "failed"
		if r.err == nil {
			result.Status = "saved"
		}
		w.browser.result = &result
	}
	if r.err == nil {
		// A settings change is not a fetch. No prior request can attest to the
		// edited headers. Retire even a pending peer before rebuilding the roster.
		w.retireTelemetryPeer()
		w.lastFetch = nil
		w.refresh, w.due = nil, 0
	}
}
