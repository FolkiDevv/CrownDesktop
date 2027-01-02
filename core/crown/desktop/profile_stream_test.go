package desktop

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func sampleRows(n int) []serverView {
	rows := make([]serverView, n)
	for i := range rows {
		rows[i] = serverView{ID: fmt.Sprintf("%016x", i), Name: strings.Repeat("<&\"\\\u2028", 13), Availability: available, Selected: i == n-1, Selectable: i != n-1}
	}
	return rows
}

func TestProfileHandshake(t *testing.T) {
	for _, in := range []struct {
		hello      string
		stream, ok bool
	}{
		{`{"id":1,"action":"hello","version":4}`, true, true},
		{`{"id":1,"action":"hello","version":4}`, false, false},
		{`{"id":1,"action":"hello","version":2}`, false, true},
		{`{"id":1,"action":"hello","version":2}`, true, false},
		{`{"id":1,"action":"hello","version":4,"server":"x"}`, true, false},
		{`{"id":1,"action":"hello","version":4}{}`, true, false},
		{`{"id":2,"action":"hello","version":4}`, true, false},
		{`{"id":1,"action":"connect","version":4}`, true, false},
	} {
		_, err := profileCommand(in.hello, 0, 0, in.stream)
		if (err == nil) != in.ok {
			t.Fatal(in.hello, err)
		}
	}
	for _, line := range []string{`{"id":1,"action":"show"}`, `{"id":2,"action":"hello","version":4}`, `{"id":2,"action":"select","server":"x"}`} {
		if _, err := profileCommand(line, 1, 4, true); err == nil {
			t.Fatalf("accepted %s", line)
		}
	}
}

func TestProfileStream(t *testing.T) {
	w, _ := profileWindowFixture(t)
	if needsProfileStream(w.list.rows) {
		t.Fatal("small list changed protocol")
	}
	for _, n := range []int{1, 47, 48, 49, 96, 97, 1002, profileMaxRows} {
		w.list.rows = sampleRows(n)
		w.idle()
		w.state.Phase = "connected"
		w.state.Seconds = ^uint64(0)
		w.state.Error = strings.Repeat("Б", 160)
		if !needsProfileStream(w.list.rows) {
			if _, err := w.frames(2); err != nil {
				t.Fatal("v2 capacity", err)
			}
		} else if _, err := w.frames(2); n > 200 && err == nil {
			t.Fatal("oversized v2 frame")
		}
		var list uint64
		for i := 0; i < 6; i++ {
			if i == 1 {
				w.state.Visible = !w.state.Visible
			}
			if i == 2 {
				w.cancel = func() {}
			}
			if i == 4 {
				w.sentList = 0
			} // replacement pipe
			if i == 5 {
				w.cancel = nil
			}
			lines, err := w.frames(profileProtocol)
			if err != nil {
				t.Fatal(err)
			}
			full := i == 0 || i == 4
			if (len(lines) > 1) != full {
				t.Fatal("incorrect reuse", i, len(lines))
			}
			if full {
				list = w.state.Revision
			}
			var got []serverView
			for k, line := range lines {
				var p profilePacket
				if len(line) >= jsonLimit || strings.Contains(line, "\n") || json.Unmarshal([]byte(line), &p) != nil ||
					p.Count != n || p.Revision != w.state.Revision || p.List != list || p.Version != profileProtocol {
					t.Fatal("bad packet", n, i, k)
				}
				if k == len(lines)-1 {
					if i == 2 || i == 5 {
						if p.Flags == nil || p.Flags.Selected != n || len(p.Flags.Selectable) != (n+31)/32 {
							t.Fatal("missing row flags")
						}
						for j, r := range w.list.rows {
							enabled := p.Flags.Selectable[j/32]&(1<<(j%32)) != 0
							if enabled != (r.Selectable && w.cancel == nil) {
								t.Fatalf("wrong permission for row %d", j)
							}
						}
					} else if p.Flags != nil {
						t.Fatal("unexpected flag change")
					}
					if p.Offset != nil || p.Rows != nil || p.State == nil || p.State.Version != 2 || p.State.Revision != p.Revision || p.State.Seconds != w.state.Seconds || p.State.Servers == nil || len(p.State.Servers) != 0 {
						t.Fatal("bad commit")
					}
					continue
				}
				if p.State != nil || p.Offset == nil || *p.Offset != len(got) || len(p.Rows) != min(n-len(got), 48) {
					t.Fatal("bad part", n, i, k)
				}
				got = append(got, p.Rows...)
			}
			if full {
				want := slices.Clone(w.list.rows)
				if w.cancel != nil {
					for j := range want {
						want[j].Selectable = false
					}
				}
				if !slices.Equal(got, want) {
					t.Fatal("row loss or changes", n, i)
				}
			}
		}
	}
	w.state.Servers = make([]serverView, profileMaxRows+1)
	if _, err := w.frames(profileProtocol); err == nil {
		t.Fatal("transport exceeded limit")
	}
}

func BenchmarkCatalogUpdate(b *testing.B) {
	for _, n := range []int{48, 1002} {
		for _, mode := range []string{"full", "reference", "lock", "resend"} {
			b.Run(fmt.Sprintf("%d/%s", n, mode), func(b *testing.B) {
				w, _ := profileWindowFixture(b)
				w.list.rows = sampleRows(n)
				for i := range w.list.rows {
					w.list.rows[i].Name = "Amsterdam"
				}
				w.idle()
				w.cancel = func() {}
				w.state.Phase = "connected"
				frames, err := w.frames(profileProtocol)
				if err != nil {
					b.Fatal(err)
				}
				b.ReportAllocs()
				for b.Loop() {
					w.state.Seconds++
					if mode == "lock" || mode == "resend" {
						if w.cancel == nil {
							w.cancel = func() {}
						} else {
							w.cancel = nil
						}
					}
					if mode == "full" || mode == "resend" {
						w.sentList = 0
					}
					frames, err = w.frames(profileProtocol)
					if err != nil {
						b.Fatal(err)
					}
				}
				total := 0
				for _, line := range frames {
					total += len(line) + 1
				}
				b.ReportMetric(float64(total), "wire-B/op")
			})
		}
	}
}

func TestProfileStreamChanges(t *testing.T) {
	w, _ := profileWindowFixture(t)
	if lines, err := w.frames(profileProtocol); err != nil || len(lines) != 2 {
		t.Fatal("first list", err)
	}
	selectAndWait(w, t.Context(), command{Action: "select", Server: w.list.rows[2].ID})
	lines, err := w.frames(profileProtocol)
	var p profilePacket
	if err != nil || len(lines) != 1 || json.Unmarshal([]byte(lines[0]), &p) != nil || p.List != 1 || p.Flags == nil || p.Flags.Selected != 3 || p.Flags.Selectable[0] != 1 {
		t.Fatal("wrong choice or disabled server", err)
	}
	for _, field := range []string{"name", "id", "availability"} {
		next := slices.Clone(w.list.rows)
		switch field {
		case "name":
			next[2].Name = "second"
		case "id":
			next[2].ID = "other"
		case "availability":
			next[1].Availability = "invalid"
		}
		w.list.rows = next
		w.idle()
		if lines, err := w.frames(profileProtocol); err != nil || len(lines) != 2 {
			t.Fatal("stale list", field)
		}
	}
}
