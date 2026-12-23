// Package api answers the Crown methods of crown.proto on the core's RPC socket, next to Throne's libcore ones
// (ADR 0001): the client prepares a Start with the overlay (core/crown/overlay) and the tuning of the managed
// auto-selectors (core/crown/autotune), and reads the check configuration (core/crown/checkconfig) with the tier
// patterns of the servers for whitelists (core/crown/keywords). It runs the «Авто» session of the network watcher
// (core/crown/auto, session.go): the session, the traffic mode, the checks asked for and the watcher's state.
// It hands the client the list of «Сервисы маршрутизации» (core/crown/routing, routing.go).
// It also finds the Crown release a client updates to (core/crown/update, update.go).
// It answers the CrownTelemetry methods of telemetry.proto too (telemetry.go).
//
// Throne's code reaches it at its hook points: core/main.go calls Setup before it serves the socket;
// core/internal/rpc/dispatch.go adds Handlers to its table; rpc.Start takes the prepared Start (TakeStart), runs its
// Adjust and Started, and ends with CoreStarted, or StartFailed on a failure; rpc.Stop begins with CoreStopping.
//
// crown.pb.go and telemetry.pb.go are generated and committed, so go test needs no protoc. After a change of a .proto,
// regenerate its Go code with the toolchain of script/build_go.sh (protoc 36.2, protoc-gen-go v1.36.12):
//
//	cd core/crown/api && protoc -I . --go_out=. --go_opt=paths=source_relative crown.proto telemetry.proto
package api

import (
	"context"
	"time"

	"ThroneCore/crown/autotune"
	"ThroneCore/crown/keywords"

	"google.golang.org/protobuf/proto"
)

// What a Start learns from the «Авто» session (session.go): the watcher's state. Without a session a Start is the
// cautious one: the core begins in overlay.ModeDefault and no stored server result counts. Tests replace them.
var (
	// InitialMode is the clash mode a Start with the overlay begins in: overlay.ModeDefault or overlay.ModeWhitelist
	// (auto.Watcher.WantedMode).
	InitialMode = func() string { return currentWatcher().WantedMode() }
	// NetworkSince is when the session first saw the physical network the device is in now; zero when it is new or
	// unknown (autotune.Params, auto.Watcher.NetworkSince).
	NetworkSince = func() time.Time { return currentWatcher().NetworkSince() }
	// CheckConfig is the check configuration in effect: the downloaded one after Setup, the bundled one before.
	CheckConfig = storedConfig
	// RoutingServices is the list of «Сервисы маршрутизации» in effect: the downloaded one after Setup, the bundled one
	// before.
	RoutingServices = storedRoutingServices
)

// Handler answers one method: the request's protobuf in, the response's out. An error goes to the client as the
// call's error status.
type Handler = func(ctx context.Context, payload []byte) ([]byte, error)

// Handlers are the Crown methods by name, for the RPC dispatch table. Every name starts with "Crown", so none
// shadows a Throne method.
func Handlers() map[string]Handler {
	handlers := map[string]Handler{
		"CrownPrepareStart":       handle(PrepareStart),
		"CrownGetCheckConfig":     handle(GetCheckConfig),
		"CrownSetSession":         handle(SetSession),
		"CrownSetTrafficMode":     handle(SetTrafficMode),
		"CrownCheckNetwork":       handle(CheckNetwork),
		"CrownQueryAutoState":     handle(QueryAutoState),
		"CrownQueryAutoMemory":    handle(QueryAutoMemory),
		"CrownRefreshCheckConfig": handle(RefreshCheckConfig),
		"CrownGetRoutingServices": handle(GetRoutingServices),
		"CrownQueryRoutingState":  handle(QueryRoutingState),
		"CrownUpdateNetwork":      handle(UpdateNetwork),
		"CrownNextUpdateRoute":    handle(NextUpdateRoute),
		"CrownCancelUpdateCheck":  handle(CancelUpdateCheck),
		"CrownCheckUpdate":        handle(CheckUpdate),
		"CrownRepairPlan":         handle(answerRepairPlan),
		"CrownRepairCheck":        handle(answerRepairCheck),
		"CrownRepairVerdict":      handle(answerRepairVerdict),
		"CrownRepairExport":       handle(answerRepairExport),
		"CrownRepairRecordRun":    handle(RepairRecordRun),
	}
	for name, fn := range telemetryHandlers() {
		handlers[name] = fn
	}
	return handlers
}

func handle[Req any, PReq interface {
	*Req
	proto.Message
}, Resp proto.Message](fn func(context.Context, PReq) (Resp, error)) Handler {
	return func(ctx context.Context, payload []byte) ([]byte, error) {
		request := PReq(new(Req))
		if err := proto.Unmarshal(payload, request); err != nil {
			return nil, err
		}
		response, err := fn(ctx, request)
		if err != nil {
			return nil, err
		}
		return proto.Marshal(response)
	}
}

// GetCheckConfig answers CrownGetCheckConfig.
func GetCheckConfig(_ context.Context, _ *GetCheckConfigRequest) (*GetCheckConfigResponse, error) {
	config := CheckConfig()
	return &GetCheckConfigResponse{
		Version:              int32(config.Version),
		WlKeywords:           config.WLKeywords,
		WhitelistTierPattern: keywords.Pattern(config.WLKeywords),
		OrdinaryTierPattern:  keywords.NotPattern(config.WLKeywords),
		ConnectivityUrl:      autotune.ConnectivityURL(config),
	}, nil
}
