package subscription

import (
	"context"
	"errors"
	"testing"
)

func TestFetchStandListKeepsEveryLineInOrder(t *testing.T) {
	s := newStand(t)
	list, err := FetchStandList(context.Background(), s.sub(""))
	if err != nil {
		t.Fatal(err)
	}
	if list.Group != "Crown normal" || len(list.Entries) != len(standVariants[1]) {
		t.Fatalf("group %q, %d entries", list.Group, len(list.Entries))
	}
	for i, want := range standVariants[1] {
		e := list.Entries[i]
		if e.Server == nil || e.Server.Name != want.name || e.Server.Group != list.Group {
			t.Fatalf("entry %d: %+v", i, e)
		}
		if e.Usable() != want.working {
			t.Fatalf("%s: usable %v, reason %q", want.name, e.Usable(), e.Reason)
		}
		if !want.working && e.Reason != ReasonUnroutable {
			t.Fatalf("%s: reason %q", want.name, e.Reason)
		}
	}
	// Group is set on a copy: the answer's own servers stay as parsed.
	s.setVariant(2)
	again, err := FetchStandList(context.Background(), s.sub(""))
	if err != nil || again.Entries[5].Server.Name != "🇫🇮 Helsinki 2" || list.Entries[6].Server.Name != "🇫🇮 Helsinki" {
		t.Fatalf("variant 2: %v", err)
	}
}

func TestFetchStandListRefusals(t *testing.T) {
	s := newStand(t)
	for _, mode := range []string{"devicelimit", "devicelimit-empty", "placeholders", "refused"} {
		if _, err := FetchStandList(context.Background(), s.sub(mode)); !errors.Is(err, ErrNoServer) {
			t.Errorf("%s: %v", mode, err)
		}
	}
	for _, raw := range []string{"https://github.com/sub", "file:///etc/passwd", "http://10.0.0.1/sub"} {
		if _, err := FetchStandList(context.Background(), raw); err == nil {
			t.Errorf("%s accepted", raw)
		}
	}
}
