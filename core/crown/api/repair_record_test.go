package api_test

import (
	"context"
	"encoding/json"
	"maps"
	"strings"
	"testing"

	"ThroneCore/crown/api"
	"ThroneCore/crown/telemetry"
	"ThroneCore/crown/telemetry/logs"
)

// CrownRepairRecordRun (#109): a run's results through the core's socket leave one repair_run in the queue, with the
// core's verdict, own servers by name and nothing of the foreign ones.

const (
	ownSub     = "https://example.org/api/sub/Ab12Cd34"
	foreignSub = "https://foreign.example.net/sub/zz"
)

func recordRunRequest(subscriptions ...string) *api.RepairRecordRunRequest {
	return &api.RepairRecordRunRequest{
		Trigger: "user",
		Results: []*api.RepairStepResult{
			{Step: "internet", Status: "ok", Values: map[string]int64{"reached": 3, "asked": 3}},
			{Step: "subscription", Status: "ok", Values: map[string]int64{"days_left": 12}},
			{
				Step: "servers", Status: "fixed", Findings: []string{"current_server_down"}, Fix: "switched_server",
				FixChange: &api.RepairFixChange{Setting: "server", Before: "22", After: "11"},
				Note:      "connect to 203.0.113.77:8443 failed",
				Servers: &api.RepairServers{
					Total: 3, Answering: 2, ChosenId: 11, Delays: map[int64]int32{11: 140, 22: -1, 33: 90},
				},
			},
		},
		Subscriptions: subscriptions,
		Servers: []*api.RepairRunServer{
			{Id: 11, Name: "Own NL-1", Subscription: ownSub},
			{Id: 22, Name: "Foreign DE 203.0.113.77", Subscription: foreignSub},
			{Id: 33, Name: "By hand 198.51.100.9"},
		},
	}
}

func setOwnDevice(t *testing.T) {
	t.Helper()
	response, err := api.TelemetrySetDevice(context.Background(), &api.TelemetrySetDeviceRequest{
		Subscriptions: []*api.TelemetrySubscription{{Url: ownSub, Hwid: "HWID000000000001"}},
		AppVersion:    "1.0.0-pre.3",
	})
	if err != nil || !response.Enabled {
		t.Fatalf("telemetry on: %v, %v", response, err)
	}
}

func TestRepairRunThroughTheSocket(t *testing.T) {
	useTelemetry(t)
	setOwnDevice(t)
	c := serve(t)

	response := &api.RepairRecordRunResponse{}
	if err := c.call(t, "CrownRepairRecordRun", recordRunRequest(ownSub), response); err != nil || !response.Queued {
		t.Fatalf("queued %v, %v", response.Queued, err)
	}
	events := ofType(queued(t), "repair_run")
	if len(events) != 1 {
		t.Fatal(queued(t))
	}
	event := events[0]
	raw, _ := json.Marshal(event)
	// The envelope's random id and its clocks may spell a trace by chance ("…8d2284434"): the rest is searched.
	payload := maps.Clone(event)
	for _, generated := range []string{"id", "t", "mono"} {
		delete(payload, generated)
	}
	searched, _ := json.Marshal(payload)
	for _, trace := range []string{"203.0.113.77", "198.51.100.9", "Foreign", "By hand", "example", "8443"} {
		if strings.Contains(string(searched), trace) {
			t.Errorf("%s leaked: %s", trace, raw)
		}
	}
	// The run is the client's: the process ui, as the contract has it.
	if event["process"] != telemetry.ProcessUI || event["trigger"] != "user" || event["verdict"] != "fixed" {
		t.Fatal(string(raw))
	}
	steps := event["steps"].([]any)
	if len(steps) != 3 {
		t.Fatal(string(raw))
	}
	subscription := steps[1].(map[string]any)
	if subscription["subscription"] != "own" || subscription["values"].(map[string]any)["days_left"] != 12.0 {
		t.Error(subscription)
	}
	servers := steps[2].(map[string]any)
	own, _ := json.Marshal(servers["own_servers"])
	change, _ := json.Marshal(servers["fix_change"])
	if string(own) != `[{"ms":140,"name":"Own NL-1","ok":true}]` ||
		string(change) != `{"after":{"name":"Own NL-1"},"before":{"foreign":true},"setting":"server"}` {
		t.Error(string(own), string(change))
	}
}

// A foreign subscription among them: days_left stays home; a stopped run has no verdict and no fixes.
func TestRepairRunStoppedWithAForeignSubscription(t *testing.T) {
	useTelemetry(t)
	setOwnDevice(t)
	request := recordRunRequest(ownSub, foreignSub)
	request.Stopped, request.Trigger = true, "remote"
	if response, err := api.RepairRecordRun(context.Background(), request); err != nil || !response.Queued {
		t.Fatal(response, err)
	}
	event := ofType(queued(t), "repair_run")[0]
	if event["verdict"] != "stopped" || event["trigger"] != "remote" || event["fixes"] != nil {
		t.Fatal(event)
	}
	subscription := event["steps"].([]any)[1].(map[string]any)
	if subscription["subscription"] != "foreign" || subscription["values"] != nil {
		t.Error(subscription)
	}
}

// Telemetry off (no own subscription, or a build without the backend): nothing is queued, and no error.
func TestRepairRunNotQueuedWhileTelemetryIsOff(t *testing.T) {
	useTelemetry(t)
	if response, err := api.RepairRecordRun(context.Background(), recordRunRequest(ownSub)); err != nil || response.Queued {
		t.Fatal(response, err)
	}
	if len(queued(t)) != 0 {
		t.Fatal(queued(t))
	}
}

// What the core cannot read is the call's error: an unknown trigger or key. A run without steps queues nothing.
func TestRepairRunRefusesBadRequests(t *testing.T) {
	useTelemetry(t)
	setOwnDevice(t)
	bad := recordRunRequest(ownSub)
	bad.Trigger = "auto"
	if _, err := api.RepairRecordRun(context.Background(), bad); err == nil {
		t.Error("an unknown trigger passed")
	}
	bad = recordRunRequest(ownSub)
	bad.Results[0].Step = "everything"
	if _, err := api.RepairRecordRun(context.Background(), bad); err == nil {
		t.Error("an unknown step passed")
	}
	if response, err := api.RepairRecordRun(context.Background(), &api.RepairRecordRunRequest{Trigger: "user"}); err != nil || response.Queued {
		t.Error(response, err)
	}
	if len(queued(t)) != 0 {
		t.Fatal(queued(t))
	}
}

// «Отправить в поддержку» (#109) sends the archive of CrownRepairExport as it is: the core's bundle of a «Починка»
// archive (#100) takes it.
func TestTheRepairExportArchiveBecomesABundle(t *testing.T) {
	request := &api.RepairExportRequest{
		Results:     []*api.RepairStepResult{{Step: "internet", Status: "ok", ElapsedMs: 800}},
		Verdict:     &api.RepairVerdict{Kind: "nothing_found", NothingFound: true},
		Device:      &api.RepairDevice{Os: "windows", App: "1.0.0"},
		Log:         "INFO crown repair: started (user)\n",
		Config:      `{"outbounds":[]}`,
		CreatedAtMs: 1765400100000,
	}
	c := serve(t)
	var response api.RepairExportResponse
	if err := c.call(t, "CrownRepairExport", request, &response); err != nil {
		t.Fatal(err)
	}
	meta := logs.Meta{
		ID: "6f1c2d3e-4b5a-4c6d-8e7f-90a1b2c3d4e5", Identities: []logs.Identity{{Sub: strings.Repeat("a", 64), HWID: "TESTHWID00000001"}},
		VC: 1234, VN: "1.2.3", Core: "abcdef12", Process: telemetry.ProcessUI,
	}
	same := func(text []byte) ([]byte, error) { return text, nil }
	bundle, err := logs.FromRepairArchive(response.GetArchive(), meta, same)
	if err != nil {
		t.Fatal(err)
	}
	if len(bundle) == 0 || len(bundle) > logs.MaxBytes {
		t.Fatalf("bundle of %d bytes", len(bundle))
	}
}
