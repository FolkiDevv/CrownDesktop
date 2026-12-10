// Package api answers the Crown methods of crown.proto on the core's RPC socket, next to Throne's libcore ones
// (ADR 0001): the client prepares a Start with the overlay (core/crown/overlay) and the tuning of the managed
// auto-selectors (core/crown/autotune), and reads the check configuration (core/crown/checkconfig) with the tier
// patterns of the servers for whitelists (core/crown/keywords).
//
// Throne's code reaches it at three hook points: core/internal/rpc/dispatch.go adds Handlers to its table, and
// rpc.Start takes the prepared Start (TakeStart) and runs its Adjust and Started.
//
// crown.pb.go is generated and committed, so go test needs no protoc. After a change of crown.proto, regenerate it
// with the toolchain of script/build_go.sh (protoc 36.2, protoc-gen-go v1.36.12):
//
//	cd core/crown/api && protoc -I . --go_out=. --go_opt=paths=source_relative crown.proto
package api

import (
	"context"
	"time"

	"ThroneCore/crown/autotune"
	"ThroneCore/crown/checkconfig"
	"ThroneCore/crown/keywords"
	"ThroneCore/crown/overlay"

	"google.golang.org/protobuf/proto"
)

// What a Start learns from the «Авто» session. The session (FolkiDevv/CrownDesktop#31) sets them, before the core
// serves its socket, to read its network observer; until then a Start is the cautious one: the core begins in
// overlay.ModeDefault and no stored server result counts.
var (
	// InitialMode is the clash mode a Start with the overlay begins in: overlay.ModeDefault or overlay.ModeWhitelist.
	InitialMode = func() string { return overlay.ModeDefault }
	// NetworkSince is when the session first saw the physical network the device is in now; zero when it is new or
	// unknown (autotune.Params).
	NetworkSince = func() time.Time { return time.Time{} }
	// CheckConfig is the check configuration in effect.
	CheckConfig = checkconfig.Bundled
)

// Handler answers one method: the request's protobuf in, the response's out. An error goes to the client as the
// call's error status.
type Handler = func(ctx context.Context, payload []byte) ([]byte, error)

// Handlers are the Crown methods by name, for the RPC dispatch table. Every name starts with "Crown", so none
// shadows a Throne method.
func Handlers() map[string]Handler {
	return map[string]Handler{
		"CrownPrepareStart":   handle(PrepareStart),
		"CrownGetCheckConfig": handle(GetCheckConfig),
	}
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
