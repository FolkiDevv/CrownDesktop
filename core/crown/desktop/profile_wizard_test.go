package desktop

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"ThroneCore/crown/desktop/storage"
)

type wizardTrial struct {
	root   string
	before func(phase string)
	dialog transitionDialog
	want   error
}

func (trial wizardTrial) run(t *testing.T, steps ...string) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	seen := map[string]bool{}
	token := regexp.MustCompile("^[0-9a-f]{32}$")
	frames := make(chan string, 1)
	closed, sent, dialogs := 0, 0, 0
	var last string
	w := qtWizard{frames: frames}
	w.closeUI = func() {
		closed++
		if w.q != nil && !w.q.session.Lock.Held() {
			t.Fatal("released lock before wizard exit")
		}
	}
	w.dialog = func(q *QtReturn, ctx context.Context, path string) (bool, error) {
		if trial.dialog == nil || closed != 1 || q != w.q || !q.session.Lock.Held() {
			t.Fatal("unexpected renderer or owner")
		}
		dialogs++
		return trial.dialog(q, ctx, path)
	}
	w.send = func(line string) bool {
		parts := strings.SplitN(line, " ", 4)
		if sent >= len(steps) || closed != 0 || len(line) >= frameLimit || len(parts) != 4 ||
			parts[0] != "WIZARD" || parts[1] != "1" || !token.MatchString(parts[2]) || seen[parts[2]] {
			t.Fatal("unexpected wizard frame, size or token")
		}
		id := parts[2]
		seen[id] = true
		want, action, found := strings.Cut(steps[sent], " -> ")
		sent++
		if !found || parts[3] != want {
			t.Fatalf("frame %d expected %s, got %s", sent, want, parts[3])
		}
		if w.q != nil {
			qtClientOK(t, storage.RequireHeld(w.q.session.Lock, filepath.Join(trial.root, "config")))
		}
		if trial.before != nil {
			trial.before(w.phase)
		}
		switch action {
		case "!replay":
			frames <- last
			return true
		case "!cancel":
			cancel()
			return true
		case "!eof":
			close(frames)
			return true
		case "!send":
			return false
		}
		last = "CHOOSE 1 " + id + " " + action
		frames <- last
		return true
	}
	err := w.serve(ctx, trial.root)
	if !errors.Is(err, trial.want) || sent != len(steps) || closed != 1 ||
		dialogs > 1 || (dialogs == 1) != (trial.dialog != nil) || w.q != nil && w.q.session.Lock.Held() {
		t.Fatalf("wizard result %v, frames %d/%d, close %d, dialogs %d", err, sent, len(steps), closed, dialogs)
	}
}

func wizardPage(phase, current, other string, index, count int) string {
	return fmt.Sprintf("%s %x %x %d %d", phase, current, other, index, count)
}

func TestQtWizardReadOnly(t *testing.T) {
	root, c := transitionFixture(t)
	trial := wizardTrial{root: root}
	for _, tc := range []struct{ method, route, phase string }{
		{"proxy_only", "custom", "intro"},
		{"tun", "custom", "unsupported-method"},
		{"proxy_only", "smart", "unsupported-route"},
	} {
		raw := strings.NewReplacer("proxy_only", tc.method, "custom", tc.route).Replace(qtClientPrefs)
		qtClientWrite(t, c.dir, "crown.json", []byte(raw))
		before := c.files(t)
		trial.run(t, tc.phase+" -> exit")
		if _, err := os.Lstat(filepath.Join(c.dir, ".lock")); !os.IsNotExist(err) || !reflect.DeepEqual(before, c.files(t)) {
			t.Fatal("changed the profile before consent")
		}
	}
	qtClientWrite(t, c.dir, "crown.json", []byte(qtClientPrefs))
	qtClientSQL(t, c.dir, "INSERT INTO settings VALUES ('kill_switch','true')")
	trial.run(t, "unsupported -> exit")
	entries, err := os.ReadDir(root)
	qtClientOK(t, err)
	if len(entries) != 1 || entries[0].Name() != "config" {
		t.Fatal("left preflight copies or pin")
	}
}

func TestQtWizardSelectionAndReturn(t *testing.T) {
	root, c := transitionFixture(t)
	trial := wizardTrial{root: root}
	initial := c.files(t)
	first := wizardPage("pick", "First #41", "Middle #602", 1, 2)
	last := wizardPage("pick", "First #41", "Last #9009", 2, 2)
	changed := wizardPage("changed", "Middle #602", "First #41", 1, 2)
	trial.before = func(phase string) {
		if phase == "intro" {
			if _, err := os.Lstat(filepath.Join(c.dir, ".lock")); !os.IsNotExist(err) {
				t.Fatal("lock before consent")
			}
			return
		}
		if rival, err := storage.Open(c.dir); !errors.Is(err, storage.ErrBusy) {
			if rival != nil {
				rival.Close()
			}
			t.Fatal("picker allowed a second owner")
		}
		if phase == "pick" && !bytes.Equal(initial["crown.json"], c.files(t)["crown.json"]) {
			t.Fatal("paging changed the selected server")
		}
	}
	trial.run(t, "intro -> begin", first+" -> prev", last+" -> next", first+" -> next", last+" -> prev", first+" -> select", changed+" -> exit")
	trial.before = nil
	want := strings.Replace(qtClientPrefs, "\n  \"server_choice\" : \"server:41\"", "\n  \"server_choice\" : \"server:602\"", 1)
	after := c.files(t)
	if string(after["crown.json"]) != want || !bytes.Equal(initial["crown.db"], after["crown.db"]) {
		t.Fatal("wrong selection or database edit")
	}
	pin := filepath.Join(root, "return.ref")
	ref, err := readTransitionPin(pin)
	qtClientOK(t, err)
	trial.run(t, "resume -> begin", wizardPage("pick", "Middle #602", "First #41", 1, 2)+" -> exit")
	trial.dialog = func(q *QtReturn, ctx context.Context, path string) (bool, error) {
		if path != "" || q.returnPhase(ctx) != "ready" || q.point.Reference() != ref {
			t.Fatal("compatible return changed the pin or chose an export")
		}
		return false, nil
	}
	trial.run(t, "resume -> return")
	if now, err := readTransitionPin(pin); err != nil || now != ref {
		t.Fatal("pin lost after refusal")
	}
	trial.dialog = func(q *QtReturn, ctx context.Context, path string) (bool, error) {
		if path != "" || q.point.Reference() != ref {
			t.Fatal("wrong point on re-entry")
		}
		return true, nil
	}
	trial.run(t, "resume -> begin", wizardPage("pick", "Middle #602", "First #41", 1, 2)+" -> return")
	if _, err := os.Lstat(pin); !os.IsNotExist(err) || !reflect.DeepEqual(after, c.files(t)) {
		t.Fatal("handover did not retire only the pin")
	}
	wizardTrial{root: root}.run(t, "failed -> exit")
}

func TestQtWizardArchive(t *testing.T) {
	root, c := transitionFixture(t)
	_, err := RunQtTransition(t.Context(), "select", 41, 602, "")
	qtClientOK(t, err)
	qtDialogNewData(t, c)
	qtClientWrite(t, root, "taken.thrn", []byte("independent"))
	before := c.files(t)
	name := func(leaf string) string { return "name " + hex.EncodeToString([]byte(leaf)) }
	trial := wizardTrial{root: root}
	trial.run(t, "limited -> return", "archive -> exit")
	trial.dialog = func(q *QtReturn, ctx context.Context, path string) (bool, error) {
		if q.returnPhase(ctx) != "incompatible" || path != filepath.Join(root, "снимок_42.thrn") {
			t.Fatal("unexpected entry to the return dialog")
		}
		in := make(chan string, 1)
		count := 0
		ok, err := q.serveReturnDialog(ctx, path, in, func(line string) bool {
			fields := strings.Split(line, " ")
			if len(fields) != 4 || count > 1 {
				t.Fatal("unexpected return request")
			}
			step := []qtDialogStep{{"incompatible", "export"}, {"saved", "keep"}}[count]
			count++
			if fields[3] != step.phase {
				t.Fatal("wrong return phase")
			}
			in <- "CHOOSE 1 " + fields[2] + " " + step.reply
			return true
		})
		if count != 2 || ok || err != nil {
			t.Fatal("return after export")
		}
		return ok, err
	}
	trial.run(t, "limited -> return", "archive -> "+name("../outside.thrn"), "invalid -> "+name("taken.thrn"),
		"taken -> "+name(strings.Repeat("x", 196)+".thrn"), "invalid -> "+name("снимок_42.thrn"))
	data, err := os.ReadFile(filepath.Join(root, "снимок_42.thrn"))
	qtClientOK(t, err)
	qtDialogArchive(t, data)
	old, err := os.ReadFile(filepath.Join(root, "taken.thrn"))
	qtClientOK(t, err)
	if string(old) != "independent" || !reflect.DeepEqual(before, c.files(t)) {
		t.Fatal("export overwrote data")
	}
	if _, err := readTransitionPin(filepath.Join(root, "return.ref")); err != nil {
		t.Fatal("cancelled return lost pin")
	}
}

func TestQtWizardSingleBusyAndChangedData(t *testing.T) {
	t.Run("single", func(t *testing.T) {
		root, c := transitionFixture(t)
		qtClientSQL(t, c.dir, "DELETE FROM profiles WHERE id IN (602,9009); UPDATE groups SET profiles_json='[41,77]' WHERE id=1")
		wizardTrial{root: root}.run(t, "intro -> begin", "single -> exit")
	})
	t.Run("busy", func(t *testing.T) {
		root, c := transitionFixture(t)
		rival, err := storage.Acquire(c.dir, "gui")
		qtClientOK(t, err)
		defer rival.Release()
		wizardTrial{root: root}.run(t, "intro -> begin", "busy -> exit")
		if _, err := os.Lstat(filepath.Join(root, "return.ref")); !os.IsNotExist(err) {
			t.Fatal("created a pin for an occupied profile")
		}
	})
	t.Run("stale", func(t *testing.T) {
		root, c := transitionFixture(t)
		before := c.files(t)
		trial := wizardTrial{root: root, before: func(phase string) {
			if phase == "pick" {
				qtClientSQL(t, c.dir, "UPDATE profiles SET name='Renamed' WHERE id=602")
			}
		}}
		trial.run(t, "intro -> begin", wizardPage("pick", "First #41", "Middle #602", 1, 2)+" -> select", "failed -> exit")
		if !bytes.Equal(before["crown.json"], c.files(t)["crown.json"]) {
			t.Fatal("stale selection was persisted")
		}
	})
	t.Run("missing pin", func(t *testing.T) {
		root, c := transitionFixture(t)
		_, err := RunQtTransition(t.Context(), "select", 41, 602, "")
		qtClientOK(t, err)
		before := c.files(t)
		trial := wizardTrial{root: root, before: func(phase string) {
			if phase == "resume" {
				qtClientOK(t, os.Remove(filepath.Join(root, "return.ref")))
			}
		}}
		trial.run(t, "resume -> begin", "failed -> exit")
		if !reflect.DeepEqual(before, c.files(t)) {
			t.Fatal("missing pin triggered a new backup")
		}
	})
	t.Run("swapped root", func(t *testing.T) {
		root, c := transitionFixture(t)
		trial := wizardTrial{root: root, before: func(phase string) {
			if phase == "intro" {
				qtClientOK(t, os.Rename(root, root+"-prior"))
				qtClientWrite(t, c.dir, "crown.json", []byte(qtClientPrefs))
			}
		}}
		trial.run(t, "intro -> begin", "failed -> exit")
		if _, err := os.Lstat(filepath.Join(c.dir, ".lock")); !os.IsNotExist(err) {
			t.Fatal("opened a different config after consent")
		}
	})
}

func TestQtWizardProtocol(t *testing.T) {
	root, c := transitionFixture(t)
	trial := wizardTrial{root: root, want: errUI}
	for _, action := range []string{"begin ", "select", "return", "!send", "!eof", strings.Repeat("x", frameLimit)} {
		trial.run(t, "intro -> "+action)
	}
	wizardTrial{root: root, want: context.Canceled}.run(t, "intro -> !cancel")
	if _, err := os.Lstat(filepath.Join(c.dir, ".lock")); !os.IsNotExist(err) {
		t.Fatal("malformed input acquired the profile")
	}
	page := wizardPage("pick", "First #41", "Middle #602", 1, 2)
	trial.run(t, "intro -> begin", page+" -> !replay")
	trial.run(t, "resume -> begin", page+" -> select 9009")
	if string(c.files(t)["crown.json"]) != qtClientPrefs {
		t.Fatal("accepted replay or injected ID")
	}
}

func TestQtWizardLabel(t *testing.T) {
	for _, raw := range []string{"", "\U0001f308", strings.Repeat("Я", 100), "A\tB\nC\u061c\u200e\u200f\u2028\u202e\u2066\u2069", "https://secret.test", "C:\\private"} {
		name := wizardLabel(raw, 2147483647)
		if len(name) > 80 || !utf8.ValidString(name) || !strings.HasSuffix(name, "#2147483647") ||
			strings.ContainsAny(name, "\t\n\u061c\u200e\u200f\u2028\u202e\u2066\u2069") || strings.Contains(name, "secret") || strings.Contains(name, "private") {
			t.Fatal("unsafe or ambiguous label")
		}
	}
}

// Qt persists its default local DNS service even when only the JSON choice
// changes. The wizard hands that setting back to Qt without opening a port.
func TestQtWizardNativeDNS(t *testing.T) {
	root, c := transitionFixture(t)
	qtClientSQL(t, c.dir, `INSERT INTO settings VALUES
 ('core_dns_in_port','5533'),('core_dns_in_lan','false'),('core_box_clash_api','-9090'),
 ('remote_dns','https://8.8.8.8/dns-query'),('direct_dns','localhost'),('enable_dns_routing','true'),
 ('inbound_auth','false'),('random_inbound_port','false'),('disable_mixed_inbound','false'),
 ('kill_switch','false'),('remote_api_enable','false'),('use_dns_object','false'),
 ('custom_inbound','{"inbounds": []}'),('custom_route','{"rules": []}'),
 ('exit_through','server'),('enable_ntp','false'),('fakedns','false')`)
	before := c.files(t)
	trial := wizardTrial{root: root}
	trial.run(t, "intro -> begin", wizardPage("pick", "First #41", "Middle #602", 1, 2)+" -> select",
		wizardPage("changed", "Middle #602", "First #41", 1, 2)+" -> exit")
	trial.run(t, "resume -> begin", wizardPage("pick", "Middle #602", "First #41", 1, 2)+" -> exit")
	after := c.files(t)
	want := strings.Replace(qtClientPrefs, "\n  \"server_choice\" : \"server:41\"", "\n  \"server_choice\" : \"server:602\"", 1)
	if string(after["crown.json"]) != want || !bytes.Equal(before["crown.db"], after["crown.db"]) {
		t.Fatal("selection changed the database or unexpected preferences")
	}
}
