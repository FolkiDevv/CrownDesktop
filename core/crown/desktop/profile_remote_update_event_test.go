package desktop

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"ThroneCore/crown/api"
	"ThroneCore/crown/subscription"
	"ThroneCore/crown/telemetry"
	"ThroneCore/crown/telemetry/remote"
)

func checkStandUpdateRecord(t *testing.T, p *ownerPeer, d changeDelivery, replay bool, actions []string) {
	t.Helper()
	if replay {
		if len(p.updates) != 0 || len(actions) != 0 {
			t.Fatal("replay queued a second update or action")
		}
		return
	}
	want := []string{remote.ActionUpdateSubscription}
	if d.reconnect {
		want = append(want, remote.ActionReconnect)
	}
	if !slices.Equal(actions, want) || len(p.updates) != 1 {
		t.Fatal("wrong action order or number of update events")
	}
	raw := p.updates[0].FieldsJson
	var f updateFields
	if json.Unmarshal([]byte(raw), &f) != nil || f.Trigger != "remote" || f.Duration < 0 || f.Sub != telemetry.SubHash("sub") || strings.Contains(raw, "127.0.0.1") {
		t.Fatal("wrong subscription update envelope")
	}
	if d.updateStatus == 503 {
		if f.Outcome != "fetch_failed" || f.ErrorKind != "http_503" || f.Received != nil || f.Admitted != nil {
			t.Fatal("wrong HTTP failure fields")
		}
	} else if f.Outcome != "ok" || f.Received == nil || *f.Received != 2 || f.Admitted == nil || *f.Admitted != 2 || f.ErrorKind != "" {
		t.Fatal("wrong provider success fields")
	}
	count := 0
	for _, queued := range p.device.Pending(telemetry.MaxEvents, telemetry.MaxBytes) {
		var e struct{ Type, Trigger, Sub, Outcome string }
		if json.Unmarshal(queued.Body, &e) != nil {
			t.Fatal("bad queued event")
		}
		if e.Type == "subscription_update" {
			if e.Trigger != "remote" || e.Sub != f.Sub || e.Outcome != f.Outcome {
				t.Fatal("event was altered in queue")
			}
			count++
		}
	}
	if p.declineUpdate {
		if count != 0 {
			t.Fatal("declined event reached queue")
		}
		t.Log("subscription_update declined once")
		return
	}
	if count != 1 {
		t.Fatal("missing or duplicate queued update")
	}
	t.Logf("subscription_update queued=1 outcome=%s error=%s", f.Outcome, f.ErrorKind)
}

func TestStandUpdateEventFields(t *testing.T) {
	for _, tc := range []struct {
		report        subscription.Report
		outcome, kind string
	}{
		{subscription.Report{Applied: true, Received: 2, Added: []string{"SECRET"}}, "ok", ""},
		{subscription.Report{Notice: subscription.NoticeEmpty}, "empty", ""},
		{subscription.Report{Notice: subscription.NoticeUnsupported, Received: 3}, "filtered_all", ""},
		{subscription.Report{Failure: subscription.FailTimeout}, "fetch_failed", "timeout"},
		{subscription.Report{Failure: subscription.FailWebPage}, "fetch_failed", "web_page"},
		{subscription.Report{Failure: subscription.FailTooLarge}, "fetch_failed", "too_large"},
		{subscription.Report{Failure: subscription.FailStatus, Status: 403}, "fetch_failed", "http_403"},
		{subscription.Report{Failure: subscription.FailRedirect, Status: 302}, "fetch_failed", "other"},
		{subscription.Report{Failure: subscription.FailNetwork}, "fetch_failed", "other"},
	} {
		e := newStandUpdateEvent()
		e.observe(tc.report)
		raw, _ := json.Marshal(e.fields)
		if e.fields.Outcome != tc.outcome || e.fields.ErrorKind != tc.kind || strings.Contains(string(raw), "SECRET") || !validStandUpdate(string(raw)) {
			t.Fatal("invalid update projection")
		}
	}
	e := newStandUpdateEvent()
	e.observe(subscription.Report{Failure: subscription.FailCanceled})
	if e.fields.Outcome != "" {
		t.Fatal("cancelled update was recorded")
	}
}

func TestStandUpdateEventGate(t *testing.T) {
	e := newStandUpdateEvent()
	e.observe(subscription.Report{Failure: subscription.FailStatus, Status: 503})
	raw, _ := json.Marshal(e.fields)
	ok := string(raw)
	accepts := func(s string) bool {
		return telemetryMethods["CrownTelemetryRecord"].accepts(&api.TelemetryRecordRequest{Type: "subscription_update", FieldsJson: s}, &api.TelemetryRecordResponse{})
	}
	if !accepts(ok) {
		t.Fatal("valid synthetic update blocked")
	}
	for _, raw := range []string{"", "{}", ok + " ", ok + ok, ok[:len(ok)-1] + ",\"url\":\"SECRET\"}", ok[:len(ok)-1] + ",\"trigger\":\"remote\"}", strings.Replace(ok, e.fields.Sub, telemetry.SubHash("other"), 1), strings.Replace(ok, "remote", "manual", 1), strings.Replace(ok, "http_503", "http_200", 1), strings.Replace(ok, "http_503", "SECRET", 1), strings.Replace(ok, "fetch_failed", "ok", 1)} {
		if accepts(raw) {
			t.Fatal("accepted a noncanonical, unrelated or unsafe event")
		}
	}
}

func TestStandUpdateRevokedEvent(t *testing.T) {
	w, p := enabledOwner(t, telemetryOwnerDir(t))
	defer closeStandOwner(t, w, p)
	a := w.bindStandApplier().(*standApplier)
	e := newStandUpdateEvent()
	e.observe(subscription.Report{Applied: true, Received: 1})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	a.recordUpdate(ctx, e)
	w.telemetry.SubscriptionsChanged(nil)
	if a.consent.Err() == nil {
		t.Fatal("grant still active")
	}
	a.recordUpdate(t.Context(), e)
	if len(p.updates) != 0 {
		t.Fatal("invalid grant published a subscription event")
	}
}
