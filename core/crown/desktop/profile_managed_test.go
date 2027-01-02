package desktop

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"ThroneCore/crown/desktop/catalog"
	"ThroneCore/crown/desktop/routing"
	"ThroneCore/crown/subscription"
)

func managedFixture(t testing.TB, body *string) (*profileWindow, func()) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, _ *http.Request) {
		out.Header().Set("Profile-Title", "Desk")
		out.Write([]byte(*body))
	}))
	t.Cleanup(server.Close)
	ctx := t.Context()
	dir := sqliteFixtureDir(t, "library")
	options := freshOptions(false)
	options.AllowURL = func(u string) bool { return u == server.URL }
	src, err := freshSource(ctx, dir, options)
	if err != nil {
		t.Fatal(err)
	}
	src.systemDir = dir
	t.Cleanup(func() { src.DB.Close() })
	w := &profileWindow{source: src}
	w.list, err = src.load(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	refresh := func() {
		t.Helper()
		next, notice, err := src.importProfiles(ctx, w.list, subscription.Classify(server.URL, subscription.SourceText), 0)
		if err != nil || notice != "" {
			t.Fatal("import", err, notice)
		}
		w.list = next
		w.idle()
	}
	refresh()
	return w, refresh
}

// The benchmark uses a real private SQLite library but starts no process.
// Include the durable write on each alternating choice and measure startup
// planning separately, including fresh membership and credential checks.
func BenchmarkManagedLibrary(b *testing.B) {
	var urls strings.Builder
	for i := range 1002 {
		fmt.Fprintf(&urls, "ss://YWVzLTEyOC1nY206cGFzcw@relay.example.test:%d#DE-%d\n", 1000+i, i)
	}
	body := urls.String()
	w, _ := managedFixture(b, &body)
	if len(w.list.ids) != 1002 || len(w.list.choices) != 2 {
		b.Fatal("fixture size", len(w.list.ids), len(w.list.choices))
	}
	ctx := b.Context()
	selectChoice := func(b *testing.B) {
		key := w.list.rows[0].ID
		if w.list.rows[0].Selected {
			key = w.list.rows[1].ID
		}
		choice := w.list.choices[key]
		list, err := w.source.load(ctx, &profileChange{current: &w.list, choice: &choice})
		if err != nil || list.port == 0 || list.view.Selection.Stored != choice {
			b.Fatal("select", err)
		}
		w.list = list
	}
	b.Run("choose", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			selectChoice(b)
		}
	})
	if !w.list.rows[0].Selected {
		selectChoice(b)
	}
	b.Run("plan", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			tx, err := w.source.DB.BeginTx(ctx, nil)
			if err != nil {
				b.Fatal(err)
			}
			var data []byte
			var revision int64
			if err := tx.QueryRowContext(ctx, readLibrarySettings).Scan(&revision, &data); err != nil {
				b.Fatal(err)
			}
			req, labels, err := w.list.view.SelectorRequest(ctx, tx, data, false, profileCheckURL)
			tx.Rollback()
			if err != nil || len(req.Config) == 0 || len(labels) != 1002 {
				b.Fatal("plan", err)
			}
		}
	})
}

func managedPick(t *testing.T, w *profileWindow, kind, prefix string) {
	t.Helper()
	for _, r := range w.list.rows {
		if r.Availability != kind || !strings.HasPrefix(r.Name, prefix) {
			continue
		}
		if !r.Selectable {
			t.Fatalf("locked %s", kind)
		}
		w.handle(t.Context(), command{Action: "select", Server: r.ID})
		if w.choiceDone == nil {
			t.Fatal("missing save")
		}
		result := <-w.choiceDone
		if result.err != nil {
			t.Fatal("save", result.err)
		}
		w.finishChoice(result)
		return
	}
	t.Fatalf("no matching %s row in %+v", kind, w.list.rows)
}

func managedPlan(t *testing.T, w *profileWindow, count int) {
	t.Helper()
	ctx := t.Context()
	tx, err := w.source.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var gen int64
	var prefs []byte
	if err = tx.QueryRowContext(ctx, readLibrarySettings).Scan(&gen, &prefs); err != nil {
		t.Fatal(err)
	}
	if _, e := w.list.view.ProxyRequest(ctx, tx, prefs); e == nil {
		t.Fatal("detached snapshot accepted selector")
	}
	req, names, e := w.list.view.SelectorRequest(ctx, tx, prefs, false, profileCheckURL)
	if e != nil {
		t.Fatal("plan", e)
	}
	var plan struct {
		Outbounds []struct {
			Type, Tag, URL, Strategy string
			Outbounds                []string
		}
		Route struct{ Final string }
	}
	if json.Unmarshal(req.Config, &plan) != nil || len(names) != count || len(plan.Outbounds) != count+1 || plan.Route.Final != "proxy" {
		t.Fatalf("bad plan shape %d %d %q", len(names), len(plan.Outbounds), plan.Route.Final)
	}
	sel := plan.Outbounds[0]
	if sel.Type != routing.SelectorType || sel.Tag != "proxy" || len(sel.Outbounds) != count || sel.URL != profileCheckURL {
		t.Fatal("selector")
	}
	for _, ob := range plan.Outbounds[1:] {
		if names[ob.Tag] == "" || ob.Type != "shadowsocks" {
			t.Fatal("unknown member")
		}
	}
}

func TestProfileManagedReopenLossAndReturn(t *testing.T) {
	body := libA + "\n" + libB
	w, refresh := managedFixture(t, &body)
	if w.list.port == 0 || w.list.view.Selection.Stored.Kind != routing.ChoiceServer {
		t.Fatal("initial choice")
	}
	managedPick(t, w, "auto", "Auto")
	managedPlan(t, w, 2)
	managedPick(t, w, "country", "DE")
	choice := w.list.view.Selection.Stored
	managedPlan(t, w, 1)
	stale := w.list
	body = libB
	refresh()
	if w.list.port != 0 || w.state.Error != "country_empty" || w.list.view.Selection.Stored != choice {
		t.Fatalf("country removal %d %s %+v", w.list.port, w.state.Error, w.list.view.Selection)
	}
	if _, err := w.source.load(t.Context(), &profileChange{current: &stale, choice: &choice}); !errors.Is(err, catalog.ErrChanged) {
		t.Fatal("accepted stale choice", err)
	}
	body = libB + "\n" + libA
	refresh()
	if w.list.port == 0 || w.list.view.Selection.Stored != choice {
		t.Fatal("lost saved country")
	}
	managedPlan(t, w, 1)
	restored, err := w.source.load(t.Context(), nil)
	if err != nil || restored.label != "DE" || restored.port == 0 {
		t.Fatal("restart", err)
	}
	managedPick(t, w, "available", "NL")
	locked := w.list.view.Selection.Stored
	body = libA
	refresh()
	if w.list.port == 0 || w.state.Error != "saved_unavailable" || w.list.view.Selection.Stored != locked || w.list.view.Selection.Effective != routing.AutoChoice() {
		t.Fatalf("loss %d %s %+v", w.list.port, w.state.Error, w.list.view.Selection)
	}
	managedPlan(t, w, 1)
}

func TestProfileManagedRefusesChangedAndUnsupported(t *testing.T) {
	body := libA + "\n" + libB
	w, _ := managedFixture(t, &body)
	managedPick(t, w, "auto", "Auto")
	for _, update := range []string{
		"UPDATE groups SET front_proxy_id=7", "UPDATE groups SET landing_proxy_id=9",
		"UPDATE groups SET route_id=1", "UPDATE route_profiles SET custom_dns=1",
		"UPDATE profiles SET outbound_json=replace(outbound_json,'one.example.test','changed.example.test')",
		"UPDATE groups SET archive=1",
	} {
		func(ctx context.Context, db *sql.DB) {
			tx, err := db.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			var prefs []byte
			var gen int64
			if err = tx.QueryRowContext(ctx, readLibrarySettings).Scan(&gen, &prefs); err != nil {
				t.Fatal(err)
			}
			if _, err = tx.ExecContext(ctx, update); err != nil {
				t.Fatal(err)
			}
			r, m, e := w.list.view.SelectorRequest(ctx, tx, prefs, false, profileCheckURL)
			if e == nil || len(r.Config) != 0 || len(m) != 0 {
				t.Fatalf("admitted %s", update)
			}
		}(t.Context(), w.source.DB)
	}
}

func TestProfileManagedSnapshotIsolation(t *testing.T) {
	body := libA + "\n" + libB
	w, _ := managedFixture(t, &body)
	before := w.list
	fixed := before.view.Selection.Stored
	if fixed.Kind != routing.ChoiceServer || len(before.choices) != 3 {
		t.Fatal("expected Auto and two countries")
	}
	managedPick(t, w, "country", "DE")
	if before.view.Selection.Stored != fixed || !before.rows[len(before.choices)].Selected || before.rows[1].Selected {
		t.Fatal("choice mutated a published snapshot")
	}
	country := w.list
	w.handle(t.Context(), command{Action: "system"})
	if w.choiceDone == nil {
		t.Fatal("missing system save")
	}
	w.finishChoice(<-w.choiceDone)
	if !w.list.system || w.list.view.Selection.Stored != country.view.Selection.Stored || country.system {
		t.Fatal("method selection changed country or old snapshot")
	}
	w.handle(t.Context(), command{Action: "manual"})
	if w.choiceDone == nil {
		t.Fatal("missing manual save")
	}
	w.finishChoice(<-w.choiceDone)
	if w.list.system {
		t.Fatal("manual method did not persist")
	}
	managedPick(t, w, "auto", "Auto")
	managedPick(t, w, "available", "DE")
	if w.list.label != before.label || w.list.group != before.group || w.list.view.Selection.Stored != fixed || w.list.port != before.port {
		t.Fatal("fixed server changed on round trip")
	}
	choice := routing.CountryChoice(100, "DE")
	if _, err := w.source.load(t.Context(), &profileChange{current: &w.list, choice: &choice}); !errors.Is(err, catalog.ErrChanged) {
		t.Fatal("unknown group accepted", err)
	}
	foreign := w.source
	foreign.systemDir = ""
	if l, err := foreign.load(t.Context(), nil); err != nil || len(l.choices) != 0 || len(l.rows) != 2 {
		t.Fatal("attached copy acquired managed rows", err)
	}
}

func TestProfileManagedVMRejectsNonLocalPlans(t *testing.T) {
	for _, bad := range []string{
		`{"outbounds":[{"type":"direct"}]}`,
		`{"outbounds":[{"type":"crown-auto-selector","url":"https://other.invalid","tag":"proxy","outbounds":["a"]},{"type":"shadowsocks","tag":"a","method":"aes-128-gcm","server":"relay.crown.test"}]}`,
		`{"outbounds":[{"type":"crown-auto-selector","url":"http://127.0.0.1:18080/health","tag":"proxy","outbounds":["a","b"]},{"type":"shadowsocks","tag":"a","method":"aes-128-gcm","server":"relay.crown.test"},{"type":"direct","tag":"b"}]}`,
		`{"outbounds":[{"type":"crown-auto-selector","url":"http://127.0.0.1:18080/health","tag":"proxy","outbounds":["a","a"]},{"type":"shadowsocks","tag":"a","method":"aes-128-gcm","server":"relay.crown.test"},{"type":"shadowsocks","tag":"a","method":"aes-128-gcm","server":"relay.crown.test"}]}`,
	} {
		if localRelayPlan(t.Context(), []byte(bad)) {
			t.Fatal("unconfined selector")
		}
	}
}
