//go:build with_clash_api

package launchplan

import (
	"context"
	"testing"

	"ThroneCore/internal/boxmain"

	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/common/trafficcontrol"
	"github.com/sagernet/sing-box/include"
	"github.com/sagernet/sing/service"
)

// trafficManager creates the box without starting it (no listener opens) and says whether QueryStats would find
// the traffic manager it reads (core/internal/rpc/stats.go).
func trafficManager(t *testing.T, plan []byte) bool {
	t.Helper()
	ctx, cancel := context.WithCancel(service.ContextWithDefaultRegistry(include.Context(context.Background())))
	defer cancel()
	instance, err := box.New(box.Options{Context: ctx, Options: parse(t, plan)})
	if err != nil {
		t.Fatalf("the core refused the plan: %v", err)
	}
	defer instance.Close()
	return service.PtrFromContext[trafficcontrol.Manager](ctx) != nil
}

func TestStatsGiveQueryStatsItsTrafficManager(t *testing.T) {
	server := ShadowsocksServer{Host: standHost, Port: standPort, Method: standMethod, Password: standPassword}
	stats, err := Plan(server, Settings{LocalPort: localPort, Stats: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := boxmain.Check(stats); err != nil {
		t.Fatalf("CheckConfig refused the plan with stats: %v", err)
	}
	if !trafficManager(t, stats) {
		t.Errorf("with stats the core has no traffic manager: QueryStats would count nothing")
	}
	// The control: without the switch QueryStats answers with empty counters, which is why the switch exists.
	if trafficManager(t, standPlan(t)) {
		t.Errorf("the plan without stats has a traffic manager; the switch is not needed")
	}
}
