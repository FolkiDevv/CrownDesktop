package api

import (
	"context"
	"errors"
	"testing"

	"google.golang.org/protobuf/proto"
)

// Every «Починка» method is in the dispatch table and, without a handler set, answers ErrNotImplemented.
func TestRepairMethodsRegisteredNotImplemented(t *testing.T) {
	handlers := Handlers()
	for method, unset := range map[string]bool{
		"CrownRepairPlan":    repairPlan == nil,
		"CrownRepairCheck":   repairCheck == nil,
		"CrownRepairVerdict": repairVerdict == nil,
		"CrownRepairExport":  repairExport == nil,
	} {
		handler, ok := handlers[method]
		if !ok {
			t.Errorf("%s is not registered", method)
			continue
		}
		if !unset {
			continue
		}
		if _, err := handler(context.Background(), nil); !errors.Is(err, ErrNotImplemented) {
			t.Errorf("%s: error %v, want ErrNotImplemented", method, err)
		}
	}
}

// A handler a repair_*.go file sets answers its method.
func TestRepairHandlerSet(t *testing.T) {
	saved := repairPlan
	t.Cleanup(func() { repairPlan = saved })
	repairPlan = func(context.Context, *RepairPlanRequest) (*RepairPlanResponse, error) {
		return &RepairPlanResponse{Steps: []*RepairPlanStep{{Step: "internet", Owner: "core"}}}, nil
	}
	payload, err := Handlers()["CrownRepairPlan"](context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var response RepairPlanResponse
	if err := proto.Unmarshal(payload, &response); err != nil {
		t.Fatal(err)
	}
	if len(response.Steps) != 1 || response.Steps[0].Step != "internet" || response.Steps[0].Owner != "core" {
		t.Errorf("got %v", &response)
	}
}

// The contract's messages keep every field through the wire.
func TestRepairMessagesRoundTrip(t *testing.T) {
	result := &RepairStepResult{
		Step:        "servers",
		Status:      "fixed",
		Findings:    []string{"current_server_down"},
		Skip:        "",
		Fix:         "switched_server",
		UndoneFix:   "port_changed",
		FixChange:   &RepairFixChange{Setting: "server", Before: "1", After: "2"},
		RolledBack:  []string{"mtu_lowered"},
		Values:      map[string]int64{"reached": 3, "clock_offset_s": -120},
		Servers:     &RepairServers{Total: 5, Answering: 2, WhitelistTotal: 1, WhitelistAnswering: 1, ChosenId: 2, CurrentAnswers: true, Delays: map[int64]int32{1: -1, 2: 140}},
		Note:        "timeout",
		StartedAtMs: 1765400000000,
		ElapsedMs:   1500,
	}
	verdict := &RepairVerdict{Kind: "cause_found", Cause: "no_internet", Fixes: []*RepairVerdictFix{{Step: "servers", Fix: "switched_server"}}, NotChecked: []string{"dns_vpn"}}
	messages := []proto.Message{
		&RepairPlanRequest{},
		&RepairPlanResponse{Steps: []*RepairPlanStep{{Step: "other_vpn", Owner: "client"}}},
		&RepairCheckRequest{Step: "dns_direct", Done: []*RepairStepResult{result}, Inputs: &RepairInputs{DirectDns: "77.88.8.8", RemoteDns: "https://dns.example/dns-query", ConnectionMethod: "tun", VpnConnected: true}},
		result,
		&RepairVerdictRequest{Results: []*RepairStepResult{result}},
		verdict,
		&RepairVerdict{Kind: "unknown", NothingFound: true},
		&RepairExportRequest{
			Results: []*RepairStepResult{result}, Verdict: verdict,
			Device: &RepairDevice{Os: "windows", OsVersion: "11", App: "Crown", Build: "1.0", Core: "1.12", Network: "wifi", State: map[string]string{"connection_method": "tun"}},
			Log:    "log", Config: "{}", Servers: []string{"203.0.113.1"}, Subscriptions: []string{"https://sub.example/x"},
			Secrets: []string{"uuid"}, CreatedAtMs: 1765400000000,
		},
		&RepairExportResponse{Archive: []byte{'P', 'K', 3, 4}, FileName: "crown-repair.zip"},
	}
	for _, message := range messages {
		payload, err := proto.Marshal(message)
		if err != nil {
			t.Fatal(err)
		}
		back := message.ProtoReflect().New().Interface()
		if err := proto.Unmarshal(payload, back); err != nil {
			t.Fatal(err)
		}
		if !proto.Equal(message, back) {
			t.Errorf("%T: got %v, want %v", message, back, message)
		}
	}
}
