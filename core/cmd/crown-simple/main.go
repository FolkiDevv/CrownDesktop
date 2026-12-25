// Command crown-simple builds the stand-only Crown coordinator. It does
// not accept an installation path, core path, release feed or data root.
package main

import (
	"context"
	"log"
	"os"

	"ThroneCore/crown/desktop"
	"ThroneCore/crown/launchplan"
	"ThroneCore/crown/subscription"
)

func main() {
	action := "SHOW"
	if len(os.Args) > 2 {
		log.Fatal("invalid activation")
	}
	if len(os.Args) == 2 {
		switch os.Args[1] {
		case "-quit":
			action = "QUIT"
		case "-tray":
			action = "TRAY"
		default:
			action = os.Args[1]
		}
	}
	services := desktop.StandServices{
		Preview: subscription.Preview,
		Fetch: func(ctx context.Context, raw string) (desktop.StandServer, error) {
			p, err := subscription.FetchTest(ctx, raw)
			return desktop.StandServer(p), err
		},
		Config: func(p desktop.StandServer, port uint16) ([]byte, error) {
			return launchplan.Plan(launchplan.ShadowsocksServer{
				Host: p.Host, Port: p.Port, Method: p.Method, Password: p.Password,
			}, launchplan.Settings{LocalPort: port, Stats: true})
		},
	}
	if err := desktop.RunStand(action, services); err != nil {
		// Lower layers may return a path, user name or a provider response.
		log.Fatal("Crown: test coordinator unavailable")
	}
}
