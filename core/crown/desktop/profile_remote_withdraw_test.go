package desktop

import (
	"errors"
	"io/fs"
	"testing"
	"time"

	"ThroneCore/crown/api"
	store "ThroneCore/crown/desktop/telemetry"
	"ThroneCore/crown/telemetry"
)

// Keep the original poll frame or its owner handoff beyond its grant.
// The saved state may already contain the claim; only the service's
// application ledger and the SQLite selection must remain untouched.
func TestStandSessionWithdrawal(t *testing.T) {
	for _, name := range []string{"late_poll", "rejoined", "binding", "close_binding"} {
		t.Run(name, func(t *testing.T) {
			w, s := signedSessionFixture(t, telemetryOwnerDir(t))
			first := s.awaitPoll(t)
			old := w.telemetry.RemoteConsent()
			if old == nil {
				t.Fatal("missing initial consent")
			}
			s.selectChange(t, "")
			snapshot := s.pollReply(t, first)
			if len(snapshot.Changes) != 1 {
				t.Fatal("missing old claim")
			}
			writes, before, files := reconnectWrites(t, w), w.list, w.stand.files
			var hold standChangeBinding
			if name == "binding" || name == "close_binding" {
				s.reply(t, first.id, snapshot)
				limit := time.After(4 * time.Second)
				for hold.reply == nil {
					select {
					case hold = <-w.standBindings():
					case f, ok := <-s.frames:
						if !ok {
							t.Fatal("peer closed before bind")
						}
						s.respond(t, f)
					case <-limit:
						t.Fatal("no grant requested")
					}
				}
				if hold.consent != old {
					t.Fatal("different grant before withdrawal")
				}
			}
			if name == "close_binding" {
				closeStandOwner(t, w, s.ownerPeer)
				if old.Err() == nil || s.ctx.Err() == nil || s.answers != 0 {
					t.Fatal("close did not retire the pending binding")
				}
			} else {
				client := w.telemetry
				saved := client.SubscriptionsChanged(nil)
				if saved == nil || old.Err() == nil || client.RemoteConsent() != nil {
					t.Fatal("withdrawal was not synchronous")
				}
				s.untilSession(t, func() bool {
					return s.registrations == 2 && (client.View().Mode == "farewell" || client.View().Mode == "off")
				})
				select {
				case <-saved:
				default:
					t.Fatal("withdrawal not persisted")
				}
				if name == "rejoined" {
					client.SubscriptionsChanged([]telemetry.Subscription{{URL: standSubscription, HWID: "SYNTHETIC00001"}})
					s.untilSession(t, func() bool { return s.registrations == 3 && client.RemoteConsent() != nil })
					if client.RemoteConsent() == old {
						t.Fatal("new roster reused a canceled grant")
					}
				}
				if hold.reply != nil {
					w.resolveStandBinding(t.Context(), hold)
				} else {
					s.reply(t, first.id, snapshot)
				}
				// A reply on the same connection proves the stale frame was
				// consumed without poisoning subsequent calls. Do not serve new work.
				if name == "rejoined" {
					fresh := s.awaitPoll(t)
					if fresh.in.(*api.TelemetryRemoteChangesRequest).KnownRevision != 0 {
						t.Fatal("revision crossed consent boundary")
					}
				} else {
					barrier := make(chan error, 1)
					go func() {
						barrier <- s.call(t.Context(), "CrownTelemetryStatus", &api.TelemetryStatusRequest{}, &api.TelemetryStatus{})
					}()
					s.untilSession(t, func() bool {
						select {
						case err := <-barrier:
							if err != nil {
								t.Fatal("lost peer during withdrawal")
							}
							return true
						default:
							return false
						}
					})
				}
				if client.View().Alert != nil || s.answers != 0 || w.stand.requests != nil || w.choiceDone != nil || w.cancel != nil ||
					w.list.generation != before.generation || w.list.view.Selection != before.view.Selection || reconnectWrites(t, w) != writes {
					t.Fatal("late response affected a different consent")
				}
				closeStandOwner(t, w, s.ownerPeer)
			}
			if _, err := files.Load(store.LedgerFile); !errors.Is(err, fs.ErrNotExist) {
				t.Fatal("stale claim reached the application ledger")
			}
		})
	}
}
