package desktop

import (
	"net/http"
	"strings"
	"testing"

	"ThroneCore/crown/subscription"
)

// Settings and group options live outside crown_records and can change
// without advancing the library revision, even after the writer commits.
func TestEligibilityRequestPublication(t *testing.T) {
	for _, tc := range []struct {
		name, edit string
		keep       bool
	}{
		{"unchanged", "", true},
		{"unrelated", "INSERT INTO settings VALUES('other','1')", true},
		{"agent", "INSERT INTO settings VALUES('user_agent2','Other/1')", false},
		{"send", "INSERT INTO settings VALUES('sub_send_hwid','false')", false},
		{"global", "INSERT INTO settings VALUES('sub_custom_hwid_params','hwid=SYNTHETIC00002')", false},
		{"group", `UPDATE groups SET sub_options_json='{"hwid_model":"Other"}'`, false},
		{"ambiguous", `UPDATE groups SET sub_options_json='{"hwid":"A","hwid":"B"}'`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, stub := eligibilityOwner(t)
			db := w.source.DB
			if _, err := db.Exec(`ALTER TABLE groups ADD COLUMN sub_options_json TEXT NOT NULL DEFAULT '{}'`); err != nil {
				t.Fatal(err)
			}
			// Ordinary owner, with no identity resolver or peer policy.
			stub.reply = func(r *http.Request, _ int) (int, string, string) {
				if len(r.Header.Values("X-Hwid")) != 0 {
					t.Error("unexpected identity")
				}
				return 200, libA, ""
			}
			w.handle(t.Context(), command{Action: "import", URL: ownerURL})
			w.answer(t.Context(), w.question, true)
			result := eligibilityResult(t, w)
			if result.err != nil || result.fetch == nil || stub.calls.Load() != 1 {
				t.Fatal("missing committed request")
			}
			if tc.edit != "" {
				if _, err := db.Exec(tc.edit); err != nil {
					t.Fatal(err)
				}
			}
			w.finishImport(t.Context(), result)
			if w.list.generation != 2 || len(w.list.requestIdentities) != 0 || w.peer != nil || w.stand != nil {
				t.Fatal("unexpected permission or revision")
			}
			if (w.lastFetch != nil) != tc.keep {
				t.Fatal("request evidence does not reflect effective settings")
			}
			origin := requestOrigin(0)
			if tc.keep {
				origin = confirmedImport
			}
			checkEligibility(t, w, 1, origin)
		})
	}
}

func TestEligibilityRequestHandoff(t *testing.T) {
	w, _ := repositoryOwner(t)
	p := w.peer
	p.revision = w.list.generation
	p.ready = make(chan *telemetryPipe)
	groups, ok := w.committedPeerGroups()
	if !ok {
		t.Fatal("baseline roster")
	}
	p.members, ok = w.peerRoster(p.revision, groups)
	if !ok || !w.currentPeerLaunch() {
		t.Fatal("missing synthetic binding")
	}
	if _, err := w.source.DB.Exec("INSERT INTO settings VALUES('sub_custom_hwid_params','hwid=SYNTHETIC00002')"); err != nil {
		t.Fatal(err)
	}
	if w.currentPeerLaunch() {
		t.Fatal("pending handoff used a stale attached identity")
	}
	if _, err := w.source.DB.Exec("DELETE FROM settings WHERE key='sub_custom_hwid_params'"); err != nil {
		t.Fatal(err)
	}
	if w.currentPeerLaunch() || len(w.list.requestIdentities) != 0 || w.lastFetch != nil || w.batch.roster.eligibility.last != nil {
		t.Fatal("discarded evidence returned")
	}
}

func TestEligibilityRequestSurvivor(t *testing.T) {
	w := requestOwnerFixture(t)
	ownerReply(w, ownerFirst, "", libA)
	importText(t, w, ownerURL)
	if len(w.list.requestIdentities) != 1 {
		t.Fatal("missing synthetic binding")
	}
	if _, err := w.source.DB.Exec("INSERT INTO settings VALUES('sub_custom_hwid_params','osversion=changed')"); err != nil {
		t.Fatal(err)
	}
	// The second commit carries the old provider forward but does not fetch it.
	importText(t, w, libB)
	if w.list.generation != 3 || len(w.list.requestIdentities) != 0 {
		t.Fatal("unchanged URL carried stale request settings")
	}
}

func TestEligibilityCarriedEvidence(t *testing.T) {
	for _, change := range []string{"agent", "resolver", "model"} {
		t.Run(change, func(t *testing.T) {
			x := withdrawalFixture(t, false)
			x.rev++
			if change == "resolver" {
				x.source.library.identity = nil
			} else {
				key, value := "user_agent2", "Changed/1"
				if change == "model" {
					key, value = "sub_custom_hwid_params", "model=Changed"
				}
				if _, err := x.source.DB.Exec("INSERT INTO settings VALUES(?,?)", key, value); err != nil {
					t.Fatal(err)
				}
			}
			x.edit()
			x.closed()
			if len(x.list.requestIdentities) != 0 {
				t.Fatal("unverified binding carried across edit")
			}
		})
	}
}

func TestEligibilityHeaderLength(t *testing.T) {
	for _, n := range []int{999, 1000} {
		var a acceptedRequestIdentity
		h := a.authorized(http.Header{"X-Hwid": {strings.Repeat("X", n)}}, subscription.Group{ID: 1, URL: ownerURL})
		if (h != nil) != (n == 999) || len(a.request.HWID) >= 1000 {
			t.Fatal("out-of-range identity retained")
		}
	}
}
