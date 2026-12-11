package api_test

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"testing"

	"ThroneCore/crown/api"
)

// CrownRepairExport through the core's socket: the archive has exactly the four files, and none of them keeps a
// server address, a subscription link or a secret of the request, in any case or JSON-escaped.
func TestRepairExportThroughTheSocket(t *testing.T) {
	const (
		server       = "vpn-node.example.net"
		serverIP     = "203.0.113.77"
		subscription = "https://sub.example.org/api/v1/client/subscribe?token=Abc123SecretToken&fmt=sing-box"
		secret       = "0f8e1c2d-uuid-secret-4b5a"
		quoted       = `p"ss\\w&rd-77`
		hostPort     = "edge.example.com:8443"
		bareSub      = "sub2.example.io/s/TOKEN42xyz"
	)
	log := strings.Join([]string{
		"INFO outbound/vless[proxy]: connection to " + server + ":443",
		"DEBUG dial " + serverIP + ":8443",
		"INFO update subscription " + subscription,
		"WARN auth " + secret + " " + strings.ToUpper(server),
		"DEBUG password " + quoted,
		"INFO dial edge.example.com port 8443",
		"DEBUG lookup sub2.example.io",
	}, "\n") + "\n"
	config, _ := json.Marshal(map[string]any{
		"outbounds": []any{map[string]any{"type": "vless", "server": server, "server_port": 443, "uuid": secret, "password": quoted}},
		"note":      subscription,
		"other":     serverIP,
	})
	request := &api.RepairExportRequest{
		Results: []*api.RepairStepResult{
			{Step: "internet", Status: "ok", Values: map[string]int64{"reached": 3, "asked": 3}, StartedAtMs: 1765400000000, ElapsedMs: 800},
			{Step: "servers", Status: "warn", Findings: []string{"current_server_down"}, Servers: &api.RepairServers{Total: 2, Answering: 1, ChosenId: 7, Delays: map[int64]int32{7: 120, 8: -1}}},
			{Step: "sites_vpn", Status: "fail", Findings: []string{"vpn_sites_down"}, Note: "dial tcp " + serverIP + ":443: i/o timeout, password " + quoted},
			{Step: "dns_direct", Status: "fixed", Fix: "direct_dns_whitelisted", FixChange: &api.RepairFixChange{Setting: "direct DNS", Before: server, After: "77.88.8.8"}},
		},
		Verdict: &api.RepairVerdict{Kind: "cause_found", Cause: "current_server_down", Fixes: []*api.RepairVerdictFix{{Step: "dns_direct", Fix: "direct_dns_whitelisted"}}},
		Device: &api.RepairDevice{
			Os: "windows", OsVersion: "10.0.26100", App: "1.0.0", Build: "preview", Core: "sing-box 1.12", Network: "wifi",
			State: map[string]string{"method": "tun", "server": server},
		},
		Log:           log,
		Config:        string(config),
		Servers:       []string{server, serverIP, hostPort},
		Subscriptions: []string{subscription, bareSub},
		Secrets:       []string{secret, quoted},
		CreatedAtMs:   1765400100000,
	}
	c := serve(t)
	var response api.RepairExportResponse
	if err := c.call(t, "CrownRepairExport", request, &response); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(response.GetFileName(), "crown-repair-") || !strings.HasSuffix(response.GetFileName(), ".zip") {
		t.Errorf("file name %q", response.GetFileName())
	}
	r, err := zip.NewReader(bytes.NewReader(response.GetArchive()), int64(len(response.GetArchive())))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range r.File {
		names = append(names, f.Name)
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		text := strings.ToLower(string(data))
		for _, leaked := range []string{server, serverIP, subscription, "sub.example.org", "abc123secrettoken", secret, "rd-77", "edge.example.com", "sub2.example.io", "token42xyz"} {
			for _, form := range []string{leaked, strings.ReplaceAll(leaked, "/", `\/`)} {
				if strings.Contains(text, strings.ToLower(form)) {
					t.Errorf("%s keeps %q:\n%s", f.Name, form, data)
				}
			}
		}
		if strings.HasSuffix(f.Name, ".json") && !json.Valid(data) {
			t.Errorf("%s is not JSON:\n%s", f.Name, data)
		}
		switch f.Name {
		case "report.txt":
			for _, want := range []string{"cause found: the current server does not answer, others do", "<server-1>", "1 of 2 servers answer"} {
				if !strings.Contains(string(data), want) {
					t.Errorf("report.txt has no %q:\n%s", want, data)
				}
			}
		case "core.log":
			for _, want := range []string{"<server-1>:443", "<server-2>:8443", "<subscription-1>", "<redacted>"} {
				if !strings.Contains(string(data), want) {
					t.Errorf("core.log has no %q:\n%s", want, data)
				}
			}
		}
	}
	if strings.Join(names, ",") != "report.txt,report.json,core.log,config.json" {
		t.Errorf("files %v", names)
	}
}
