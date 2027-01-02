package desktop

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"ThroneCore/crown/api"
	"ThroneCore/crown/desktop/telemetryclient"
	"ThroneCore/crown/telemetry"
)

// Drive the real private pipe and core queue without a socket or dispatcher.
// A delayed reply is useful for changing settings while a check is active.
func snapshotReply(t *testing.T, w *profileWindow, p *ownerPeer, wantTheme string, accept bool, during func()) {
	t.Helper()
	timer, done := w.snapshotEvents(w.telemetry.RunScores())
	if timer == nil || done != nil {
		t.Fatal("missing snapshot deadline")
	}
	w.offerStandSnapshot()
	s := &w.stand.snapshot
	if s.due != nil || s.result == nil {
		t.Fatal("snapshot not admitted")
	}
	count := 0
	deadline := time.After(4 * time.Second)
	for {
		select {
		case <-deadline:
			t.Fatal("snapshot check blocked")
		case ok := <-s.result:
			if ok != accept || (count == 1) != (wantTheme != "") {
				t.Fatalf("queue result %v, records %d", ok, count)
			}
			s.finished(ok)
			if s.due == nil || s.result != nil || s.again {
				t.Fatal("missing follow-up")
			}
			return
		case f, ok := <-p.frames:
			if !ok {
				t.Fatal("closed pipe")
			}
			r, isRecord := f.in.(*api.TelemetryRecordRequest)
			if !isRecord {
				p.respond(t, f)
				continue
			}
			count++
			if count != 1 || wantTheme == "" || !p.device.Enabled() || r.Type != "settings_snapshot" {
				t.Fatal("unexpected record")
			}
			var v struct {
				Hash     string
				Settings map[string]any
				Groups   []map[string]string
				Selected string          `json:"selected_kind"`
				Server   json.RawMessage `json:"selected_server"`
			}
			if json.Unmarshal([]byte(r.FieldsJson), &v) != nil || len(v.Hash) != 64 || v.Settings["crown.theme"] != wantTheme ||
				v.Settings["language"] != "auto" || len(v.Groups) != 1 || len(v.Groups[0]) != 1 ||
				v.Groups[0]["sub"] != telemetry.SubHash(telemetry.ShortUUID(standSubscription)) || v.Selected != "own" || v.Server != nil {
				t.Fatal("wrong settings, group or selected server projection")
			}
			for _, token := range []string{"127.0.0.1", "SYNTHETIC", "/sub", "SECRET", "experience", "own_rules", "example.test", "password"} {
				if strings.Contains(r.FieldsJson, token) {
					t.Fatalf("private field %s", token)
				}
			}
			if during != nil {
				during()
			}
			if accept {
				queued, err := p.device.Record(r.Type, []byte(r.FieldsJson))
				if !queued || err != nil {
					t.Fatal("core queue rejected record", err)
				}
			}
			p.reply(t, f.id, &api.TelemetryRecordResponse{Queued: accept})
		}
	}
}

func TestProfileTelemetrySnapshotQueue(t *testing.T) {
	dir := telemetryOwnerDir(t)
	w, p := enabledOwner(t, dir)
	scores := w.telemetry.RunScores()
	w.list.groups[w.stand.group] = "SECRET"
	first, _ := w.snapshotEvents(scores)
	if same, _ := w.snapshotEvents(scores); first == nil || first != same {
		t.Fatal("unchanged owner reset timer")
	}
	snapshotReply(t, w, p, "system", false, nil)
	if _, err := w.stand.files.Load("snapshot.json"); err == nil {
		t.Fatal("marked rejected event")
	}
	snapshotReply(t, w, p, "system", true, func() {
		w.clientCommand(t.Context(), profileRequest{command: command{Action: "theme"}, text: "light"})
		w.flushSettings()
		w.clientCommand(t.Context(), profileRequest{command: command{Action: "theme"}, text: "dark"})
		w.flushSettings()
		timer, result := w.snapshotEvents(scores)
		if timer != nil || result == nil || !w.stand.snapshot.again {
			t.Fatal("missed committed change during check")
		}
	})
	snapshotReply(t, w, p, "dark", true, nil)
	snapshotReply(t, w, p, "", true, nil)
	if len(p.scores) != 0 || p.uploads != 0 || p.registrations != 2 {
		t.Fatal("other telemetry activity")
	}
	w.closeClient()
	w.source.DB.Close()
	w = clientFixture(t, dir)
	p = attachOwnerPeer(t, w)
	p.until(t, w, func(v telemetryclient.View) bool { return v.Runner && p.parked != 0 })
	snapshotReply(t, w, p, "", true, nil)
	old := w.telemetry.RunScores()
	toggleStandGroup(t, w, true)
	if at, result := w.snapshotEvents(w.telemetry.RunScores()); at != nil || result != nil {
		t.Fatal("snapshot during revocation")
	}
	p.until(t, w, func(v telemetryclient.View) bool { return v.Mode == "farewell" })
	toggleStandGroup(t, w, false)
	p.until(t, w, func(v telemetryclient.View) bool { return v.Runner })
	if w.telemetry.RunScores() == old {
		t.Fatal("reused consent")
	}
	snapshotReply(t, w, p, "dark", true, nil)
}

// Exercise the owner select with no renderer. A withheld Record reply must
// not delay a secondary activation. No program, OS integration or VPN starts.
func TestProfileTelemetrySnapshotWithoutWindow(t *testing.T) {
	w, p := enabledOwner(t, telemetryOwnerDir(t))
	w.snapshotEvents(w.telemetry.RunScores())
	w.stand.snapshot.due = time.After(0)
	actions := make(chan activation, 1)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	done := make(chan bool, 1)
	go func() { done <- w.serve(ctx, nil, actions, nil, 3) }()
	defer func() { cancel(); <-done }()
	for {
		select {
		case <-ctx.Done():
			t.Fatal("no record")
		case f, ok := <-p.frames:
			if !ok {
				t.Fatal("pipe retired")
			}
			if r, record := f.in.(*api.TelemetryRecordRequest); record {
				if r.Type != "settings_snapshot" {
					t.Fatal("wrong event")
				}
				ack := make(chan struct{})
				actions <- activation{action: "TRAY", ack: ack}
				select {
				case <-ack:
				case <-ctx.Done():
					t.Fatal("record blocked activation")
				}
				p.reply(t, f.id, &api.TelemetryRecordResponse{})
				return
			}
			p.respond(t, f)
		}
	}
}

// Withhold a mutating reply while the last eligible source is archived.
// A cancelled write must retire the pipe, never mark a successful snapshot.
func TestProfileTelemetrySnapshotRevoked(t *testing.T) {
	w, p := enabledOwner(t, telemetryOwnerDir(t))
	origin := w.telemetry.RunScores()
	w.snapshotEvents(origin)
	w.offerStandSnapshot()
	result := w.stand.snapshot.result
	if result == nil {
		t.Fatal("missing record worker")
	}
	deadline := time.After(4 * time.Second)
	for {
		select {
		case <-deadline:
			t.Fatal("no record")
		case f, ok := <-p.frames:
			if !ok {
				t.Fatal("closed pipe")
			}
			if _, record := f.in.(*api.TelemetryRecordRequest); !record {
				p.respond(t, f)
				continue
			}
			toggleStandGroup(t, w, true)
			if w.telemetry.RunScores() != nil {
				t.Fatal("stale authorization")
			}
			select {
			case ok := <-result:
				if ok {
					t.Fatal("cancelled record accepted")
				}
			case <-deadline:
				t.Fatal("pending record did not cancel")
			}
			select {
			case <-p.done:
			case <-deadline:
				t.Fatal("pending mutation kept its pipe")
			}
			if _, err := w.stand.files.Load("snapshot.json"); err == nil {
				t.Fatal("stamped an unacknowledged record")
			}
			return
		}
	}
}
