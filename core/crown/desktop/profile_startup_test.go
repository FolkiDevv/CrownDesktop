package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"

	"ThroneCore/crown/desktop/routing"
)

type fakeLogin struct {
	enabled, ignore, fail, conflict bool
	writes                          int
}

func (f *fakeLogin) Enabled() (bool, error) {
	if f.conflict {
		return false, errors.New("other installation")
	}
	return f.enabled, nil
}
func (f *fakeLogin) Set(v bool) error {
	f.writes++
	if f.fail {
		return errors.New("cannot update")
	}
	if !f.ignore {
		f.enabled = v
	}
	return nil
}

func TestStartupLoginConfirmationAndIsolation(t *testing.T) {
	ctx := t.Context()
	w := &profileWindow{source: ProfileSource{systemDir: "fake", library: &profileLibrary{}}}
	w.state.Visible = true
	item := &fakeLogin{}
	w.startupItem = item
	w.startupRevision = 1
	for _, bad := range []string{
		`{}`, `{"login":true}`, `{"revision":"1","login":null}`, `{"revision":"1","login":"true"}`,
		`{"revision":"1","login":true,"connect":false}`, `{"revision":"1","login":true,"login":false}`,
		`{"revision":"1","other":true}`, `{"revision":"1","connect":true}`, `{"revision":"0","login":true}`,
	} {
		w.startupCommand(ctx, []byte(bad))
		if w.startupDone != nil {
			t.Fatalf("accepted %s", bad)
		}
	}
	const enable = `{"revision":"1","login":true}`
	w.state.Visible = false
	w.startupCommand(ctx, []byte(enable))
	w.state.Visible = true
	w.source.library.options.allowPlan = localRelayPlan
	w.startupCommand(ctx, []byte(enable))
	if w.startupDone != nil || item.writes != 0 {
		t.Fatal("hidden or stand write")
	}
	w.source.library.options.allowPlan = nil
	w.startupCommand(ctx, []byte(enable))
	var p pagesView
	w.startupPages(&p)
	if !p.Startup.Saving || p.Startup.Login {
		t.Fatal("optimistic login state")
	}
	w.closeStartup()
	if !w.startupState.Login || item.writes != 1 || w.startupState.Error != "" {
		t.Fatal(w.startupState)
	}
	w.startupCommand(ctx, []byte(enable))
	if w.startupDone != nil {
		t.Fatal("replayed write")
	}
	for _, mode := range []string{"fail", "ignore", "disable", "external"} {
		item.fail, item.ignore, item.conflict = mode == "fail", mode == "ignore", mode == "external"
		w.startupPages(&p)
		data, _ := json.Marshal(map[string]any{"revision": p.Startup.Revision, "login": !p.Startup.Login})
		w.startupCommand(ctx, data)
		w.closeStartup()
		switch mode {
		case "fail", "ignore":
			if !w.startupState.Login || w.startupState.Error != "login" {
				t.Fatal(mode, w.startupState)
			}
		case "disable":
			if w.startupState.Login || w.startupState.Error != "" {
				t.Fatal(mode, w.startupState)
			}
		case "external":
			if item.writes != 4 || w.startupState.LoginNote != "conflict" {
				t.Fatal(mode, w.startupState)
			}
		}
	}
}

func TestStartupPrivateConsent(t *testing.T) {
	ctx := t.Context()
	dir := filepath.Join(t.TempDir(), "copy")
	w := repairFixture(t, dir) // isolated VM policy, synthetic SQLite only
	prefs, err := readInterfaceSettings(ctx, w.source.DB)
	if err != nil {
		t.Fatal(err)
	}
	w.preferences = profilePreferences{current: prefs, desired: prefs}
	w.openStartup(ctx)
	var exists bool
	if w.startupState.Connect || w.startupItem != nil || w.source.DB.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='crown_startup')").Scan(&exists) != nil || exists {
		t.Fatal("default startup state")
	}
	importText(t, w, libA)
	var p pagesView
	w.startupPages(&p)
	if p.Startup.ConnectNote != "profile" || p.Startup.LoginNote != "unsupported" {
		t.Fatal(*p.Startup)
	}
	prefs.Onboarded = true
	w.saveSettings(prefs)
	w.flushSettings()
	w.startupPages(&p)
	if p.Startup.ConnectNote != "" {
		t.Fatal(*p.Startup)
	}
	if saveStartup(ctx, w.source.DB, w.list.generation-1, true) {
		t.Fatal("stale revision saved")
	}
	request, _ := json.Marshal(map[string]any{"revision": p.Startup.Revision, "connect": true})
	w.startupCommand(ctx, request)
	w.closeStartup()
	if !w.startupState.Connect || w.startupPending || w.cancel != nil {
		t.Fatal("enabling must not connect now", w.startupState)
	}
	if err := w.source.DB.Close(); err != nil {
		t.Fatal(err)
	}
	next := repairFixture(t, dir)
	next.preferences.current, err = readInterfaceSettings(ctx, next.source.DB)
	if err != nil {
		t.Fatal(err)
	}
	next.openStartup(ctx)
	next.prepareStartup("TRAY")
	if !next.consumeStartup(ctx, profileProtocol, 0) || next.consumeStartup(ctx, profileProtocol, 0) {
		t.Fatal("not eligible exactly once", next.startupState)
	}
	next.list.port = 0
	next.startupCommand(ctx, []byte(`{"revision":"1","connect":false}`))
	next.closeStartup()
	if on, e := readStartup(ctx, next.source.DB); e != nil || on {
		t.Fatal("could not opt out without a usable server")
	}
}

func TestStartupEligibility(t *testing.T) {
	ctx := t.Context()
	for _, test := range []string{"ok", "auto", "country", "unconfirmed", "import", "reopen", "v2", "cancelled", "stale", "blocked", "empty", "lost", "unavailable", "setup", "tun", "kill", "pending", "error"} {
		t.Run(test, func(t *testing.T) {
			w := profileWindow{source: ProfileSource{library: &profileLibrary{}, systemDir: "fake"}}
			w.list.port, w.list.generation = 2080, 1
			w.list.view.Servers.Subscriptions = []routing.Server{{ID: 1, Group: 3, Country: "DE", Key: "synthetic"}}
			w.preferences.current.Onboarded = true
			w.state.Phase = "ready"
			w.startupState.Connect = true
			w.startupRevision, w.startupGeneration = 1, 1
			action, version, attempt := "SHOW", profileProtocol, 0
			c := routing.ServerChoice(1)
			op, cancel := context.WithCancel(ctx)
			defer cancel()
			switch test {
			case "auto":
				c = routing.AutoChoice()
			case "country":
				c = routing.CountryChoice(3, "DE")
			case "unconfirmed":
				w.startupState.Connect = false
			case "import":
				action = "crown://addsub"
			case "reopen":
				attempt = 1
			case "v2":
				version = 2
			case "cancelled":
				cancel()
			case "stale":
				w.list.generation++
			case "blocked":
				w.state.Phase = "stopping"
			case "empty":
				w.list.port = 0
			case "lost":
				c = routing.ServerChoice(2)
			case "unavailable":
				w.list.view.Servers.Subscriptions[0].Key = ""
			case "setup":
				w.preferences.current.Onboarded = false
			case "tun":
				w.list.protection.Tun = true
			case "kill":
				w.list.protection.KillSwitch = true
			case "pending":
				w.choiceDone = make(chan choiceResult)
			case "error":
				w.state.Error = "restore_required"
			}
			w.list.view.Selection = routing.Resolve(c, w.list.view.Servers)
			w.list.view.State.Choice = c.Encode()
			w.prepareStartup(action)
			want := test == "ok" || test == "auto" || test == "country"
			if w.consumeStartup(op, version, attempt) != want || w.consumeStartup(ctx, profileProtocol, 0) {
				t.Fatal("unexpected startup decision")
			}
		})
	}
}
