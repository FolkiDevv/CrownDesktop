package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"ThroneCore/crown/desktop/storage"
)

// Only the owner knows the profile, return point and absolute export path.
// Each reply is generated after inspecting the corresponding outbound frame.
type qtDialogStep struct{ phase, reply string }

func qtDialogNewData(t *testing.T, c qtClientCase) {
	t.Helper()
	qtClientSQL(t, c.dir, `CREATE TABLE newer_content(id INTEGER PRIMARY KEY);
INSERT INTO newer_content VALUES (9);
UPDATE profiles SET name='Edited' WHERE id=41;
UPDATE settings SET value='18222' WHERE key='inbound_socks_port';
UPDATE otp_profiles SET counter=17;`)
	qtClientWrite(t, c.dir, "crown.json", []byte(`{"connection_method":"tun","traffic_mode":"smart","server_choice":"server:602"}`))
	qtClientWrite(t, c.dir, "hwid", []byte("current hardware"))
	qtClientWrite(t, c.dir, "future-file.bin", []byte("current opaque"))
	qtClientWrite(t, c.dir, "icons/Off.png", []byte("new icon"))
}

func qtDialogArchive(t *testing.T, data []byte) {
	t.Helper()
	a, err := storage.ReadArchive(bytes.NewReader(data))
	qtClientOK(t, err)
	if a.Parts() != storage.AllParts || len(a.Files) != 3 || string(a.Files["icons/Off.png"]) != "new icon" ||
		bytes.Contains(a.Files["crown.json"], []byte("connection_method")) || !bytes.Contains(a.Files["crown.json"], []byte("server:602")) {
		t.Fatal("missing or nonportable backup contents")
	}
	dir := t.TempDir()
	qtClientWrite(t, dir, "readback.db", a.Files["database"])
	qtClientCheckDB(t, filepath.Join(dir, "readback.db"), `SELECT
 (SELECT count(*) FROM newer_content WHERE id=9)=1
 AND (SELECT name FROM profiles WHERE id=41)='Edited'
 AND (SELECT count(*) FROM settings WHERE key IN ('device_id','remember_enable'))=0`)
}

func qtDialogRestored(t *testing.T, before, after map[string][]byte) {
	t.Helper()
	if len(before) != len(after) {
		t.Fatal("restore changed file count")
	}
	for name, data := range before {
		switch name {
		case "crown.db", "crown.json", "icons/Off.png":
		default:
			if !bytes.Equal(data, after[name]) {
				t.Fatal("unexpected change to device state, opaque files or the return point")
			}
		}
	}
	var prefs map[string]json.RawMessage
	qtClientOK(t, json.Unmarshal(after["crown.json"], &prefs))
	if string(after["icons/Off.png"]) != "old icon" || string(prefs["connection_method"]) != `"tun"` ||
		string(prefs["traffic_mode"]) != `"custom"` || string(prefs["server_choice"]) != `"server:41"` ||
		!bytes.Contains(prefs["future"], []byte("9007199254740993")) {
		t.Fatal("restored icon or settings do not match the return point and current device")
	}
	dir := t.TempDir()
	qtClientWrite(t, dir, "readback.db", after["crown.db"])
	qtClientCheckDB(t, filepath.Join(dir, "readback.db"), `SELECT
 (SELECT name FROM profiles WHERE id=41)='First'
 AND (SELECT count(*) FROM sqlite_schema WHERE name='newer_content')=0
 AND (SELECT value FROM settings WHERE key='device_id')='original'
 AND (SELECT value FROM settings WHERE key='inbound_socks_port')='18222'
 AND (SELECT counter FROM otp_profiles WHERE id=1)=17
 AND (SELECT payload FROM future_table WHERE id=8)=X'00CAFE00FF'`)
}

// The test prefixes below are local interventions, never part of the wire
// protocol. Check bytes at every prompt, including before the last consent.
func qtDialogRun(t *testing.T, c qtClientCase, q *QtReturn, want string, steps ...qtDialogStep) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	dir := t.TempDir()
	out := filepath.Join(dir, "private destination.thrn")
	var archive []byte
	if steps[0].reply == "existing:export" {
		archive = []byte("independent export already here")
		qtClientWrite(t, dir, filepath.Base(out), archive)
	}
	checkArchive := func() {
		t.Helper()
		entries, err := os.ReadDir(dir)
		qtClientOK(t, err)
		if archive == nil {
			if len(entries) != 0 {
				t.Fatal("unexpected export or temporary file")
			}
			return
		}
		data, err := os.ReadFile(out)
		qtClientOK(t, err)
		if len(entries) != 1 || !bytes.Equal(archive, data) {
			t.Fatal("export overwritten, removed or extra file created")
		}
	}
	held := q.session.Lock.Held()
	expected := c.files(t)
	checkOwner := func() {
		t.Helper()
		if held {
			qtClientOK(t, storage.RequireHeld(q.session.Lock, c.dir))
		} else if q.session.Lock.Held() {
			t.Fatal("reacquired closed session")
		}
	}
	frames := make(chan string, 2)
	frame := regexp.MustCompile(`^RETURN 1 ([0-9a-f]{32}) ([a-z-]+)$`)
	seen := map[string]bool{}
	var previous, oldConfirm string
	sent := 0
	ok, err := q.serveReturnDialog(ctx, out, frames, func(line string) bool {
		if sent >= len(steps) {
			t.Fatal("extra return frame")
		}
		step := steps[sent]
		sent++
		match := frame.FindStringSubmatch(line)
		if match == nil || match[2] != step.phase || seen[match[1]] {
			t.Fatalf("frame %d: expected only RETURN 1, fresh token and %s", sent, step.phase)
		}
		token := match[1]
		seen[token] = true
		checkOwner()
		actual := c.files(t)
		if step.phase == "restored" {
			qtDialogRestored(t, expected, actual)
			expected = actual
		} else if !reflect.DeepEqual(expected, actual) {
			t.Fatalf("unapproved change before %s", step.phase)
		}
		if archive == nil && (step.phase == "saved" || step.phase == "saved-blocked") {
			var readErr error
			archive, readErr = os.ReadFile(out)
			qtClientOK(t, readErr)
			qtDialogArchive(t, archive)
		}
		checkArchive()
		op, action, hasOp := strings.Cut(step.reply, ":")
		if !hasOp {
			action, op = op, ""
		}
		switch op {
		case "", "existing":
		case "close":
			close(frames)
			return true
		case "send-failed":
			close(frames)
			return false
		case "cancel":
			cancel()
		case "damage":
			qtClientWrite(t, c.point, "files/hwid", []byte("changed point"))
			rel, err := filepath.Rel(c.dir, filepath.Join(c.point, "files", "hwid"))
			qtClientOK(t, err)
			expected[filepath.ToSlash(rel)] = []byte("changed point")
		case "replace":
			archive = []byte("changed independently after export")
			qtClientWrite(t, dir, filepath.Base(out), archive)
		case "edit":
			qtClientSQL(t, c.dir, "INSERT INTO newer_content VALUES (10)")
			data, err := os.ReadFile(filepath.Join(c.dir, "crown.db"))
			qtClientOK(t, err)
			if bytes.Equal(data, expected["crown.db"]) {
				t.Fatal("missing intervening edit")
			}
			expected["crown.db"] = data
		case "stale":
			if oldConfirm == "" {
				t.Fatal("no earlier confirmation to replay")
			}
			token = oldConfirm
		case "wrong":
			if token[0] == '0' {
				token = "1" + token[1:]
			} else {
				token = "0" + token[1:]
			}
		case "repeat":
			if previous == "" {
				t.Fatal("no earlier frame to repeat")
			}
			frames <- previous
			close(frames)
			return true
		default:
			t.Fatal("unknown intervention")
		}
		if step.phase == "confirm" {
			oldConfirm = match[1]
		}
		previous = "CHOOSE 1 " + token + " " + action
		frames <- previous
		if sent == len(steps) {
			close(frames)
		}
		return true
	})
	if sent != len(steps) || ok != (want == "handover") || (err != nil) != (want == "error") {
		t.Fatalf("received %d/%d prompts, handover=%t, error=%t, want %s", sent, len(steps), ok, err != nil, want)
	}
	checkOwner()
	checkArchive()
	if !reflect.DeepEqual(expected, c.files(t)) {
		t.Fatal("configuration changed on exit")
	}
}

func TestQtReturnDialogReady(t *testing.T) {
	c := qtClientSeed(t)
	s, q := c.open(t)
	for _, tc := range []struct{ name, reply, want string }{
		{"keep", "keep", "stay"}, {"handover", "handover", "handover"},
		{"unknown", "other", "error"}, {"wrong-token", "wrong:handover", "error"},
		{"extra-field", "handover path", "error"}, {"whitespace", " handover", "error"},
		{"line-feed", "handover\n", "error"}, {"close", "close:", "error"},
		{"send-failure", "send-failed:", "error"}, {"no-restore", "restore", "error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			qtDialogRun(t, c, q, tc.want, qtDialogStep{"ready", tc.reply})
		})
	}
	t.Run("recheck-handover", func(t *testing.T) {
		qtDialogRun(t, c, q, "stay", qtDialogStep{"ready", "damage:handover"}, qtDialogStep{"failed", "keep"})
	})
	qtClientOK(t, s.Close())
	t.Run("closed-session", func(t *testing.T) {
		rival, err := storage.Acquire(c.dir, "gui")
		qtClientOK(t, err)
		defer rival.Release()
		qtDialogRun(t, c, q, "stay", qtDialogStep{"failed", "keep"})
		qtClientOK(t, storage.RequireHeld(rival, c.dir))
	})
}

func TestQtReturnDialogBlocked(t *testing.T) {
	c := qtClientSeed(t)
	_, q := c.open(t)
	qtDialogNewData(t, c)
	qtClientWrite(t, c.point, "files/hwid", []byte("damaged after open"))
	for _, tc := range []struct {
		name, want string
		script     []qtDialogStep
	}{
		{"keep", "stay", []qtDialogStep{{"blocked", "keep"}}},
		{"no-handover", "error", []qtDialogStep{{"blocked", "handover"}}},
		{"export-only", "stay", []qtDialogStep{{"blocked", "export"}, {"saved-blocked", "keep"}}},
		{"no-review", "error", []qtDialogStep{{"blocked", "export"}, {"saved-blocked", "review"}}},
	} {
		t.Run(tc.name, func(t *testing.T) { qtDialogRun(t, c, q, tc.want, tc.script...) })
	}
}

func TestQtReturnDialogIncompatible(t *testing.T) {
	c := qtClientSeed(t)
	_, q := c.open(t)
	qtDialogNewData(t, c)
	export := qtDialogStep{"incompatible", "export"}
	review := qtDialogStep{"saved", "review"}
	failed := qtDialogStep{"failed", "keep"}
	back := qtDialogStep{"confirm", "back"}
	for _, tc := range []struct {
		name, want string
		script     []qtDialogStep
	}{
		{"keep", "stay", []qtDialogStep{{"incompatible", "keep"}}},
		{"no-handover", "error", []qtDialogStep{{"incompatible", "handover"}}},
		{"no-export", "error", []qtDialogStep{{"incompatible", "restore"}}},
		{"save-only", "stay", []qtDialogStep{export, {"saved", "keep"}}},
		{"repeat", "error", []qtDialogStep{export, {"saved", "repeat:"}}},
		{"no-review", "error", []qtDialogStep{export, {"saved", "restore"}}},
		{"keep-at-confirm", "stay", []qtDialogStep{export, review, {"confirm", "keep"}}},
		{"close-at-confirm", "error", []qtDialogStep{export, review, {"confirm", "close:"}}},
		{"cancel-at-confirm", "error", []qtDialogStep{export, review, {"confirm", "cancel:restore"}}},
		{"send-failure", "error", []qtDialogStep{export, review, {"confirm", "send-failed:"}}},
		{"old-confirm", "error", []qtDialogStep{export, review, back, review, {"confirm", "stale:restore"}}},
		{"back", "stay", []qtDialogStep{export, review, back, {"saved", "keep"}}},
		{"existing-export", "stay", []qtDialogStep{{"incompatible", "existing:export"}, failed}},
		{"no-export-retry", "error", []qtDialogStep{{"incompatible", "existing:export"}, {"failed", "export"}}},
		{"replace-before-review", "stay", []qtDialogStep{export, {"saved", "replace:review"}, failed}},
		{"replace-before-restore", "stay", []qtDialogStep{export, review, {"confirm", "replace:restore"}, failed}},
		{"no-restore-retry", "error", []qtDialogStep{export, review, {"confirm", "replace:restore"}, {"failed", "restore"}}},
	} {
		t.Run(tc.name, func(t *testing.T) { qtDialogRun(t, c, q, tc.want, tc.script...) })
	}
}

// Each case that edits the saved point or the live database is independent.
func TestQtReturnDialogRecheck(t *testing.T) {
	for _, tc := range []struct {
		name   string
		script []qtDialogStep
	}{
		{"point-before-review", []qtDialogStep{{"incompatible", "export"}, {"saved", "damage:review"}, {"failed", "keep"}}},
		{"point-before-restore", []qtDialogStep{{"incompatible", "export"}, {"saved", "review"}, {"confirm", "damage:restore"}, {"failed", "keep"}}},
		{"new-row-after-export", []qtDialogStep{{"incompatible", "export"}, {"saved", "review"}, {"confirm", "edit:restore"}, {"failed", "keep"}}},
		{"restore", []qtDialogStep{{"incompatible", "export"}, {"saved", "review"}, {"confirm", "back"}, {"saved", "review"}, {"confirm", "restore"}, {"restored", "finish"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := qtClientSeed(t)
			s, q := c.open(t)
			qtDialogNewData(t, c)
			want := "stay"
			if tc.name == "restore" {
				want = "handover"
			}
			qtDialogRun(t, c, q, want, tc.script...)
			if want == "handover" {
				qtClientOK(t, s.Close())
				_, reopened := c.open(t)
				plan, err := reopened.Plan(t.Context())
				qtClientOK(t, err)
				if !plan.Compatible {
					t.Fatal("restored profile is not ready after reopening")
				}
			}
		})
	}
}

func TestQtReturnDialogDeviceChanged(t *testing.T) {
	c := qtClientSeed(t)
	_, q := c.open(t)
	qtDialogNewData(t, c)
	qtClientSQL(t, c.dir, "UPDATE settings SET value='current' WHERE key='device_id'")
	plan, err := q.Plan(t.Context())
	qtClientOK(t, err)
	if !plan.DeviceChanged || plan.Compatible {
		t.Fatal("identity change must be handled separately")
	}
	qtDialogRun(t, c, q, "stay", qtDialogStep{"blocked", "export"}, qtDialogStep{"saved-blocked", "keep"})
	qtDialogRun(t, c, q, "error", qtDialogStep{"blocked", "restore"})
}
