package desktop

import (
	"encoding/json"
	"net/http"
	"testing"

	"ThroneCore/crown/subscription"
	"ThroneCore/crown/telemetry"
)

func checkEligibility(t *testing.T, w *profileWindow, own int, origin requestOrigin) {
	t.Helper()
	if w.batch.roster == nil || w.batch.roster.eligibility == nil {
		t.Fatal("missing verified roster")
	}
	e := w.batch.roster.eligibility
	cfg := telemetry.Std().Config()
	if !telemetry.IsOwn(ownerURL, cfg.DomainHashes) {
		own = 0
	}
	if e.revision != w.list.generation || e.providers != own || e.eligible != (own > 0 && cfg.Configured()) || w.peer != nil || w.stand != nil || telemetry.Std().Enabled() {
		t.Fatal("incorrect local eligibility or activation")
	}
	if origin == 0 {
		if e.last != nil {
			t.Fatal("stale request survived")
		}
	} else if e.last == nil || e.last.group != 1 || e.last.origin != origin || e.last.revision != e.revision || e.last.records != w.batch.roster.records {
		t.Fatal("wrong committed request origin")
	}
}

func TestEligibilityActions(t *testing.T) {
	ctx := t.Context()
	w, stub := eligibilityOwner(t)
	w.scheduleRefresh(ctx)
	checkEligibility(t, w, 0, 0)
	w.handle(ctx, command{Action: "import", URL: ownerURL})
	w.answer(ctx, w.question+1, true)
	if w.importDone != nil || stub.calls.Load() != 0 {
		t.Fatal("unbound approval")
	}
	w.answer(ctx, w.question, true)
	importWait(t, w)
	checkEligibility(t, w, 1, confirmedImport)
	eligibilityManual(t, w)
	importWait(t, w)
	checkEligibility(t, w, 1, manualRefresh)
	w.startDue(ctx)
	importWait(t, w)
	checkEligibility(t, w, 1, scheduledRefresh)
	v := w.batchView(true)
	w.batchCommand(ctx, cardChange{Action: "refresh_all", ID: v.Start}, v)
	importWait(t, w)
	checkEligibility(t, w, 1, batchRefresh)
	if stub.calls.Load() != 4 || len(w.list.requestIdentities) != 0 {
		t.Fatal("unexpected fetch or evidence")
	}
	// Restart from the same private repository cannot reconstruct user intent.
	next, err := w.source.load(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	reopened := &profileWindow{source: w.source, list: next}
	reopened.scheduleRefresh(ctx)
	checkEligibility(t, reopened, 1, 0)
}

func TestEligibilityArchiveAndForeign(t *testing.T) {
	ctx := t.Context()
	w, stub := eligibilityOwner(t)
	w.source.library.options.AllowURL = func(string) bool { return true }
	importText(t, w, "http://one.example.test/") // eligible even without a short UUID
	checkEligibility(t, w, 1, confirmedImport)
	w.browse(ctx, "sources", 0)
	for _, disabled := range []bool{true, false} {
		v := w.sourceView()
		w.toggleSource(ctx, pageChange{sourceID: v.ID, disable: disabled})
		r := protectionReceive(t, w.choiceDone)
		if r.err != nil {
			t.Fatal(r.err)
		}
		w.finishChoice(r)
		w.scheduleRefresh(ctx)
		checkEligibility(t, w, 1, 0)
		if w.browser.disabled[1] != disabled || (w.refresh == nil) != disabled || stub.calls.Load() != 1 {
			t.Fatal("archiving changed the provider or refreshed it")
		}
	}
	importText(t, w, "http://sub.one.example.test/sub/b")
	if w.batch.roster.eligibility.providers > 1 || w.batch.roster.eligibility.last.group == 1 {
		t.Fatal("subdomain inherited provider status")
	}
	importText(t, w, libB)
	checkEligibility(t, w, 1, 0)
}

func TestEligibilitySettings(t *testing.T) {
	for _, c := range []struct{ name, send, options, authorized, want string }{
		{"no_authority", "true", `{"send_hwid":1,"hwid":"SYNTHETIC00002"}`, "", ""},
		{"inherit", "true", `{}`, ownerFirst, ownerFirst},
		{"wrong_global", "true", `{}`, ownerNext, ""},
		{"override", "false", `{"send_hwid":1,"hwid":"SYNTHETIC00002"}`, ownerNext, ownerNext},
		{"wrong_group", "true", `{"hwid":"SYNTHETIC00002"}`, ownerFirst, ""},
		{"group_off", "true", `{"send_hwid":2}`, ownerFirst, ""},
		{"global_off", "false", `{}`, ownerFirst, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			w, stub := eligibilityOwner(t)
			importText(t, w, ownerURL)
			db := w.source.DB
			if _, err := db.Exec(`ALTER TABLE groups ADD COLUMN sub_options_json TEXT NOT NULL DEFAULT '{}';
 INSERT INTO settings VALUES ('sub_custom_hwid_params','model=Other, HWID = SYNTHETIC00001'),('sub_send_hwid',?)`, c.send); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec("UPDATE groups SET sub_options_json=?", c.options); err != nil {
				t.Fatal(err)
			}
			if c.authorized != "" {
				rev := w.list.generation
				w.source.library.identity = func(r, id int64, u string) http.Header {
					if r != rev || id != 1 || u != ownerURL {
						t.Error("wrong request binding")
						return nil
					}
					return http.Header{"X-Hwid": {c.authorized}}
				}
			}
			want := c.want
			if (c.name == "group_off" || c.name == "global_off") && telemetry.IsOwn(ownerURL, telemetry.Std().Config().DomainHashes) {
				want = ownerFirst
			}
			stub.reply = func(r *http.Request, _ int) (int, string, string) {
				if r.Header.Get("X-Hwid") != want || len(r.Header.Values("X-Hwid")) > 1 || r.Header.Get("X-Device-Model") != "" {
					t.Error("incorrect request identity")
				}
				return 200, libA, ""
			}
			eligibilityManual(t, w)
			importWait(t, w)
			checkEligibility(t, w, 1, manualRefresh)
			ownerState(t, w)
			if stub.calls.Load() != 2 || len(w.list.requestIdentities) != 0 {
				t.Fatal("identity became authorization")
			}
		})
	}
}

func TestEligibilityRedirectWithoutIdentity(t *testing.T) {
	w, stub := eligibilityOwner(t)

	stub.reply = func(r *http.Request, n int) (int, string, string) {
		if n == 1 {
			if r.Header.Get("X-Hwid") != "" {
				t.Error("identity without authorization")
			}
			return 302, "", "http://two.example.test/sub/b"
		}
		if r.Referer() != "" || r.Header.Get("X-Hwid") != "" {
			t.Error("identity escaped or was restored")
		}
		if n == 2 {
			return 302, "", ownerURL + "/next"
		}
		return 200, libA, ""
	}
	importText(t, w, ownerURL)
	checkEligibility(t, w, 1, confirmedImport)
	if stub.calls.Load() != 3 || len(w.list.requestIdentities) != 0 {
		t.Fatal("unexpected redirect result")
	}
}

func TestEligibilityConcurrentEdit(t *testing.T) {
	for _, edit := range []string{"revision", "settings", "model", "records", "archive"} {
		t.Run(edit, func(t *testing.T) {
			w, stub := eligibilityOwner(t)
			importText(t, w, ownerURL)
			revision := w.list.generation
			db := w.source.DB
			stub.reply = func(*http.Request, int) (int, string, string) {
				var err error
				switch edit {
				case "revision":
					_, err = db.Exec("UPDATE crown_library SET revision=revision+1")
				case "model":
					_, err = db.Exec("INSERT INTO settings VALUES('sub_custom_hwid_params','model=Changed')")
				case "settings":
					_, err = db.Exec("INSERT INTO settings VALUES('user_agent2','Changed/2')")
				case "archive":
					_, err = db.Exec("UPDATE groups SET archive=1")
				case "records":
					_, err = db.Exec("UPDATE crown_records SET records=CAST(records||' ' AS BLOB)")
				}
				if err != nil {
					t.Error(err)
				}
				return 200, libB, ""
			}
			eligibilityManual(t, w)
			r := eligibilityResult(t, w)
			w.finishImport(t.Context(), r)
			if r.err == nil || r.fetch != nil || w.list.generation != revision {
				t.Fatal("stale request committed")
			}
		})
	}
}

func TestEligibilityPublication(t *testing.T) {
	for _, mode := range []string{"late_cancel", "replaced", "unreadable", "mismatch", "notice"} {
		t.Run(mode, func(t *testing.T) {
			w, stub := eligibilityOwner(t)
			importText(t, w, ownerURL)
			if mode == "notice" {
				stub.reply = func(*http.Request, int) (int, string, string) { return 403, "", "" }
			}
			eligibilityManual(t, w)
			r := eligibilityResult(t, w)
			if r.err != nil {
				t.Fatal(r.err)
			}
			db := w.source.DB
			switch mode {
			case "late_cancel":
				w.handle(t.Context(), command{Action: "cancel"})
			case "replaced":
				var s subscription.State
				var raw []byte
				if db.QueryRow("SELECT records FROM crown_records").Scan(&raw) != nil || json.Unmarshal(raw, &s) != nil {
					t.Fatal("records")
				}
				s.Groups[0].URL = "http://two.example.test/sub/b"
				s.Groups[0].Host = "two.example.test"
				raw, err := json.Marshal(s)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = db.Exec("UPDATE crown_records SET records=?", raw); err != nil {
					t.Fatal(err)
				}
				if _, err = db.Exec("UPDATE groups SET url=?", s.Groups[0].URL); err != nil {
					t.Fatal(err)
				}
			case "unreadable":
				if _, err := db.Exec("UPDATE crown_records SET records=x'01'"); err != nil {
					t.Fatal(err)
				}
			case "mismatch":
				if _, err := db.Exec("UPDATE groups SET url='http://two.example.test/sub/b'"); err != nil {
					t.Fatal(err)
				}
			}
			w.finishImport(t.Context(), r)
			switch mode {
			case "unreadable", "mismatch":
				if w.lastFetch != nil || w.batch.roster != nil && w.batch.roster.eligibility != nil {
					t.Fatal("invalidated projection accepted")
				}
			case "replaced":
				checkEligibility(t, w, 0, 0)
			default:
				checkEligibility(t, w, 1, 0)
			}
		})
	}
}

func TestEligibilityDeviceSettings(t *testing.T) {
	w, _ := eligibilityOwner(t)
	importText(t, w, ownerURL)
	db := w.source.DB
	if _, err := db.Exec(`ALTER TABLE groups ADD COLUMN sub_options_json TEXT NOT NULL DEFAULT '{}';
 INSERT INTO settings VALUES ('sub_custom_hwid_params','hwid=Global, OS = Test, osversion=1, model=First, model=Last'),('sub_send_hwid','false'),('user_agent2','Global/1');
 UPDATE groups SET sub_options_json='{"hwid":"Group","hwid_os_version":"2","send_hwid":1}'`); err != nil {
		t.Fatal(err)
	}
	g := ownerState(t, w).Groups[0]
	g.UserAgent = "Saved/1"
	s, ok := effectiveRequest(t.Context(), db, &g, true)
	if !ok || s.agent != "Saved/1" || s.hwid != "Group" || s.os != "Test" || s.osVersion != "2" || s.model != "Last" || !s.send {
		t.Fatal("incorrect field inheritance")
	}
	if _, err := db.Exec(`UPDATE groups SET sub_options_json='{"hwid":"x","hwid":"y"}'`); err != nil {
		t.Fatal(err)
	}
	if _, ok = effectiveRequest(t.Context(), db, &g, true); ok {
		t.Fatal("duplicate setting accepted")
	}
}
