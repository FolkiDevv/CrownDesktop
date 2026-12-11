package api_test

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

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

// The profiles of the request hide what they hold, as the lists do: the server address, the TLS name and transport
// host, the UUID, the password and the gRPC service name of each outbound, also inside a Custom profile's config.
func TestRepairExportHidesTheProfiles(t *testing.T) {
	const (
		server      = "node7.example.net"
		sni         = "front.example.com"
		uuid        = "5783a3e7-e373-51cd-8642-c83782b807c5"
		password    = "Hunter2Pass"
		serviceName = "grpcSvcSecret"
		customHost  = "198.51.100.23"
		customPass  = "CustomPw42"
	)
	vless, _ := json.Marshal(map[string]any{
		"type": "vless", "server": server, "server_port": 443, "uuid": uuid,
		"tls":       map[string]any{"enabled": true, "server_name": sni},
		"transport": map[string]any{"type": "grpc", "service_name": serviceName},
	})
	trojan, _ := json.Marshal(map[string]any{"type": "trojan", "server": server, "server_port": 8443, "password": password})
	inner, _ := json.Marshal(map[string]any{"outbounds": []any{map[string]any{"type": "shadowsocks", "server": customHost, "password": customPass}}})
	custom, _ := json.Marshal(map[string]any{"type": "custom", "config": string(inner)})
	log := strings.Join([]string{
		"INFO dial " + server + ":443 sni " + sni,
		"DEBUG grpc /" + serviceName + "/Tun uuid " + uuid,
		"DEBUG trojan auth " + password,
		"INFO custom " + customHost + " " + customPass,
	}, "\n") + "\n"
	request := &api.RepairExportRequest{
		Log:    log,
		Config: string(vless),
		Profiles: []*api.RepairProfile{
			{Server: server, Outbound: string(vless)},
			{Server: server, Outbound: string(trojan)},
			{Outbound: string(custom)},
		},
		CreatedAtMs: 1765400100000,
	}
	c := serve(t)
	var response api.RepairExportResponse
	if err := c.call(t, "CrownRepairExport", request, &response); err != nil {
		t.Fatal(err)
	}
	r, err := zip.NewReader(bytes.NewReader(response.GetArchive()), int64(len(response.GetArchive())))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range r.File {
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
		for _, leaked := range []string{server, sni, uuid, password, serviceName, customHost, customPass} {
			if strings.Contains(text, strings.ToLower(leaked)) {
				t.Errorf("%s keeps %q:\n%s", f.Name, leaked, data)
			}
		}
		if f.Name == "core.log" && !strings.Contains(string(data), "<server-1>:443") {
			t.Errorf("core.log does not label the server:\n%s", data)
		}
	}
}

// Too many profiles are refused before any of them is parsed.
func TestRepairExportRefusesTooManyProfiles(t *testing.T) {
	profiles := make([]*api.RepairProfile, 20001)
	for i := range profiles {
		profiles[i] = &api.RepairProfile{}
	}
	c := serve(t)
	var response api.RepairExportResponse
	if err := c.call(t, "CrownRepairExport", &api.RepairExportRequest{Profiles: profiles}, &response); err == nil {
		t.Fatal("20001 profiles were accepted")
	}
}

// A profile deleted or changed after the last Start is no longer among the profiles, but the config of that Start
// still names its server and holds its credentials: they are hidden as well, in the config and in the log.
func TestRepairExportHidesTheStartConfig(t *testing.T) {
	const (
		server   = "gone-node.example.net"
		uuid     = "9c0c8a52-2f6d-4f3e-b0a1-7d2c4e6f8a90"
		password = "OldTrojanPw77"
		dnsHost  = "dns.example.org"
	)
	config, _ := json.Marshal(map[string]any{
		"dns": map[string]any{"servers": []any{map[string]any{"tag": "remote", "address": "https://" + dnsHost + "/dns-query"}}},
		"outbounds": []any{
			map[string]any{"type": "vless", "tag": "proxy", "server": server, "server_port": 443, "uuid": uuid},
			map[string]any{"type": "trojan", "tag": "backup", "server": server, "server_port": 8443, "password": password},
			map[string]any{"type": "direct", "tag": "direct"},
		},
	})
	request := &api.RepairExportRequest{
		Log:         "ERROR dial tcp " + server + ":443: i/o timeout uuid " + uuid + " " + password + "\n",
		Config:      string(config),
		CreatedAtMs: 1765400100000,
	}
	files := exportFiles(t, request)
	for name, data := range files {
		for _, leaked := range []string{server, uuid, password} {
			if strings.Contains(strings.ToLower(data), strings.ToLower(leaked)) {
				t.Errorf("%s keeps %q:\n%s", name, leaked, data)
			}
		}
	}
}

// A subscription of thousands of servers, each with its own credentials, still gets its report, in a few seconds.
func TestRepairExportManyProfiles(t *testing.T) {
	const count = 6000
	profiles := make([]*api.RepairProfile, count)
	var log strings.Builder
	for i := range profiles {
		server := fmt.Sprintf("node%d.provider%d.example.net", i, i%13)
		outbound, _ := json.Marshal(map[string]any{
			"type": "vless", "server": server, "server_port": 443, "uuid": fmt.Sprintf("%08x-1111-4222-8333-%012x", i, i),
			"tls": map[string]any{"server_name": fmt.Sprintf("sni%d.example.com", i), "reality": map[string]any{"public_key": fmt.Sprintf("PubKey%dAbCdEfGh", i), "short_id": fmt.Sprintf("%08x", i+7)}},
		})
		profiles[i] = &api.RepairProfile{Server: server, Outbound: string(outbound)}
		if i%100 == 0 {
			fmt.Fprintf(&log, "INFO outbound/vless[proxy]: outbound connection to %s:443\n", server)
		}
	}
	started := time.Now()
	files := exportFiles(t, &api.RepairExportRequest{Log: log.String(), Profiles: profiles, CreatedAtMs: 1765400100000})
	t.Logf("%d profiles exported in %v", count, time.Since(started))
	if strings.Contains(files["core.log"], "provider") {
		t.Errorf("core.log keeps a server:\n%.400s", files["core.log"])
	}
}

// exportFiles calls CrownRepairExport through the core's socket and returns the archive's files by name.
func exportFiles(t *testing.T, request *api.RepairExportRequest) map[string]string {
	t.Helper()
	c := serve(t)
	var response api.RepairExportResponse
	if err := c.call(t, "CrownRepairExport", request, &response); err != nil {
		t.Fatal(err)
	}
	r, err := zip.NewReader(bytes.NewReader(response.GetArchive()), int64(len(response.GetArchive())))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, f := range r.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		files[f.Name] = string(data)
	}
	return files
}

// The DNS server an outbound resolves its server with (domain_resolver, "dns-direct") is no server: its tag stays.
// A server of an earlier Start within the log is hidden though it is in no profile and not in the last config.
func TestRepairExportConfigNames(t *testing.T) {
	const (
		earlierServer = "earlier-node.example.net"
		earlierPw     = "EarlierPw2024"
		current       = "current-node.example.net"
	)
	config, _ := json.Marshal(map[string]any{
		"dns": map[string]any{"servers": []any{map[string]any{"tag": "dns-direct", "type": "udp", "server": "77.88.8.8"}}},
		"outbounds": []any{
			map[string]any{"type": "hysteria2", "tag": "proxy", "server": current, "server_port": 443, "password": "CurrentPw1",
				"domain_resolver": map[string]any{"server": "dns-direct", "strategy": "ipv4_only"}},
		},
	})
	earlier, _ := json.Marshal(map[string]any{
		"outbounds": []any{map[string]any{"type": "trojan", "tag": "proxy", "server": earlierServer, "server_port": 443, "password": earlierPw}},
	})
	files := exportFiles(t, &api.RepairExportRequest{
		Log:            "INFO dns: exchange via [dns-direct]\nERROR dial tcp " + earlierServer + ":443: i/o timeout " + earlierPw + "\n",
		Config:         string(config),
		EarlierConfigs: []string{string(earlier)},
		CreatedAtMs:    1765400100000,
	})
	for name, data := range files {
		for _, leaked := range []string{earlierServer, earlierPw, current} {
			if strings.Contains(strings.ToLower(data), strings.ToLower(leaked)) {
				t.Errorf("%s keeps %q:\n%s", name, leaked, data)
			}
		}
	}
	if !strings.Contains(files["config.json"], `"dns-direct"`) || !strings.Contains(files["core.log"], "[dns-direct]") {
		t.Errorf("the DNS tag was taken for a server:\nconfig.json:\n%s\ncore.log:\n%s", files["config.json"], files["core.log"])
	}
}
