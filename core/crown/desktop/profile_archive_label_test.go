package desktop

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestClientArchiveLabel(t *testing.T) {
	const alias = "Юг-2"
	for _, tc := range []struct {
		name, firstTitle, firstLabel, secondLabel string
		badAlias                                  bool
	}{
		{"display alias", "North", "North", alias, false},
		{"unsafe title and stored alias", "https://example.test/unsafe-title", "", "South", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			dir := sqliteFixtureDir(t, "copy")
			w := clientFixture(t, dir)
			f := &w.source.library.options.Fetcher
			a := intervalReply(f, 200, "Profile-Title: "+tc.firstTitle+"\r\n", libA)
			importText(t, w, parameterURL)
			b := intervalReply(f, 200, "Profile-Title: South\r\n", libB)
			importText(t, w, siblingURL)
			pair := parameterPair(t, w)
			first, second := pair.Groups[0], pair.Groups[1]
			if first.Name != tc.firstTitle || second.Name != "South" || first.Host != second.Host ||
				first.ID == second.ID || first.URL == second.URL {
				t.Fatal("expected independent same-host subscriptions")
			}

			toggle := func(action string) {
				t.Helper()
				v := w.sourceView()
				if v == nil || !w.canToggleSource(v.ID) {
					t.Fatal("missing source offer")
				}
				providerSend(t, w, action, v.ID)
				if w.choiceDone == nil {
					t.Fatal("toggle refused")
				}
				r := protectionReceive(t, w.choiceDone)
				if r.err != nil || !r.sourcesChanged {
					t.Fatal("toggle not committed")
				}
				w.finishChoice(r)
				w.scheduleRefresh(ctx)
			}
			w.browse(ctx, "sources", 0)
			toggle("disable_source")
			w.browse(ctx, "nextsource", w.sourceView().ID)
			p := providerPages(t, w)
			if p.Cards == nil || p.Cards.Source == "" || p.Cards.Label != "South" {
				t.Fatal("missing second subscription")
			}
			old := p.Cards.Source
			providerSend(t, w, "card", cardChange{Action: "rename", ID: old, Revision: p.Cards.Revision, Name: alias})
			if w.choiceDone == nil {
				t.Fatal("rename refused")
			}
			r := protectionReceive(t, w.choiceDone)
			w.finishChoice(r)
			p = providerPages(t, w)
			if r.err != nil || p.Cards == nil || p.Cards.Label != alias {
				t.Fatal("alias not committed")
			}
			toggle("disable_source")
			if tc.badAlias {
				// A damaged presentation row must never bypass the rename validator.
				if !changedOne(w.source.DB.Exec("UPDATE crown_card_names SET label=? WHERE handle=?", "unsafe-alias\u202e", sourceCard(second.ID))) {
					t.Fatal("alias fixture")
				}
			}
			w.closeClient()
			w.runner, w.telemetry = nil, nil
			if err := w.source.DB.Close(); err != nil {
				t.Fatal(err)
			}
			w = clientFixture(t, dir)
			calls := intervalReply(&w.source.library.options.Fetcher, 503, "", "")
			// Even a cached link from a previous active offer must not
			// expose provider actions on a disabled detail.
			w.cards.links = map[int64]cardLinks{second.ID: {account: "https://example.test/account", support: "https://example.test/support"}}
			w.cards.linkFailed = old
			w.browse(ctx, "sources", 0)
			check := func(pos int, id int64, label string) int64 {
				t.Helper()
				lines := mustParameterFrames(t, w)
				for _, line := range lines {
					for _, private := range []string{"http://", "https://", "?test=private", "/second", "unsafe-title", "unsafe-alias", "ss://"} {
						if strings.Contains(line, private) {
							t.Fatal("private subscription data in renderer packet")
						}
					}
				}
				var packet profilePacket
				if len(lines) == 0 || json.Unmarshal([]byte(lines[len(lines)-1]), &packet) != nil || packet.Source == nil || packet.Pages == nil || packet.Pages.Cards == nil {
					t.Fatal("missing details packet")
				}
				s, p := packet.Source, packet.Pages
				c := p.Cards
				if s.Host != first.Host || s.Position != pos || s.Count != 2 || w.sourceView().group != id || s.ID != p.SourceID ||
					s.Action != "blocked" || !p.Disabled || !p.CanToggle || c.Label != label {
					t.Fatalf("wrong archived detail on page %d", pos)
				}
				if c.Source != "" || c.Account || c.Support || c.LinkFailed || c.Browse || c.Refresh || c.Connect != "" || p.Parameters != nil {
					t.Fatal("display label granted a card action")
				}
				w.browse(ctx, "refreshsource", s.ID)
				providerSend(t, w, "card", cardChange{Action: "rename", ID: old, Revision: c.Revision, Name: "Wrong"})
				if w.importDone != nil || w.choiceDone != nil {
					t.Fatal("disabled card accepted refresh or stale rename")
				}
				return s.ID
			}
			one := check(1, first.ID, tc.firstLabel)
			w.browse(ctx, "nextsource", one)
			two := check(2, second.ID, tc.secondLabel)
			w.browse(ctx, "prevsource", two)
			back := check(1, first.ID, tc.firstLabel)
			if one == back || one == two {
				t.Fatal("reused source offer after paging")
			}
			w.browse(ctx, "nextsource", back)
			check(2, second.ID, tc.secondLabel)
			toggle("restore_source")
			p = providerPages(t, w)
			if p.Disabled || w.sourceView().Action != "refresh" || p.Cards == nil || p.Cards.Source == "" ||
				p.Cards.Label != tc.secondLabel || p.Subscriptions != 1 || w.sourceView().group != second.ID {
				t.Fatal("restored wrong subscription or display label")
			}
			w.browse(ctx, "prevsource", p.SourceID)
			check(1, first.ID, tc.firstLabel)
			if a.Load() != 1 || b.Load() != 1 || calls.Load() != 0 || w.cancel != nil {
				t.Fatal("unexpected subscription request or connection")
			}
		})
	}
}
