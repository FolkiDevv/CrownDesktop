package desktop

import (
	"context"
	"database/sql"
	"encoding/json"
	"net"
	"os"
	"testing"
	"time"

	"ThroneCore/crown/desktop/telemetryclient"
	"ThroneCore/crown/subscription"
	"ThroneCore/crown/telemetry"
)

// Model the owner's post-authorization state only. The client always has
// empty Options, no Files and no RPC. No registration or delivery can run.
type withdrawalOwner struct {
	*profileWindow
	t        *testing.T
	rev      int64
	decision peerDecision
	expected string
	reads    int
}

func withdrawalFixture(t *testing.T, personal bool) *withdrawalOwner {
	t.Helper()
	ctx := t.Context()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	if _, err = db.Exec("PRAGMA foreign_keys=ON;" + freshSchema); err != nil {
		t.Fatal(err)
	}
	opts := freshOptions(false)
	opts.AllowURL = func(raw string) bool { return raw == ownerURL }
	src, err := NewLibrarySource(ctx, db, []byte(freshPreferences), opts)
	if err != nil {
		t.Fatal(err)
	}
	// The owner requires a private directory even with a permissive umask.
	src.systemDir, err = os.MkdirTemp(t.TempDir(), "owner-")
	if err != nil {
		t.Fatal(err)
	}
	src.library.peer = refusingPeer()
	list, err := src.load(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	w := &profileWindow{source: src, list: list}
	w.state.Visible = true
	w.idle()
	ownerReply(w, ownerFirst, "", libA)
	importText(t, w, ownerURL)
	ownerState(t, w)
	if personal {
		importText(t, w, libB)
	}
	x := &withdrawalOwner{profileWindow: w, t: t, rev: w.list.generation, decision: peerGranted, expected: ownerFirst}
	src.library.peer.decision = func(r, id int64, u string) (peerDecision, string) {
		x.reads++
		if id != 1 || u != ownerURL || r != x.rev {
			return 0, ""
		}
		return x.decision, x.expected
	}
	c := telemetryclient.New(ctx, telemetryclient.Options{})
	c.Close()
	cfg := telemetry.Std().Config()
	if cfg.URL != "https://127.0.0.1:4141" || !telemetry.IsOwn(ownerURL, cfg.DomainHashes) || len(cfg.Keys) > 0 {
		t.Skip("requires isolated owner build")
	}
	w.prepareTelemetryPeer(ctx)
	p := w.peer
	if p == nil {
		t.Fatal("missing policy")
	}
	t.Cleanup(func() {
		w.closeClient()
		entries, e := os.ReadDir(src.systemDir)
		if e != nil || len(entries) != 0 {
			t.Error("nonempty synthetic scratch")
		}
		var n int
		if db.QueryRow("SELECT count(*) FROM pragma_database_list WHERE file<>''").Scan(&n) != nil || n != 0 {
			t.Error("database not in memory")
		}
	})
	w.telemetry = telemetryclient.New(p.ctx, telemetryclient.Options{})
	if w.telemetry.View().Mode != "blocked" || w.telemetry.RunScores() != nil {
		t.Fatal("unexpected active client")
	}
	groups, ok := w.committedPeerGroups()
	if !ok {
		t.Fatal("roster missing")
	}
	p.members, ok = w.peerRoster(x.rev, groups)
	if !ok || len(p.members) != 1 || p.members[0].subscription.HWID != ownerFirst {
		t.Fatal("fixture proof")
	}
	p.active, p.revision = true, x.rev
	return x
}

// Deliver the real completed SQLite job through the headless owner select.
// Queue SHOW only after it has consumed the result. No renderer is opened.
func (x *withdrawalOwner) finish() {
	t := x.t
	t.Helper()
	if x.choiceDone == nil {
		t.Fatal("missing owner write")
	}
	result := protectionReceive(t, x.choiceDone)
	if result.err != nil {
		t.Fatal("write failed", result.err)
	}
	done := make(chan choiceResult)
	x.choiceDone = done
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	actions := make(chan activation, 1)
	go func() {
		select {
		case done <- result:
			actions <- activation{action: "SHOW", ack: make(chan struct{})}
		case <-ctx.Done():
		}
	}()
	if !x.serve(ctx, nil, actions, nil, 3) || x.choiceDone != nil || x.list.generation != result.list.generation {
		t.Fatal("owner failed to apply event")
	}
}

func (x *withdrawalOwner) edit() {
	t := x.t
	t.Helper()
	action := "on"
	if x.list.learning {
		action = "off"
	}
	x.experienceCommand(t.Context(), experienceChange{action: action, revision: x.list.generation})
	x.finish()
}
func (x *withdrawalOwner) kept() {
	t := x.t
	t.Helper()
	p := x.peer
	if p.ctx.Err() != nil || p.revision != x.list.generation || x.reads < 2 || p.ready != nil || len(p.members) != 1 || p.members[0].subscription.HWID != ownerFirst || x.list.requestIdentities[1].revision != p.revision {
		t.Fatalf("unchanged authorized subscription dropped: cancelled=%v current=%v reads=%d", p.ctx.Err() != nil, p.revision == x.list.generation, x.reads)
	}
	if x.telemetry.View().Mode != "blocked" || x.telemetry.RunScores() != nil {
		t.Fatal("client changed")
	}
}
func (x *withdrawalOwner) closed() {
	x.t.Helper()
	if x.peer.ctx.Err() == nil || x.telemetry.View().Mode != "unavailable" || x.telemetry.RunScores() != nil {
		x.t.Fatal("stale authorization remained active")
	}
}
func (x *withdrawalOwner) revoked() {
	x.t.Helper()
	if x.peer.ctx.Err() != nil || x.peer.revision != x.list.generation || len(x.peer.members) != 1 || len(peerSubscriptions(x.peer.members)) != 0 || len(x.list.requestIdentities) != 0 {
		x.t.Fatal("explicit denial lost or stale proof retained")
	}
}

func TestWithdrawalUnrelated(t *testing.T) {
	for _, kind := range []string{"settings", "alias", "personal_delete_undo", "explicit_denial", "stale_decision", "unknown", "wrong_hwid", "tampered_records", "pending"} {
		t.Run(kind, func(t *testing.T) {
			x := withdrawalFixture(t, kind == "personal_delete_undo" || kind == "alias")
			if kind != "stale_decision" {
				x.rev++
			}
			switch kind {
			case "alias":
				x.cardCommand(t.Context(), cardChange{Action: "rename", Name: "West", ID: personalHandle(x.list.view.Servers.Own[0].ID), Revision: x.cardView().Revision})
				x.finish()
				x.kept()
				return
			case "personal_delete_undo":
				key := personalHandle(x.list.view.Servers.Own[0].ID)
				x.cardCommand(t.Context(), cardChange{Action: "remove", ID: key, Revision: x.cardView().Revision})
				x.finish()
				token := x.cardView().Undo
				if token == "" || len(x.list.view.Servers.Own) != 0 {
					t.Fatal("removal offer missing")
				}
				x.kept()
				x.rev++
				x.cardCommand(t.Context(), cardChange{Action: "undo", ID: token, Revision: x.cardView().Revision})
				x.finish()
				if x.cardView().Undo != "" || len(x.list.view.Servers.Own) != 1 {
					t.Fatal("undo not applied")
				}
				x.kept()
				return
			case "explicit_denial":
				x.decision, x.expected = peerRevoked, ""
			case "unknown":
				x.decision, x.expected = 0, ""
			case "wrong_hwid":
				x.expected = ownerNext
			case "tampered_records":
				if _, err := x.source.DB.Exec("UPDATE crown_records SET records=CAST(records||' ' AS BLOB)"); err != nil {
					t.Fatal(err)
				}
			case "pending":
				x.peer.active = false
				x.peer.ready = make(chan *telemetryPipe)
			}
			x.edit()
			switch kind {
			case "settings":
				x.kept()
			case "explicit_denial":
				x.revoked()
			default:
				x.closed()
			}
		})
	}
}

func TestWithdrawalCurrentAuthority(t *testing.T) {
	for _, why := range []string{"replacement", "replaced_library", "changed_decision", "withdrawn", "removed", "identity_missing", "bad_row", "unreadable"} {
		t.Run(why, func(t *testing.T) {
			x := withdrawalFixture(t, false)
			l := x.source.library
			switch why {
			case "replacement":
				l.peer = refusingPeer()
			case "replaced_library":
				other := *l
				other.peer = refusingPeer()
				x.source.library = &other
			case "changed_decision":
				l.peer.decision = func(int64, int64, string) (peerDecision, string) { return 0, "" }
			case "withdrawn":
				x.decision, x.expected = peerRevoked, ""
			case "removed":
				l.peer = nil
			case "identity_missing":
				x.list.requestIdentities = nil
			case "bad_row":
				if _, err := x.source.DB.Exec("UPDATE groups SET url=url||'/changed'"); err != nil {
					t.Fatal(err)
				}
			case "unreadable":
				if _, err := x.source.DB.Exec("UPDATE crown_records SET records=x'00'"); err != nil {
					t.Fatal(err)
				}
			}
			x.scheduleRefresh(t.Context())
			if why == "withdrawn" {
				x.revoked()
			} else {
				x.closed()
			}
		})
	}
}

func TestWithdrawalArchiveRestore(t *testing.T) {
	x := withdrawalFixture(t, false)
	key := personalHandle(x.list.view.Servers.Subscriptions[0].ID)
	x.cardCommand(t.Context(), cardChange{Action: "remove", ID: key, Revision: x.cardView().Revision})
	if x.choiceDone != nil {
		t.Fatal("provider deletion through personal action")
	}
	for _, disabled := range []bool{true, false} {
		x.browse(t.Context(), "sources", 0)
		v := x.sourceView()
		if v == nil || !x.canToggleSource(v.ID) {
			t.Fatal("no archive offer")
		}
		x.rev++
		x.toggleSource(t.Context(), pageChange{sourceID: v.ID, disable: disabled})
		x.finish()
		x.closed()
		state := ownerState(t, x.profileWindow)
		if len(state.Groups) != 1 || state.Groups[0].URL != ownerURL || x.browser.disabled[1] != disabled || len(x.list.requestIdentities) != 0 || len(peerSubscriptions(x.peer.members)) != 1 {
			t.Fatal("archive synthesized a withdrawal or regrant")
		}
	}
}

func TestWithdrawalLastGroupAndReopen(t *testing.T) {
	for _, scenario := range []string{"delete", "denied_before_delete", "incomplete", "unchanged"} {
		t.Run(scenario, func(t *testing.T) {
			x := withdrawalFixture(t, false)
			ctx := t.Context()
			if scenario == "denied_before_delete" {
				x.decision, x.expected = peerRevoked, ""
				x.scheduleRefresh(ctx)
				x.revoked()
			}
			prior := x.peer
			calls := x.reads
			if scenario != "unchanged" {
				// There is no Go desktop delete-subscription command. Exercise the
				// real shared deletion and model its committed projection in memory.
				store := new(subscription.MemoryStore)
				if store.Save(ctx, ownerState(t, x.profileWindow)) != nil {
					t.Fatal("store fixture")
				}
				u := subscription.Updater{Store: store}
				if u.Remove(ctx, 1) != nil {
					t.Fatal("shared removal")
				}
				s, err := store.Load(ctx)
				if err != nil || len(s.Groups) != 0 {
					t.Fatal("unexpected groups")
				}
				data, err := json.Marshal(s)
				if err != nil {
					t.Fatal(err)
				}
				tx, err := x.source.DB.BeginTx(ctx, nil)
				if err != nil {
					t.Fatal(err)
				}
				defer tx.Rollback()
				if scenario != "incomplete" {
					if _, err := tx.Exec("DELETE FROM profiles; DELETE FROM groups_order; DELETE FROM groups"); err != nil {
						t.Fatal(err)
					}
				}
				if _, err := tx.Exec("UPDATE crown_records SET records=?", data); err != nil {
					t.Fatal(err)
				}
				if _, err := tx.Exec("UPDATE crown_library SET revision=revision+1"); err != nil || tx.Commit() != nil {
					t.Fatal("commit")
				}
				x.rev++
				x.list, err = x.source.load(ctx, nil)
				if err != nil {
					t.Fatal("reload", err)
				}
				x.scheduleRefresh(ctx)
				x.closed()
				if x.reads != calls || (len(peerSubscriptions(prior.members)) == 0) != (scenario == "denied_before_delete") {
					t.Fatal("absence changed durable decision")
				}
			}
			x.closeClient()
			if prior.ctx.Err() == nil || x.peer != nil {
				t.Fatal("shutdown retained peer")
			}
			next, err := x.source.load(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			w := &profileWindow{list: next, source: x.source}
			w.prepareTelemetryPeer(ctx)
			if w.peer == nil {
				t.Fatal("missing prepared peer")
			}
			defer w.closeClient()
			w.scheduleRefresh(ctx)
			if w.peer.ready != nil || w.peer.active || len(w.peer.members) != 0 || len(w.list.requestIdentities) != 0 {
				t.Fatal("reopen invented authority")
			}
		})
	}
}

func TestWithdrawalCancelReady(t *testing.T) {
	for _, why := range []string{"cancel", "withdrawn", "replacement", "choice", "shutdown"} {
		t.Run(why, func(t *testing.T) {
			x := withdrawalFixture(t, false)
			p := x.peer
			p.active = false
			p.ready = make(chan *telemetryPipe)
			if !x.currentPeerLaunch() {
				t.Fatal("invalid starting reservation")
			}
			local, remote := net.Pipe()
			defer remote.Close()
			stopped := make(chan struct{})
			pipe := startTelemetryPipe(p.ctx, local, make(chan struct{}), func() { close(stopped) })
			defer pipe.close()
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			actions := make(chan activation, 1)
			if why == "shutdown" {
				// Model a producer waiting on the unbuffered delivery, as in serve.
				delivery := make(chan *telemetryPipe)
				p.ready = delivery
				entered := make(chan struct{})
				p.wg.Go(func() {
					close(entered)
					select {
					case delivery <- pipe:
					case <-p.ctx.Done():
					}
					close(delivery)
				})
				protectionReceive(t, entered)
				ack := make(chan struct{})
				actions <- activation{action: "QUIT", ack: ack}
				// The pending reservation must be invalid before the owner can
				// select the already-ready result in preference to QUIT.
				x.decision, x.expected = 0, ""
				if x.serve(ctx, nil, actions, nil, 3) {
					t.Fatal("quit requested another renderer")
				}
				protectionReceive(t, ack)
				x.closeClient()
				if p.ctx.Err() == nil || x.peer != nil {
					t.Fatal("active after exit")
				}
			} else {
				switch why {
				case "cancel":
					x.retireTelemetryPeer()
				case "withdrawn":
					x.decision, x.expected = peerRevoked, ""
				case "replacement":
					x.source.library.peer = refusingPeer()
				case "choice":
					x.choiceDone = make(chan choiceResult)
				}
				if x.currentPeerLaunch() {
					t.Fatal("stale launch considered current")
				}
				delivery := make(chan *telemetryPipe)
				p.ready = delivery
				go func() {
					select {
					case delivery <- pipe:
						actions <- activation{action: "SHOW", ack: make(chan struct{})}
					case <-ctx.Done():
					}
				}()
				if !x.serve(ctx, nil, actions, nil, 3) || p.ready != nil {
					t.Fatal("launch result not drained")
				}
				x.closed()
			}
			protectionReceive(t, stopped)
			protectionReceive(t, pipe.done)
			if pipe.last != 1 || p.active {
				t.Fatal("unexpected RPC or active peer")
			}
		})
	}
}

func TestWithdrawalRepairCommit(t *testing.T) {
	for _, renewed := range []bool{false, true} {
		name := "stale"
		if renewed {
			name = "renewed"
		}
		t.Run(name, func(t *testing.T) {
			x := withdrawalFixture(t, false)
			if renewed {
				x.rev++
			}
			r := new(repairReservation)
			next, err := x.source.saveLibraryPort(t.Context(), x.list, 2081, func(context.Context, uint16) (net.Listener, error) { return r, nil }, func(string) {})
			if err != nil || r.closed != 1 {
				t.Fatal("synthetic commit", err)
			}
			// A committed result reaches deferred stopRepair when SHOW
			// returns from the owner select before the worker publishes it.
			op, cancel := context.WithCancel(t.Context())
			defer cancel()
			x.cancelRepair = cancel
			result := make(chan repairResult, 1)
			x.repaired = result
			go func() { <-op.Done(); result <- repairResult{list: next} }()
			ctx, stop := context.WithTimeout(t.Context(), 4*time.Second)
			defer stop()
			actions := make(chan activation, 1)
			actions <- activation{action: "SHOW", ack: make(chan struct{})}
			if !x.serve(ctx, nil, actions, nil, 3) || x.repaired != nil {
				t.Fatal("repair teardown not drained")
			}
			if x.list.port != 2081 {
				t.Fatal("wrong committed port")
			}
			if renewed {
				x.kept()
			} else {
				x.closed()
			}
		})
	}
}

func TestWithdrawalDormant(t *testing.T) {
	x := withdrawalFixture(t, false)
	p := x.peer
	p.active, p.revision, p.members = false, 0, nil
	x.list.requestIdentities = nil
	x.edit()
	if p.ctx.Err() != nil || p.active || p.ready != nil || len(p.members) != 0 {
		t.Fatal("unrelated edit changed inactive peer")
	}
}

func TestWithdrawalPersonalTampering(t *testing.T) {
	x := withdrawalFixture(t, true)
	if _, err := x.source.DB.Exec("UPDATE crown_records SET records=CAST(records||' ' AS BLOB)"); err != nil {
		t.Fatal(err)
	}
	x.rev++
	x.cardCommand(t.Context(), cardChange{Action: "remove", ID: personalHandle(x.list.view.Servers.Own[0].ID), Revision: x.cardView().Revision})
	x.finish()
	x.closed()
	if len(x.list.requestIdentities) != 0 {
		t.Fatal("unexpected carry-forward from modified records")
	}
}
