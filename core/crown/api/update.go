package api

import (
	"context"
	"errors"

	"ThroneCore/crown/update"
	"ThroneCore/crown/update/route"
)

// updateSource is where CrownCheckUpdate reads the version files from without a test source; tests replace it.
var updateSource = update.GitHub

// The GUI checks the kill switch, explicit proxy and custom rules. The
// core additionally sees the effective whitelist and any third-party VPN.
func updateDirectAllowed(ctx context.Context) bool {
	state, err := QueryAutoState(ctx, &QueryAutoStateRequest{})
	return err == nil && !state.GetWhitelistRules() && state.GetWantedMode() != "whitelist" && state.GetZoneUse() == ""
}

// System networking does not bind around a VPN. It is only valid before
// the first attempt, with no Crown instance, even if an old mode is saved.
func updateIdle() bool {
	wiringAccess.Lock()
	defer wiringAccess.Unlock()
	return coreDialer == nil && coreBox == nil
}

func NextUpdateRoute(ctx context.Context, request *UpdateRouteRequest) (*UpdateRouteResponse, error) {
	direct := false
	if request.GetDirectAllowed() {
		if request.GetPrevious() == "" {
			direct = !request.GetTunnelAvailable() && updateIdle()
		} else {
			direct = request.GetTunnelAvailable() && currentDialer() != nil && updateDirectAllowed(ctx) && !telemetryRoutes().ForeignVPN
		}
	}
	next := route.NextRoute(request.GetPrevious(), request.GetFailure(), request.GetStatus(), request.GetTunnelAvailable(), direct, ctx.Err() != nil)
	return &UpdateRouteResponse{Route: next}, nil
}

// CheckUpdate never switches away from a tunnel itself. Direct exposes the
// user's IP and requires a fresh, explicit decision from the client. A legacy
// caller still gets only the running outbound, or normal networking when idle.
func CheckUpdate(ctx context.Context, request *CheckUpdateRequest) (*CheckUpdateResponse, error) {
	checker := &update.Checker{
		Source: updateSource,
		Dialer: func() update.DialFunc {
			if dial := currentDialer(); dial != nil {
				return update.DialFunc(dial)
			}
			return nil
		},
	}
	if request.GetSource() != "" {
		source, err := update.TestSource(request.GetSource())
		if err != nil {
			return nil, err
		}
		// A test source is on this machine: through the proxy outbound it would be the server's loopback.
		checker.Source, checker.Dialer = source, nil
	} else if request.GetRoute() != "" {
		var dial update.DialFunc
		switch request.GetRoute() {
		case "tunnel":
			dial = update.DialFunc(currentDialer())
			if dial == nil {
				return nil, errors.New("update tunnel unavailable")
			}
		case "system":
			if !updateIdle() {
				return nil, errors.New("update route changed during check")
			}
		case "direct":
			routes := telemetryRoutes()
			if routes.ForeignVPN || !updateDirectAllowed(ctx) {
				return nil, errors.New("direct updates blocked by network policy")
			}
			if routes.Core == nil || routes.Direct == nil {
				return nil, errors.New("no active tunnel and physical network for retry")
			}
			dial = update.DialFunc(routes.Direct)
		default:
			return nil, errors.New("unknown update route")
		}
		checker.Dialer = func() update.DialFunc { return dial }
	}
	offer, err := checker.Check(ctx, update.Request{
		Current:      request.GetCurrentVersion(),
		AllowPreview: request.GetAllowPreview(),
		Platform:     request.GetPlatform(),
	})
	if request.GetRoute() == "tunnel" && request.GetSource() == "" && ctx.Err() == nil && update.CanRetry(err) {
		return &CheckUpdateResponse{RetryableError: err.Error()}, nil
	}
	if err != nil || offer == nil {
		return &CheckUpdateResponse{}, err
	}
	return &CheckUpdateResponse{
		Found:   true,
		Version: offer.Version.String(),
		Preview: offer.Preview,
		Notes:   offer.Notes,
		PageUrl: offer.PageURL,
		File:    offer.File,
		FileUrl: offer.FileURL,
		Sha256:  offer.SHA256,
		Size:    offer.Size,
	}, nil
}
