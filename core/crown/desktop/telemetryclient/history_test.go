package telemetryclient

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ThroneCore/crown/api"
	"ThroneCore/crown/telemetry"
	"ThroneCore/crown/telemetry/remote"
	"google.golang.org/protobuf/proto"
)

func TestHistoryProjectionAndPagingWhileOff(t *testing.T) {
	s := stand{history: []*api.TelemetryRemoteHistoryEntry{
		{Status: "partially_skipped", ChangeId: "SECRET", LogId: "SECRET", ReceivedT: 1000, SettingsJson: `[{"key":"remote_dns","before":"https://SECRET.dns.nextdns.io/id","after":"https://dns.invalid/key?x=SECRET,SECRET"},{"key":"vpn_ipv6","before":true,"after":false},{"key":"mtu","after":1400},{"key":"SECRET","after":"SECRET"}]`,
			ActionsJson: `[{"action":"select_server","server":{"name":"East\n\u202e island"}},{"action":"reconnect"},{"action":"SECRET"}]`,
			Skipped:     []string{"mtu:SECRET", "reconnect:service_off"}},
		{Status: "applied", SettingsJson: `{"traffic_mode":"smart","direct_dns":"https://x:SECRET@dns.invalid","sub_auto_update":30}`},
		{Status: "rejected", SettingsJson: `{"mtu":1350}`, ActionsJson: `[{"action":"send_log"}]`},
	}}
	c := s.start(t, foreign)
	waitFor(t, c, func(v View) bool { return v.Mode == "off" && v.Count == 3 })
	c.Command("telemetryhistory", nil)
	v := c.View()
	if v.Entry == nil || len(v.Entry.Lines) != 5 {
		t.Fatalf("bad entry %+v", v.Entry)
	}
	lines := v.Entry.Lines
	if lines[0].Before != "https://dns.nextdns.io" || lines[0].After != "https://dns.invalid" || lines[1].After != "false" || lines[2].After != "East island" || lines[3].Skipped != "service_off" || lines[4].Skipped != "unavailable" {
		t.Error(lines)
	}
	raw, _ := json.Marshal(v)
	if strings.Contains(string(raw), "SECRET") {
		t.Fatal("private history data in IPC")
	}
	c.Command("telemetrynext", nil)
	v = c.View()
	if len(v.Entry.Lines) != 2 || v.Entry.Lines[0].After != "smart" || v.Entry.Lines[1].After != "30" {
		t.Error(v.Entry)
	}
	c.Command("telemetrynext", nil)
	c.Command("telemetrynext", nil)
	if v = c.View(); v.Position != 3 || len(v.Entry.Lines) != 0 {
		t.Error("rejected details or pagination overflow")
	}
	c.Command("telemetryprev", nil)
	if c.View().Position != 2 {
		t.Error("wrong position")
	}
}

func TestLastNumberForgetsOnlyAfterContinuousOff(t *testing.T) {
	r := receiptState{last: Receipt{Number: "K7F2", At: 1234}}
	start := time.Now()
	for i, mode := range []string{"off", "off", "off", "off", "unavailable", "off", "off", "farewell", "off", "off", "off", "off"} {
		if r.observe(mode, start.Add(time.Duration(i)*5*time.Second)) {
			t.Fatal("forgot across restart")
		}
	}
	for i := 0; i <= 6; i++ {
		if r.observe("off", start.Add(2*time.Minute+time.Duration(i)*5*time.Second)) != (i == 6) {
			t.Fatal("off interval", i)
		}
	}
	if r.last != (Receipt{}) {
		t.Fatal("number retained")
	}
}

// Drive real reads synchronously with a stable off status. No device change,
// persistence transition, ticker or sender is involved.
func TestHistoryFirstRead(t *testing.T) {
	c := newClient(t.Context(), Options{}, telemetry.Config{})
	defer c.Close()
	c.view = mode("off")
	var rows []*api.TelemetryRemoteHistoryEntry
	var failure error
	var duringRead func()
	c.core = &core{call: func(_ context.Context, method string, _, out proto.Message) error {
		switch method {
		case "CrownTelemetryStatus":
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
	check := func(count, pos int, failed bool) {
		t.Helper()
		v := c.View()
		if v.Count != count || v.Position != pos || (v.Entry != nil) != (pos > 0) || v.HistoryError != failed {
			t.Fatalf("count=%d position=%d entry=%t failed=%t", v.Count, v.Position, v.Entry != nil, v.HistoryError)
		}
	}
	poll := func() {
		t.Helper()
		c.read(change{}, nil, nil)
		if len(c.refresh) != 0 {
			t.Fatal("read requested another refresh")
		}
	}
	open := func() {
		t.Helper()
		c.Command("telemetryhistory", nil)
		select {
		case <-c.refresh:
		default:
			t.Fatal("missing history refresh")
		}
	}
	row := &api.TelemetryRemoteHistoryEntry{Status: "applied", SettingsJson: `{"mtu":1390}`}
	rows = []*api.TelemetryRemoteHistoryEntry{row}
	poll()
	check(1, 0, false)
	rows = nil
	poll()
	open()
	check(0, 0, false)
	rows = []*api.TelemetryRemoteHistoryEntry{row}
	poll()
	check(1, 1, false)
	if lines := c.View().Entry.Lines; len(lines) != 1 || lines[0].After != "1390" {
		t.Fatal("missing first row contents")
	}
	rows = nil
	poll()
	check(0, 0, false)
	rows = []*api.TelemetryRemoteHistoryEntry{row}
	failure = errors.New("private read failure")
	poll()
	check(0, 0, true)
	failure = nil
	poll()
	check(1, 1, false)
	for len(rows) <= remote.MaxRows {
		rows = append(rows, row)
	}
	poll()
	c.Command("telemetrynext", nil)
	poll()
	check(remote.MaxRows, 2, false)
	select {
	case <-c.Changed():
	default:
		t.Fatal("missing page update")
	}
	poll()
	if len(c.changed) != 0 {
		t.Fatal("unchanged page woke the UI")
	}
	rows = rows[:1]
	poll()
	check(1, 1, false)
	rows = nil
	poll()
	open()
	rows = []*api.TelemetryRemoteHistoryEntry{row}
	duringRead = func() { c.SubscriptionsChanged([]telemetry.Subscription{own}) }
	poll()
	check(0, 0, false)
}

func TestHistoryConsentLoss(t *testing.T) {
	var revoked atomic.Bool
	s := stand{
		history: []*api.TelemetryRemoteHistoryEntry{{Status: "applied"}},
		status:  func(v *api.TelemetryStatus) { v.Enabled = !revoked.Load() },
	}
	c := s.start(t, own)
	waitFor(t, c, func(v View) bool { return v.Mode == "enabled" && v.Count == 1 })
	c.Command("telemetryhistory", nil)
	if c.View().Entry == nil {
		t.Fatal("empty initial page")
	}
	c.SubscriptionsChanged([]telemetry.Subscription{{URL: own.URL, HWID: "SYNTHETIC00002"}})
	v := waitFor(t, c, func(v View) bool { return v.Mode == "enabled" && v.Count == 1 })
	if v.Position != 0 || v.Entry != nil {
		t.Fatal("open page followed replacement identity")
	}
	c.Command("telemetrynext", nil)
	c.Command("telemetryprev", nil)
	if c.View().Entry != nil {
		t.Error("navigation opened private history")
	}
	c.Command("telemetryhistory", nil)
	revoked.Store(true)
	c.Command("telemetryrefresh", nil)
	waitFor(t, c, func(v View) bool { return v.Mode == "blocked" })
	c.Command("telemetrynext", nil)
	c.Command("telemetryhistory", nil)
	if v := c.View(); v.Entry != nil || v.Position != 0 || v.Count != 0 {
		t.Fatal("open page followed lost consent")
	}
}
