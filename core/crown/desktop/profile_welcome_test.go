package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ThroneCore/crown/desktop/game"
	"ThroneCore/crown/desktop/telemetryclient"
	"ThroneCore/crown/subscription"
)

func welcomeWindow(t *testing.T, dir string, vm bool) *profileWindow {
	t.Helper()
	ctx := t.Context()
	s, err := freshSource(ctx, dir, freshOptions(vm))
	if err != nil {
		t.Fatal(err)
	}
	s.systemDir = dir
	t.Cleanup(func() { s.DB.Close() })
	list, err := s.load(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	w := &profileWindow{source: s, list: list}
	p, err := readInterfaceSettings(ctx, s.DB)
	if err != nil {
		t.Fatal(err)
	}
	w.preferences = profilePreferences{current: p, desired: p}
	w.runner = game.New(t.TempDir())
	t.Cleanup(w.runner.Close)
	w.telemetry = telemetryclient.New(ctx, telemetryclient.Options{})
	t.Cleanup(w.telemetry.Close)
	t.Cleanup(w.stopImport)
	t.Cleanup(w.dismissWelcome)
	w.scheduleRefresh(ctx)
	w.idle()
	w.state.Visible = true
	return w
}
func welcomeStart(t *testing.T, w *profileWindow) *os.File {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("no inheritable guard on Windows")
	}
	r := w.prepareWelcome(t.Context(), "SHOW")
	if r == nil {
		t.Fatal("no launch opportunity")
	}
	t.Cleanup(func() { r.Close() })
	w.greetWelcome(t.Context(), profileProtocol, 0)
	if w.welcome.view == nil || w.welcome.view.Stage != "wait" {
		t.Fatal("no first welcome")
	}
	return r
}

func welcomeSend(t *testing.T, w *profileWindow, token, op string, v any) {
	t.Helper()
	body, err := json.Marshal(map[string]any{"welcome": map[string]any{"token": token, op: v}})
	if err != nil {
		t.Fatal("encoding")
	}
	c, err := profileCommand(`{"id":2,"action":"pages","value":`+string(body)+"}", 1, profileProtocol, true)
	if err != nil {
		t.Fatal("wire rejected")
	}
	w.clientCommand(t.Context(), c)
}

func welcomeQuestion(t *testing.T, w *profileWindow, input string) *welcomeView {
	t.Helper()
	start := w.welcome.view
	welcomeSend(t, w, start.Token, "ready", true)
	read := w.welcome.view
	if read == nil || read.Token == start.Token || read.Stage != "read" {
		t.Fatal("not granted")
	}
	welcomeSend(t, w, read.Token, "text", input)
	view := w.welcome.view
	if view == nil || view.Stage != "question" || view.Token == read.Token || w.question == 0 || w.pending == nil || w.importDone != nil || w.cancel != nil || w.queue.Len() != 1 {
		t.Fatal("expected one bound question")
	}
	return view
}

func TestFirstWelcomeClipboardOffer(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "fresh")
	w := welcomeWindow(t, dir, false)
	// A fake transport must stay idle throughout preview and dismissal.
	const allowed = "https://panel.example.test/sub?token=test-only"
	w.source.library.options.AllowURL = func(s string) bool { return s == allowed }
	count := intervalReply(&w.source.library.options.Fetcher, 200, "", libA)
	welcomeStart(t, w)
	view := welcomeQuestion(t, w, allowed)
	q := w.question
	lines, err := w.frames(profileProtocol)
	if err != nil || len(lines) != 1 || !strings.Contains(lines[0], "panel.example.test") || strings.Contains(lines[0], "test-only") || strings.Contains(lines[0], "/sub?") || count.Load() != 0 || w.list.generation != 1 {
		t.Fatal("preview was not private")
	}
	w.answer(t.Context(), q, true)
	if w.importDone != nil {
		t.Fatal("unbound approval")
	}
	welcomeSend(t, w, view.Token, "dismiss", true)
	welcomeSend(t, w, view.Token, "confirm", q)
	if w.pending != nil || w.cancel != nil || w.importDone != nil || count.Load() != 0 || w.list.generation != 1 {
		t.Fatal("dismissal applied")
	}
	w.greetWelcome(t.Context(), profileProtocol, 1)
	if w.prepareWelcome(t.Context(), "SHOW") != nil || w.welcome.view != nil {
		t.Fatal("replacement rearmed")
	}
	if w.source.DB.Close() != nil {
		t.Fatal("close")
	}
	next := welcomeWindow(t, dir, false)
	if next.prepareWelcome(t.Context(), "SHOW") != nil {
		t.Fatal("reappeared after dismissal")
	}
	importText(t, next, libA)
}
func TestFirstWelcomeConfirmedProviderFailure(t *testing.T) {
	w := welcomeWindow(t, filepath.Join(t.TempDir(), "fresh"), false)
	var calls atomic.Int32
	w.source.library.options.Fetcher.DialContext = func(_ context.Context, _, addr string) (net.Conn, error) {
		if addr != "panel.example.test:443" {
			t.Error("wrong target")
		}
		calls.Add(1)
		return nil, io.ErrClosedPipe
	}
	welcomeStart(t, w)
	v := welcomeQuestion(t, w, "https://panel.example.test/sub?token=test-only")
	q := w.question
	if calls.Load() != 0 {
		t.Fatal("preview dialed")
	}
	welcomeSend(t, w, v.Token, "confirm", q)
	importWait(t, w)
	welcomeSend(t, w, v.Token, "confirm", q)
	if calls.Load() != 1 || w.importDone != nil || w.cancel != nil || w.list.generation != 1 || w.state.Phase != "empty" || w.state.Error != "" || additionPages(t, w).SubscriptionAddFailed == nil {
		t.Fatal("failed confirmation retried or committed")
	}
}

func TestFirstWelcomeConfirmedOnce(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "fresh")
	w := welcomeWindow(t, dir, false)
	welcomeStart(t, w)
	v := welcomeQuestion(t, w, libA)
	q := w.question
	lines, err := w.frames(profileProtocol)
	if err != nil || len(lines) != 1 || strings.Contains(lines[0], "one.example") || strings.Contains(lines[0], "ss://") || !strings.Contains(lines[0], `"pending_count":1`) {
		t.Fatal("unsafe local projection")
	}
	welcomeSend(t, w, v.Token, "confirm", q)
	welcomeSend(t, w, v.Token, "confirm", q)
	if w.importDone == nil || w.cancel != nil {
		t.Fatal("expected one import")
	}
	importWait(t, w)
	if w.list.generation != 2 || len(w.list.rows) == 0 || w.pending != nil || w.cancel != nil {
		t.Fatal("no committed import")
	}
	var b []byte
	var s subscription.State
	if w.source.DB.QueryRow("SELECT records FROM crown_records").Scan(&b) != nil || json.Unmarshal(b, &s) != nil || len(s.Groups) != 1 || len(s.Groups[0].Records) != 1 || s.Groups[0].Records[0].Raw != libA {
		t.Fatal("wrong plan")
	}
	if w.source.DB.Close() != nil {
		t.Fatal("close")
	}
	next := welcomeWindow(t, dir, false)
	if next.prepareWelcome(t.Context(), "SHOW") != nil {
		t.Fatal("offered after import")
	}
	if err := runRemoval(t, next, cardChange{Action: "remove", ID: personalHandle(next.list.view.Servers.Own[0].ID)}); err != nil {
		t.Fatal(err)
	}
	if next.source.DB.Close() != nil {
		t.Fatal("close")
	}
	empty := welcomeWindow(t, dir, false)
	if empty.state.Phase != "empty" || empty.prepareWelcome(t.Context(), "SHOW") != nil {
		t.Fatal("offered after removal")
	}
	importText(t, empty, libB)
}
func TestFirstWelcomeIneligible(t *testing.T) {
	for _, name := range []string{"vm", "hidden", "tray", "external", "existing", "onboarded", "seen", "declined", "migrated", "revision", "queued", "previous", "replacement", "otherVersion"} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "fresh")
			if name == "existing" {
				if err := os.Mkdir(dir, 0700); err != nil {
					t.Fatal(err)
				}
			}
			w := welcomeWindow(t, dir, name == "vm")
			action := "SHOW"
			switch name {
			case "hidden":
				w.state.Visible = false
			case "tray":
				action = "TRAY"
			case "external":
				action = "crown://addsub"
			case "onboarded":
				w.preferences.desired.Onboarded = true
			case "seen", "declined":
				if _, err := w.source.DB.Exec("INSERT INTO settings VALUES(?,?)", "import_clipboard_"+name, "present"); err != nil {
					t.Fatal(err)
				}
			case "migrated":
				if _, err := w.source.DB.Exec("UPDATE crown_library SET prefs=?", []byte(`{"import_clipboard_seen":"old"}`)); err != nil {
					t.Fatal(err)
				}
			case "revision":
				if _, err := w.source.DB.Exec("UPDATE crown_library SET revision=2"); err != nil {
					t.Fatal(err)
				}
			case "queued":
				w.enqueue("crown://addsub?url=https%3A%2F%2Fpanel.example.test%2Foffer", subscription.SourceLink)
			case "previous":
				w.greeted = true
			}
			if r := w.prepareWelcome(t.Context(), action); r != nil {
				defer r.Close()
				if name != "replacement" && name != "otherVersion" {
					t.Fatal("unexpected permission")
				}
			}
			version, attempt := profileProtocol, 0
			if name == "replacement" {
				attempt = 1
			}
			if name == "otherVersion" {
				version = 2
			}
			w.greetWelcome(t.Context(), version, attempt)
			if w.welcome.view != nil || w.prepareWelcome(t.Context(), "SHOW") != nil {
				t.Fatal("unexpected grant")
			}
		})
	}
	for _, key := range []string{"CROWN_LIBRARY_TEST_VM", "CROWN_PROFILE_TEST_VM", "CROWN_WINDOW_TEST_VM", "CROWN_NO_CLIPBOARD", "CROWN_OFFLINE", "CI"} {
		if welcomeEnvironment(func(k string) (string, bool) { return "", k == key }) {
			t.Fatal("ignored isolation marker", key)
		}
	}
}
func TestFirstWelcomeRaces(t *testing.T) {
	for _, name := range []string{"activation", "late", "expired", "revision", "unfocused", "mismatch", "replacement", "wrongID", "dismiss"} {
		t.Run(name, func(t *testing.T) {
			w := welcomeWindow(t, filepath.Join(t.TempDir(), "new"), false)
			r := welcomeStart(t, w)
			v := welcomeQuestion(t, w, libA)
			q := w.question
			switch name {
			case "activation":
				w.welcome.guard.revoke()
				if _, err := r.Read(make([]byte, 1)); err != io.EOF {
					t.Fatal("stale grant still readable")
				}
			case "late":
				w.enqueue("crown://addsub?url=https%3A%2F%2Fpanel.example.test%2Foffer", subscription.SourceLink)
				if w.question == q || w.pending == nil {
					t.Fatal("external activation lost")
				}
			case "expired":
				w.welcome.expires = time.Time{}
			case "revision":
				if _, err := w.source.DB.Exec("UPDATE crown_library SET revision=2"); err != nil {
					t.Fatal(err)
				}
			case "unfocused":
				w.state.Visible = false
			case "mismatch":
				v = &welcomeView{Token: strings.Repeat("a", 32)}
			case "replacement":
				w.dismissWelcome()
			case "wrongID":
				q++
			case "dismiss":
				welcomeSend(t, w, v.Token, "dismiss", true)
			}
			welcomeSend(t, w, v.Token, "confirm", q)
			if w.importDone != nil || w.cancel != nil || w.list.generation != 1 || w.fetching != "" {
				t.Fatal("stale answer applied")
			}
		})
	}
}
func TestFirstWelcomeRejected(t *testing.T) {
	for _, input := range []string{"unrelated text", "https://panel.example.test/", libA + "\n" + libB, "crown://route", "https://user:pass@bad.example.test/", "anytls://example.test:443", "file:///tmp/config", "http://example.test/sub"} {
		w := welcomeWindow(t, filepath.Join(t.TempDir(), "new"), false)
		welcomeStart(t, w)
		welcomeSend(t, w, w.welcome.view.Token, "ready", true)
		token := w.welcome.view.Token
		welcomeSend(t, w, token, "text", input)
		welcomeSend(t, w, token, "text", libA)
		if w.welcome.view != nil || w.pending != nil || w.importDone != nil || w.list.generation != 1 || w.state.Error != "" {
			t.Fatal("invalid input was not silent")
		}
	}
}
func TestFirstWelcomeWire(t *testing.T) {
	for _, field := range []string{`"ready":false`, `"dismiss":null`, `"text":""`, `"confirm":0`, `"confirm":-1`, `"confirm":1,"text":"x"`, `"ready":true,"ready":true`, `"text":"` + strings.Repeat("a", 4097) + `"`, `"retry":true`} {
		line := fmt.Sprintf(`{"id":2,"action":"pages","value":{"welcome":{"token":"0123456789abcdef0123456789abcdef",%s}}}`, field)
		if _, err := profileCommand(line, 1, profileProtocol, true); err == nil {
			t.Fatal("bad welcome wire")
		}
	}
}
