package desktop

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	store "ThroneCore/crown/desktop/telemetry"
	"ThroneCore/crown/desktop/telemetryclient"
	"ThroneCore/crown/telemetry"
)

const intentFile = "consent.intent"

func standBytes(t *testing.T, dir store.Dir, name string) []byte {
	t.Helper()
	data, err := dir.Load(name)
	if err != nil || len(data) == 0 {
		t.Fatal("missing durable state", err)
	}
	return data
}

// Keep the original fast peer and acknowledgement ordering. No status,
// immediate export or long poll reaches the client after the removal.
func TestProfileTelemetryBeforeExport(t *testing.T) {
	dir := telemetryOwnerDir(t)
	w, p := enabledOwner(t, dir)
	old := w.telemetry.RunScores()
	files := w.stand.files
	before := standBytes(t, files, store.StateFile)
	p.parked = 0
	toggleStandGroup(t, w, true)
	p.until(t, w, func(telemetryclient.View) bool { return p.farewells == 1 })
	if !p.device.ClearAfterFarewell() {
		t.Fatal("no ack")
	}
	assertStandRevoked(t, w, old, "loading")
	closeStandOwner(t, w, p)
	for _, rejoin := range []bool{false, true} {
		w = clientFixture(t, dir)
		q := attachOwnerPeer(t, w)
		q.until(t, w, func(v telemetryclient.View) bool { return v.Mode == "unavailable" })
		if rejoin {
			toggleStandGroup(t, w, false)
		}
		assertStandRevoked(t, w, old, "unavailable")
		closeStandOwner(t, w, q)
		if q.registrations != 0 || q.farewells != 0 || q.uploads != 0 || len(q.scores) != 0 || !bytes.Equal(before, standBytes(t, files, store.StateFile)) || string(standBytes(t, files, intentFile)) != "v1 revoking" {
			t.Fatal("unconfirmed intent replayed, overwritten or bypassed")
		}
		t.Logf("fast ack before export, rejoin=%t, transitions %d + %d, optional uploads %d, enabled blob retained, revoking, unavailable", rejoin, p.farewells, q.farewells, q.uploads)
	}
}

// Use the core switch, event queue, random ID and state codec. Attempts
// below are local observations of the pending event, never network calls.
func TestProfileTelemetryRestartBoundaries(t *testing.T) {
	for _, peer := range []string{"fast", "held"} {
		for _, cut := range []string{"before-export", "pending", "after-ack", "confirmed"} {
			t.Run(peer+"/"+cut, func(t *testing.T) {
				dir := telemetryOwnerDir(t)
				w, p := enabledOwner(t, dir)
				files := w.stand.files
				old := w.telemetry.RunScores()
				enabled := standBytes(t, files, store.StateFile)
				p.parked = 0
				var event string
				var attempts []string
				attempt := func(p *ownerPeer) {
					q := p.device.Pending(2, 1<<20)
					if len(q) != 1 || q[0].ID == "" || q[0].ID != event {
						t.Fatal("lost queue or changed event ID")
					}
					attempts = append(attempts, q[0].ID)
				}
				p.device.SetHooks(func(change telemetry.Transition) {
					if change != telemetry.TurnedOff {
						return
					}
					p.farewells++
					if string(standBytes(t, files, intentFile)) != "v1 revoking" {
						t.Fatal("transition before intent")
					}
					var err error
					event, err = p.device.EmitWhileOff("farewell", nil)
					if err != nil || event == "" {
						t.Fatal("missing event", err)
					}
					if peer == "fast" {
						attempt(p)
					}
				}, nil)
				toggleStandGroup(t, w, true)
				p.until(t, w, func(telemetryclient.View) bool { return p.farewells == 1 })
				checkpoint := "enabled"
				if cut != "before-export" {
					p.until(t, w, func(v telemetryclient.View) bool { return v.Mode == "farewell" })
					checkpoint = "pending"
					if peer == "held" {
						attempt(p)
					}
					if cut != "pending" {
						if p.device.Delete([]string{event}) != 1 || !p.device.ClearAfterFarewell() {
							t.Fatal("failed synthetic ack")
						}
						if cut == "confirmed" {
							w.telemetry.Command("telemetryrefresh", nil)
							p.until(t, w, func(v telemetryclient.View) bool { return v.Mode == "off" })
							checkpoint = "off"
						}
					}
				}
				closeStandOwner(t, w, p)
				saved := standBytes(t, files, store.StateFile)
				if (checkpoint == "enabled") != bytes.Equal(saved, enabled) {
					t.Fatal("unexpected durable state")
				}
				prior := len(attempts)
				if (peer == "held" && cut == "before-export" && prior != 0) || ((peer == "fast" || cut != "before-export") && prior != 1) {
					t.Fatal("wrong send boundary")
				}
				w = clientFixture(t, dir)
				q := attachOwnerPeer(t, w)
				want := map[string]string{"enabled": "unavailable", "pending": "farewell", "off": "off"}[checkpoint]
				q.until(t, w, func(v telemetryclient.View) bool { return v.Mode == want })
				assertStandRevoked(t, w, old, want)
				if q.farewells != 0 || p.farewells != 1 || q.uploads != 0 || len(q.scores) != 0 {
					t.Fatal("duplicate transition or optional work")
				}
				if checkpoint == "pending" {
					attempt(q)
					if q.device.Delete([]string{event}) != 1 || !q.device.ClearAfterFarewell() {
						t.Fatal("could not finish resumed work")
					}
					w.telemetry.Command("telemetryrefresh", nil)
					q.until(t, w, func(v telemetryclient.View) bool { return v.Mode == "off" })
				} else if q.device.Status().PendingEvents != 0 || checkpoint == "enabled" && (q.registrations != 0 || !bytes.Equal(saved, standBytes(t, files, store.StateFile))) {
					t.Fatal("replayed unresolved or completed event")
				}
				t.Logf("durable=%s reopen=%s transitions=1+0 modeled attempts=%d+%d optional=0 final=%s", checkpoint, want, prior, len(attempts)-prior, w.telemetry.View().Mode)
				closeStandOwner(t, w, q)
			})
		}
	}
}

func TestProfileTelemetryJournalFailure(t *testing.T) {
	for _, cut := range []string{"intent", "confirm", "invalid", "missing"} {
		t.Run(cut, func(t *testing.T) {
			dir := telemetryOwnerDir(t)
			w, p := enabledOwner(t, dir)
			old := w.telemetry.RunScores()
			files := w.stand.files
			path := filepath.Join(string(files), intentFile)
			p.parked = 0
			if cut == "invalid" || cut == "missing" {
				closeStandOwner(t, w, p)
				if cut == "invalid" {
					if err := files.Save(intentFile, []byte("v2 active")); err != nil {
						t.Fatal(err)
					}
				} else if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			} else {
				if cut == "confirm" {
					toggleStandGroup(t, w, true)
					p.until(t, w, func(telemetryclient.View) bool { return p.farewells == 1 })
				}
				restore := failStandWrite(t, path)
				if cut == "intent" {
					toggleStandGroup(t, w, true)
				}
				p.until(t, w, func(v telemetryclient.View) bool { return v.Mode == "unavailable" })
				assertStandRevoked(t, w, old, "unavailable")
				if cut == "intent" && (p.farewells != 0 || p.registrations != 2) {
					t.Fatal("dispatch after failed intent")
				}
				if cut == "confirm" && !bytes.Equal(p.state(t).State, standBytes(t, files, store.StateFile)) {
					t.Fatal("pending bytes lost")
				}
				closeStandOwner(t, w, p)
				restore()
			}
			w = clientFixture(t, dir)
			q := attachOwnerPeer(t, w)
			if cut == "intent" {
				q.until(t, w, func(v telemetryclient.View) bool { return v.Mode == "farewell" })
				if q.farewells != 1 {
					t.Fatal("lost unattempted removal")
				}
			} else {
				q.until(t, w, func(v telemetryclient.View) bool { return v.Mode == "unavailable" })
				assertStandRevoked(t, w, old, "unavailable")
				if q.registrations != 0 {
					t.Fatal("accepted uncertain checkpoint")
				}
			}
			closeStandOwner(t, w, q)
		})
	}
}

func TestProfileTelemetryRejoinDuringFailedSave(t *testing.T) {
	w, p := enabledOwner(t, telemetryOwnerDir(t))
	old := w.telemetry.RunScores()
	p.parked = 0
	restore := failStandWrite(t, filepath.Join(string(w.stand.files), store.StateFile))
	toggleStandGroup(t, w, true)
	toggleStandGroup(t, w, false)
	p.until(t, w, func(v telemetryclient.View) bool { return v.Mode == "unavailable" })
	assertStandRevoked(t, w, old, "unavailable")
	if p.farewells != 1 || p.registrations != 3 || p.device.Enabled() {
		t.Fatal("unconfirmed rejoin")
	}
	restore()
	w.telemetry.Command("telemetryrefresh", nil)
	p.until(t, w, func(v telemetryclient.View) bool { return v.CanSend })
	if p.registrations != 4 || p.farewells != 1 || p.uploads != 0 || w.telemetry.RunScores() == old {
		t.Fatal("stale or duplicate work")
	}
}
