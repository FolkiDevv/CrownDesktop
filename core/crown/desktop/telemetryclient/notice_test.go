package telemetryclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"ThroneCore/crown/api"
	desktop "ThroneCore/crown/desktop/telemetry"
	"ThroneCore/crown/telemetry"
	"ThroneCore/crown/telemetry/remote"
	"google.golang.org/protobuf/proto"
)

// Drive the enabled poll synchronously, including delivery while an old
// history response is returning. No ticker or live transport is involved.
func noticeClient(t *testing.T) (*Client, func([]*api.TelemetryRemoteHistoryEntry, error, func())) {
	t.Helper()
	c := newClient(t.Context(), Options{}, telemetry.Config{})
	t.Cleanup(c.Close)
	c.view = mode("enabled")
	var rows []*api.TelemetryRemoteHistoryEntry
	var failure error
	var duringRead func()
	c.core = &core{call: func(_ context.Context, method string, _, out proto.Message) error {
		switch method {
		case "CrownTelemetryStatus":
			out.(*api.TelemetryStatus).Enabled = true
			return nil
		case "CrownTelemetryRemoteHistory":
			if duringRead != nil {
				duringRead()
			}
			out.(*api.TelemetryRemoteHistory).Entries = rows
			return failure
		default:
			t.Fatalf("unexpected call %s", method)
			return nil
		}
	}}
	poll := func(next []*api.TelemetryRemoteHistoryEntry, err error, hook func()) {
		rows, failure, duringRead = next, err, hook
		c.read(change{subs: []telemetry.Subscription{own}}, config().DomainHashes, nil)
	}
	poll(nil, nil, nil)
	if c.RemoteConsent() == nil || len(c.changed) != 1 {
		t.Fatal("missing initial consent")
	}
	<-c.changed
	return c, poll
}

func TestRemoteNoticePrivacy(t *testing.T) {
	c, poll := noticeClient(t)
	consent := c.RemoteConsent()
	n := desktop.Notice{ChangeID: "SECRET-ID", Status: remote.StatusPartiallySkipped,
		Settings: json.RawMessage(`{"remote_dns":"https://SECRET.dns.nextdns.io/id","unknown":"SECRET","mtu":1390}`),
		Actions:  []remote.Action{{Action: remote.ActionSelectServer, Server: &remote.Server{Name: "East\n\u202e island"}}, {Action: remote.ActionReconnect}},
		Skipped:  []string{"mtu:SECRET", "reconnect:service_off"}}
	row := &api.TelemetryRemoteHistoryEntry{ChangeId: n.ChangeID, ReceivedT: 1000, LogId: "SECRET"}
	poll([]*api.TelemetryRemoteHistoryEntry{row}, nil, nil)
	if len(c.changed) != 1 {
		t.Fatal("missing history update")
	}
	<-c.changed
	c.RemoteNotice(consent, n, true)
	v := c.View()
	entry := noticeEntry(n)
	if v.Alert == nil || v.Alert.Seq != 1 || v.Alert.Entry == nil || v.Alert.Entry.Status != n.Status || entry == nil || len(entry.Lines) != 4 {
		t.Fatal("wrong notice projection")
	}
	if len(c.changed) != 1 || len(c.refresh) != 1 {
		t.Fatal("missing notice signal")
	}
	<-c.changed
	<-c.refresh
	n.Settings[0] = '!'
	n.Actions[0].Server.Name = "SECRET"
	n.Skipped[0] = "mtu:not_remote"
	lines := entry.Lines
	if lines[0].After != "https://dns.nextdns.io" || lines[1].After != "East island" || lines[2].Skipped != "service_off" || lines[3].Skipped != "unavailable" {
		t.Fatal("wrong masking")
	}
	raw, err := json.Marshal(v)
	if err != nil || strings.Contains(string(raw), "SECRET") || !strings.Contains(string(raw), `"alert":{"seq":1,"entry":{"status":"partially_skipped"}}`) {
		t.Fatal("private fields crossed IPC or missing alert")
	}
	c.RemoteNotice(consent, n, true)
	poll([]*api.TelemetryRemoteHistoryEntry{row}, nil, nil)
	if c.View().Alert != v.Alert || len(c.changed) != 0 || len(c.refresh) != 0 {
		t.Fatal("duplicate woke UI or replaced notice")
	}
}

func TestRemoteNoticeQuiet(t *testing.T) {
	c, _ := noticeClient(t)
	consent := c.RemoteConsent()
	for i, actions := range [][]remote.Action{
		{{Action: remote.ActionSendLog}},
		{{Action: remote.ActionUpdateSubscription}},
		{{Action: remote.ActionUpdateSubscription}, {Action: remote.ActionSendLog}},
		{{Action: remote.ActionReconnect}},
	} {
		n := desktop.Notice{ChangeID: fmt.Sprint(i), Status: remote.StatusApplied, Actions: actions}
		c.RemoteNotice(consent, n, i < 3)
		if c.View().Alert != nil || len(c.changed) != 0 || len(c.refresh) != 1 {
			t.Fatal("quiet notice published or missing refresh", i)
		}
		<-c.refresh
		c.RemoteNotice(consent, n, true)
		if c.View().Alert != nil || len(c.changed) != 0 || len(c.refresh) != 0 {
			t.Fatal("repeat escaped suppression")
		}
	}
	n := desktop.Notice{ChangeID: "visible", Status: remote.StatusApplied, Actions: []remote.Action{{Action: remote.ActionReconnect}}}
	c.RemoteNotice(consent, n, true)
	first := c.View().Alert
	if first == nil || first.Seq != 1 {
		t.Fatal("quiet notifications consumed sequence")
	}
	n.ChangeID, n.Actions = "silent", []remote.Action{{Action: remote.ActionSendLog}}
	c.RemoteNotice(consent, n, true)
	c.Command("telemetryhistory", json.RawMessage("true"))
	if c.View().Alert != first {
		t.Fatal("quiet update or invalid open dismissed the alert")
	}
}

func TestRemoteNoticeHistoryTarget(t *testing.T) {
	c, poll := noticeClient(t)
	consent := c.RemoteConsent()
	notice := desktop.Notice{ChangeID: "target", Status: remote.StatusApplied, Settings: json.RawMessage(`{"sub_auto_update":-120}`)}
	newer := &api.TelemetryRemoteHistoryEntry{ChangeId: "newer", Status: remote.StatusApplied, SettingsJson: `{"mtu":1390}`}
	target := &api.TelemetryRemoteHistoryEntry{ChangeId: notice.ChangeID, Status: remote.StatusApplied, SettingsJson: string(notice.Settings)}
	poll([]*api.TelemetryRemoteHistoryEntry{newer}, nil, func() { c.RemoteNotice(consent, notice, true) })
	alert := c.View().Alert
	entry := noticeEntry(notice)
	if alert == nil || alert.Entry == nil || alert.Entry.Status != notice.Status || entry == nil || len(entry.Lines) != 1 || entry.Lines[0].After != "0" {
		t.Fatal("disabled schedule not projected")
	}
	poll(nil, errors.New("private history failure"), nil)
	if v := c.View(); !v.HistoryError || v.Alert != alert {
		t.Fatal("history error lost alert")
	}
	c.Command("telemetryhistory", nil)
	if v := c.View(); v.Alert != nil || v.Entry != nil {
		t.Fatal("opening empty history did not consume alert")
	}
	check := func(position int, value string) {
		t.Helper()
		v := c.View()
		if v.Position != position || v.Entry == nil || len(v.Entry.Lines) != 1 || v.Entry.Lines[0].After != value || v.Alert != nil {
			t.Fatalf("expected page %d, got %d", position, v.Position)
		}
	}
	poll([]*api.TelemetryRemoteHistoryEntry{newer}, nil, nil)
	if v := c.View(); v.Entry != nil || v.Position != 0 || v.Count != 1 {
		t.Fatal("stale history showed an unrelated row")
	}
	poll([]*api.TelemetryRemoteHistoryEntry{newer, target}, nil, nil)
	check(2, "0")
	latest := &api.TelemetryRemoteHistoryEntry{ChangeId: "latest", Status: remote.StatusApplied, SettingsJson: `{"mtu":1420}`}
	rows := []*api.TelemetryRemoteHistoryEntry{latest, newer, target}
	poll(rows, nil, nil)
	check(3, "0")
	c.RemoteNotice(consent, notice, true)
	check(3, "0")
	c.Command("telemetryprev", nil)
	poll(rows, nil, nil)
	check(2, "1390")
	c.Command("telemetryhistory", nil)
	check(1, "1420")
	c.RemoteNotice(consent, desktop.Notice{ChangeID: "newer", Status: remote.StatusApplied, Settings: json.RawMessage(newer.SettingsJson)}, true)
	c.Command("telemetryhistory", nil)
	check(2, "1390")
	c.RemoteNotice(consent, desktop.Notice{ChangeID: "missing", Status: remote.StatusApplied, Settings: notice.Settings}, true)
	c.Command("telemetryhistory", nil)
	if v := c.View(); v.Entry != nil || v.Position != 0 || v.Count != 3 {
		t.Fatal("opening a missing notification left an unrelated page visible")
	}
	c.Command("telemetrynext", nil)
	poll(rows, nil, nil)
	check(1, "1420")
	for _, bad := range []string{"-29", "-10081", "-30.5"} {
		if setting("sub_auto_update", json.RawMessage(bad)) != "" {
			t.Fatal("invalid disabled interval")
		}
	}
}

func TestRemoteNoticeRevocation(t *testing.T) {
	c := (&stand{}).start(t, own)
	waitFor(t, c, func(v View) bool { return v.Runner })
	old := c.RemoteConsent()
	n := desktop.Notice{ChangeID: "first", Status: remote.StatusApplied, Actions: []remote.Action{{Action: remote.ActionReconnect}}}
	c.RemoteNotice(nil, n, true)
	c.RemoteNotice(context.Background(), n, true)
	if c.View().Alert != nil {
		t.Fatal("foreign consent accepted")
	}
	c.RemoteNotice(old, n, true)
	first := c.View().Alert
	if first == nil || first.Seq < 1 {
		t.Fatal("missing initial alert")
	}
	c.SubscriptionsChanged(nil)
	if c.View().Alert != nil || c.RemoteConsent() != nil {
		t.Fatal("alert survived revocation")
	}
	c.SubscriptionsChanged([]telemetry.Subscription{own})
	waitFor(t, c, func(v View) bool { return v.Runner })
	n.ChangeID = "next"
	c.RemoteNotice(old, n, true)
	if c.View().Alert != nil {
		t.Fatal("old notice followed rejoin")
	}
	c.RemoteNotice(c.RemoteConsent(), n, true)
	if next := c.View().Alert; next == nil || next.Seq != first.Seq+1 {
		t.Fatal("sequence restarted on rejoin")
	}
	c.Command("telemetryhistory", nil)
	c.SubscriptionsChanged([]telemetry.Subscription{foreign})
	waitFor(t, c, func(v View) bool { return v.Mode == "farewell" })
	c.RemoteNotice(old, n, true)
	if c.View().Alert != nil {
		t.Fatal("alert survived withdrawal")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.historyTarget != "" || c.alertID != "" || len(c.noticeIDs) != 0 {
		t.Fatal("private identifiers retained after reset")
	}
}

func TestRemoteNoticeBound(t *testing.T) {
	c, _ := noticeClient(t)
	consent := c.RemoteConsent()
	n := desktop.Notice{Status: remote.StatusApplied, Actions: []remote.Action{{Action: remote.ActionReconnect}}}
	for i := range remote.MaxRows {
		n.ChangeID = fmt.Sprint(i)
		c.RemoteNotice(consent, n, true)
	}
	n.ChangeID = "0"
	c.RemoteNotice(consent, n, true)
	if len(c.noticeIDs) != remote.MaxRows || c.View().Alert.Seq != remote.MaxRows {
		t.Fatal("duplicate inside history bound")
	}
	n.ChangeID = "overflow"
	c.RemoteNotice(consent, n, true)
	n.ChangeID = "0"
	c.RemoteNotice(consent, n, true)
	if len(c.noticeIDs) != remote.MaxRows || c.View().Alert.Seq != remote.MaxRows+2 {
		t.Fatal("bounded notice window did not advance")
	}
}
