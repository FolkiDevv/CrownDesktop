package desktop

import (
	"bytes"
	"encoding/json"
	"slices"
	"testing"

	store "ThroneCore/crown/desktop/telemetry"
	"ThroneCore/crown/desktop/telemetryclient"
	"ThroneCore/crown/telemetry/remote"
)

// Exercise the window projection, not the sender's private records. The
// alert is the local outcome. A lost acknowledgement leaves history pending
// until the next service replays its saved result to the sender.
func changeView(t *testing.T, w *profileWindow, id string) telemetryclient.View {
	t.Helper()
	var packet profilePacket
	w.clientViews(&packet)
	if packet.Telemetry == nil {
		t.Fatal("missing telemetry packet")
	}
	data, err := json.Marshal(packet.Telemetry)
	if err != nil || len(data) > jsonLimit {
		t.Fatal("invalid packet")
	}
	for _, secret := range []string{id, standSubscription, "SYNTHETIC00001", "SECRET", "author_tag", "change_id", "settings_json", "actions_json"} {
		if bytes.Contains(data, []byte(secret)) {
			t.Fatal("private field in telemetry projection")
		}
	}
	return *packet.Telemetry
}

func checkChangePresentation(t *testing.T, w *profileWindow, p *ownerPeer, d changeDelivery, alert, pending bool) {
	t.Helper()
	v := changeView(t, w, d.id)
	if (v.Alert != nil) != alert {
		t.Fatalf("alert=%v want %v", v.Alert != nil, alert)
	}
	if alert && (v.Alert.Seq <= 0 || v.Alert.Entry == nil || v.Alert.Entry.Status != d.wantStatus) {
		t.Fatal("missing result in alert")
	}
	if d.acknowledge {
		// The notification callback itself must refresh history, even when silent.
		p.until(t, w, func(v telemetryclient.View) bool { return v.Count == 1 })
	}
	cmd, err := profileCommand(`{"id":2,"action":"telemetryhistory"}`, 1, profileProtocol, true)
	if err != nil {
		t.Fatal(err)
	}
	visible := w.state.Visible
	w.state.Visible = true
	w.clientCommand(t.Context(), cmd)
	w.state.Visible = visible
	status := d.wantStatus
	if pending {
		status = ""
	}
	p.until(t, w, func(v telemetryclient.View) bool {
		return v.Entry != nil && v.Entry.Status == status && v.Position == 1 && v.Count == 1
	})
	opened := changeView(t, w, d.id)
	if opened.Alert != nil || opened.HistoryError || opened.Entry == nil || opened.Entry.When == "" || len(opened.Entry.Lines) == 0 {
		t.Fatal("missing or stale history")
	}
	if !pending {
		for _, skip := range d.wantSkipped {
			if !slices.ContainsFunc(opened.Entry.Lines, func(l telemetryclient.Line) bool { return l.Key+":"+l.Skipped == skip }) {
				t.Fatal("missing reason", skip)
			}
		}
	}
}

func TestStandHistoryDelivery(t *testing.T) {
	for _, name := range []string{"applied", "partial", "silent"} {
		t.Run(name, func(t *testing.T) {
			w, p := enabledOwner(t, telemetryOwnerDir(t))
			defer closeStandOwner(t, w, p)
			local, cfg := selectionEndpoint(t)
			pair := selectionRegister(t, local)
			d := changeDelivery{acknowledge: true, wantStatus: remote.StatusApplied}
			switch name {
			case "applied":
				d.settings, d.selection = true, true
				d.signed = settingsEnvelope(t, `{"mtu":1390,"vpn_ipv6":true,"sub_auto_update":360}`, &remote.Server{Auto: true}, pair)
				d.wantSkipped = []string{"select_server:service_off"}
			case "partial":
				d.settings = true
				d.signed = settingsEnvelope(t, `{"mtu":1401,"remote_dns":"https://dns.example.test/SECRET"}`, nil, pair)
				d.wantStatus = remote.StatusPartiallySkipped
				d.wantSkipped = []string{"remote_dns:unavailable"}
			case "silent":
				d.silent = true
				d.signed = signedEnvelope(t, 6, pair, `,"actions":[{"action":"update_subscription"}]`)
				d.wantStatus = remote.StatusPartiallySkipped
				d.wantSkipped = []string{"update_subscription:unavailable"}
			}
			pending := selectionSync(t, local, cfg, d.signed, 0, "", "")
			if len(pending.Changes) != 1 {
				t.Fatal("missing signed change")
			}
			d.id = pending.Changes[0].ID
			files := store.Dir(telemetryOwnerDir(t))
			_, blob, err := local.ExportState(t.Context(), -1, 0)
			if err != nil || len(blob) == 0 || files.Save(store.StateFile, blob) != nil {
				t.Fatal("missing state")
			}
			deliverChange(t, w, p, files, d, false)
			lines := changeView(t, w, d.id).Entry.Lines
			if name == "applied" && !slices.Equal(lines, []telemetryclient.Line{
				{Key: "mtu", After: "1390"}, {Key: "vpn_ipv6", After: "true"}, {Key: "sub_auto_update", After: "360"}, {Key: "select_server", Skipped: "service_off"},
			}) {
				t.Fatal("incorrect applied values")
			}
			if name == "partial" && !slices.Equal(lines, []telemetryclient.Line{{Key: "mtu", After: "1401"}, {Key: "remote_dns", Skipped: "unavailable"}}) {
				t.Fatal("skipped value was displayed")
			}
			if name == "silent" && (len(lines) != 1 || lines[0].Key != "update_subscription") {
				t.Fatal("silent action missing from history")
			}
			if p.uploads != 0 || len(p.scores) != 0 || w.cancel != nil || w.state.Phase != "ready" {
				t.Fatal("unexpected action")
			}
		})
	}
}

func TestStandHistoryRevoked(t *testing.T) {
	w, p := enabledOwner(t, telemetryOwnerDir(t))
	defer closeStandOwner(t, w, p)
	var o store.Options
	if !w.bindStandChanges(&o) || w.bindStandChanges(&o) {
		t.Fatal("missing or overwritten grant")
	}
	n := store.Notice{ChangeID: "9b2e4c6a-1d3f-4a5b-8c7d-000000000001", Status: remote.StatusApplied, Settings: json.RawMessage(`{"mtu":1400}`)}
	o.Notify(n, true)
	if changeView(t, w, n.ChangeID).Alert == nil {
		t.Fatal("missing notice")
	}
	toggleStandGroup(t, w, true)
	o.Notify(n, true)
	if v := changeView(t, w, n.ChangeID); v.Alert != nil || v.Entry != nil {
		t.Fatal("revocation retained an alert")
	}
}
