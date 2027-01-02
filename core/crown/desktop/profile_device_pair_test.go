package desktop

import (
	"context"
	"slices"
	"testing"
	"time"

	"ThroneCore/crown/api"
	"ThroneCore/crown/desktop/telemetryclient"
	"ThroneCore/crown/subscription"
	"ThroneCore/crown/telemetry"
	"google.golang.org/protobuf/proto"
)

const (
	noPairURL  = "http://127.0.0.1:18080/"
	noPairHWID = "SYNTHETIC00002"
)

// Rebuild the exact committed request evidence and consent independently.
// Keep the original URL present even on explicit denial: a disappeared
// group would instead mean incomplete evidence to the peer.
func devicePairGroups(w *profileWindow, paired, unpaired peerDecision, hwid string) []subscription.Group {
	groups := committedPeerFixture(w)
	g := subscription.Group{ID: 3, URL: noPairURL, Host: "127.0.0.1", UpdatedAt: time.Unix(120, 0), Records: []subscription.Record{{ID: 4}}}
	foreign := subscription.Group{ID: 5, URL: "http://127.0.0.2:18080/foreign", Host: "127.0.0.2", UpdatedAt: g.UpdatedAt, Records: []subscription.Record{{ID: 6}}}
	groups = append(groups, g, foreign)
	w.browser.replace(groups)
	w.source.library.options.AllowURL = func(raw string) bool { return raw == standSubscription || raw == noPairURL || raw == foreign.URL }
	w.list.requestIdentities[g.ID] = acceptedRequestIdentity{group: g.ID, revision: w.list.generation, updatedAt: g.UpdatedAt, request: telemetry.Subscription{URL: g.URL, HWID: hwid}}
	w.peer.policy.decision = func(rev, id int64, raw string) (peerDecision, string) {
		if rev != w.list.generation {
			return 0, ""
		}
		switch {
		case id == 1 && raw == standSubscription:
			if paired == peerGranted {
				return paired, "SYNTHETIC00001"
			}
			return paired, ""
		case id == g.ID && raw == g.URL:
			if unpaired == peerGranted {
				return unpaired, hwid
			}
			return unpaired, ""
		}
		return 0, ""
	}
	return groups
}

func TestDevicePairRosterEvidence(t *testing.T) {
	telemetryclient.New(t.Context(), telemetryclient.Options{}).Close()
	cfg := telemetry.Std().Config()
	if !syntheticBuild(cfg) {
		t.Skip("requires isolated loopback linker values")
	}
	if telemetry.ShortUUID(noPairURL) != "" || !telemetry.IsOwn(noPairURL, cfg.DomainHashes) {
		t.Fatal("wrong own URL fixture")
	}
	w := clientFixture(t, telemetryOwnerDir(t))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	w.peer = &profileTelemetryPeer{ctx: ctx, cancel: cancel, hashes: cfg.DomainHashes}
	rev := w.list.generation
	groups := devicePairGroups(w, peerGranted, peerGranted, noPairHWID)
	members, ok := w.peerRoster(rev, groups)
	subs := peerSubscriptions(members)
	want := []telemetry.Subscription{{URL: standSubscription, HWID: "SYNTHETIC00001"}, {URL: noPairURL, HWID: noPairHWID}}
	if !ok || len(members) != 2 || !slices.Equal(subs, want) || !slices.Equal(telemetry.Identities(subs, cfg.DomainHashes), []telemetry.Identity{{Sub: telemetry.SubHash("sub"), HWID: "SYNTHETIC00001"}}) {
		t.Fatal("mixed roster lost an own subscription or granted a foreign or incomplete pair")
	}
	if _, ok := w.peerRoster(rev, groups[2:]); ok {
		t.Fatal("foreign-only roster counted as own")
	}
	for _, reason := range []string{"short HWID", "invalid HWID", "empty HWID", "mismatched HWID", "missing evidence", "outdated evidence", "missing consent", "archived"} {
		t.Run(reason, func(t *testing.T) {
			hwid, decision := noPairHWID, peerGranted
			switch reason {
			case "short HWID":
				hwid = "short"
			case "invalid HWID":
				hwid = "SYNTHETIC_0002"
			case "empty HWID":
				hwid = ""
			case "missing consent":
				decision = 0
			}
			groups := devicePairGroups(w, peerGranted, decision, hwid)
			a := w.list.requestIdentities[3]
			switch reason {
			case "mismatched HWID":
				a.request.HWID = "SYNTHETIC00003"
				w.list.requestIdentities[3] = a
			case "missing evidence":
				delete(w.list.requestIdentities, 3)
			case "outdated evidence":
				a.revision++
				w.list.requestIdentities[3] = a
			case "archived":
				w.browser.disabled[3] = true
				defer delete(w.browser.disabled, 3)
			}
			if members, ok := w.peerRoster(rev, groups); ok || len(members) != 0 {
				t.Fatal("partial or unproven roster accepted")
			}
		})
	}
}

// The shared peer's responder deliberately only accepts standSubscription.
// Handle this exact alternative SetDevice on the same in-memory stream.
func acceptDeviceWithoutPair(t *testing.T, p *ownerPeer) {
	t.Helper()
	limit := time.After(3 * time.Second)
	for {
		select {
		case <-limit:
			t.Fatal("missing registration without a pair")
		case f, ok := <-p.frames:
			if !ok {
				t.Fatal("peer stopped before registration")
			}
			req, device := f.in.(*api.TelemetrySetDeviceRequest)
			if !device {
				p.respond(t, f)
				continue
			}
			want := &api.TelemetrySetDeviceRequest{AppVersion: "1.0.0-pre.3", OsVersion: "lab", Model: "synthetic", Subscriptions: []*api.TelemetrySubscription{{Url: noPairURL, Hwid: noPairHWID}}}
			if !proto.Equal(req, want) {
				t.Fatal("wrong subscriptions or device fields")
			}
			sub := req.Subscriptions[0]
			enabled := p.device.SetDevice([]telemetry.Subscription{{URL: sub.Url, HWID: sub.Hwid}}, telemetry.Device{AppVersion: req.AppVersion})
			p.registrations++
			if p.parked != 0 {
				p.reply(t, p.parked, p.state(t))
				p.parked = 0
			}
			p.reply(t, f.id, &api.TelemetrySetDeviceResponse{Enabled: enabled})
			return
		}
	}
}

func TestDevicePairRunnerRevocation(t *testing.T) {
	telemetryclient.New(t.Context(), telemetryclient.Options{}).Close()
	if !syntheticBuild(telemetry.Std().Config()) {
		t.Skip("requires isolated loopback linker values")
	}
	decision := peerGranted
	w, p := peerProjection(t, telemetryOwnerDir(t), &decision)
	p.until(t, w, func(v telemetryclient.View) bool { return v.Mode == "enabled" && v.Runner && p.parked != 0 })
	prior := w.telemetry.RunScores()
	pairs, grant := p.device.RunnerConsent()
	if prior == nil || grant == nil || len(pairs) != 1 || !w.peer.active {
		t.Fatal("missing initial pair")
	}
	onSince := p.device.OnSince()
	groups := devicePairGroups(w, peerRevoked, peerGranted, noPairHWID)
	w.updateTelemetryPeer(w.list.generation, groups)
	if w.telemetry.RunScores() != nil || w.telemetry.View().Runner || !slices.Equal(peerSubscriptions(w.peer.members), []telemetry.Subscription{{URL: noPairURL, HWID: noPairHWID}}) {
		t.Fatal("pair removal did not synchronously revoke ranking")
	}
	w.finishedRun(prior, 71)
	acceptDeviceWithoutPair(t, p)
	p.until(t, w, func(v telemetryclient.View) bool { return v.Mode == "enabled" && p.parked != 0 })
	view := w.telemetry.View()
	if !p.device.Enabled() || p.device.OnSince() != onSince || len(p.device.Pairs()) != 0 || grant.Err() == nil || p.farewells != 0 || p.registrations != 2 ||
		view.Runner || view.CanSend || view.Board != nil || view.BoardState != "off" || w.telemetry.RunScores() != nil || w.telemetry.RemoteConsent() != nil {
		t.Fatal("unpaired subscription disabled telemetry or retained pair-only permissions")
	}
	if ids, g := p.device.RunnerConsent(); len(ids) != 0 || g != nil {
		t.Fatal("core still accepts ranking")
	}
	w.finishedRun(prior, 72)
	w.telemetry.Command("leaderboard", nil)
	if w.telemetry.View().BoardState != "off" || !w.peer.active {
		t.Fatal("ranking enabled without a pair")
	}
	// Restore the original pair. The old score channel stays invalid even
	// when the original URL and HWID return.
	groups = devicePairGroups(w, peerGranted, peerRevoked, noPairHWID)
	w.updateTelemetryPeer(w.list.generation, groups)
	p.until(t, w, func(v telemetryclient.View) bool { return v.Mode == "enabled" && v.Runner && p.parked != 0 })
	current := w.telemetry.RunScores()
	if current == nil || current == prior || !slices.Equal(p.device.Pairs(), pairs) {
		t.Fatal("old run became eligible again")
	}
	w.finishedRun(prior, 73)
	w.finishedRun(current, 9)
	p.until(t, w, func(v telemetryclient.View) bool { return v.BoardState == "ready" })
	if !slices.Equal(p.scores, []int32{9}) || p.registrations != 3 || p.farewells != 0 || p.uploads != 0 {
		t.Fatal("stale score or unrelated dispatch")
	}
}
