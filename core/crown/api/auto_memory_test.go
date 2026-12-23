package api_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"ThroneCore/crown/api"
	"ThroneCore/crown/overlay"
	"ThroneCore/crown/selector/experience"
)

// The client gives the memory with every Start and asks for what is new; a broken copy does not fail the Start.
func TestAutoMemoryOverTheSocket(t *testing.T) {
	setSession(t, overlay.ModeDefault)
	kept := experience.New()
	view := kept.View(map[string]string{"a": "a server"}, nil)
	view.Enter("a network")
	view.Picked("Авто", "a", time.Now())
	memory, _ := kept.Export(time.Now())

	c := serve(t)
	for _, given := range [][]byte{[]byte("not a memory"), memory} {
		c.prepare(t, &api.PrepareStartRequest{
			ManagedSelectorTags: []string{"Авто"},
			AutoSelectorTag:     "Авто",
			AutoLearning:        true,
			AutoMemory:          given,
		})
	}
	if _, startErr := c.start(t); startErr != "" {
		t.Fatal(startErr)
	}
	var state api.AutoMemory
	if err := c.call(t, "CrownQueryAutoMemory", &api.QueryAutoMemoryRequest{KnownRevision: -1}, &state); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(state.GetMemory()), firstPlace(t, memory)) {
		t.Errorf("the kept network is not in %q", state.GetMemory())
	}
	var again api.AutoMemory
	if err := c.call(t, "CrownQueryAutoMemory", &api.QueryAutoMemoryRequest{KnownRevision: state.GetRevision()}, &again); err != nil {
		t.Fatal(err)
	}
	if again.GetRevision() == state.GetRevision() && len(again.GetMemory()) != 0 {
		t.Error("the same memory is sent again")
	}
}

func firstPlace(t *testing.T, memory []byte) string {
	t.Helper()
	var stored struct{ Places map[string]any }
	if err := json.Unmarshal(memory, &stored); err != nil {
		t.Fatal(err)
	}
	for place := range stored.Places {
		return place
	}
	t.Fatal("no place")
	return ""
}
