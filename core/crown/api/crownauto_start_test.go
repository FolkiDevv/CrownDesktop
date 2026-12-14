package api_test

import (
	"testing"

	"ThroneCore/crown/api"
	"ThroneCore/crown/overlay"
	"ThroneCore/gen"
)

// With the flag the core starts «Авто» on crown-auto-selector, and the client reads its state as before.
func TestStartWithTheFlagRunsCrownsOwnSelector(t *testing.T) {
	setSession(t, overlay.ModeDefault)
	c := serve(t)
	c.prepare(t, &api.PrepareStartRequest{
		ManagedSelectorTags: []string{"Авто"},
		AutoSelectorTag:     "Авто",
		CrownAutoSelector:   true,
	})
	_, startErr := c.start(t)
	if startErr != "" {
		t.Fatal(startErr)
	}
	var response gen.QueryAutoSelectorsResponse
	if err := c.call(t, "QueryAutoSelectors", &gen.EmptyReq{}, &response); err != nil {
		t.Fatal(err)
	}
	var auto *gen.AutoSelectorStatus
	for _, group := range response.GetGroups() {
		if group.GetTag() == "Авто" {
			auto = group
		}
	}
	// auto-selector reports its balance mode, "rotate", even without balancing; crown-auto-selector has none.
	if auto == nil || auto.GetBalanceMode() != "" || auto.GetMembersTotal() != 2 || len(auto.GetMembers()) != 2 ||
		auto.GetSelected() == "" {
		t.Fatalf("«Авто» is not crown-auto-selector: %v", &response)
	}

}
