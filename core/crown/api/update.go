package api

import (
	"context"
	"errors"
	"slices"
	"sync"

	"ThroneCore/crown/netwatch"
	"ThroneCore/crown/update"
	"ThroneCore/crown/update/route"
)

// updateSource is where CrownCheckUpdate reads the version files from without a test source; tests replace it.
var updateSource = update.GitHub

// Tests substitute independent tunnel and physical-network endpoints.
var updateRoutes = telemetryRoutes

// The updater issues one check at a time. A cancellation can arrive while a
// request is in flight, between routes or before the worker enters the RPC.
// Only a retryable tunnel failure grants one direct retry. A delayed cancel
// for a different check cannot restore a revoked grant.
var updateCheck struct {
	sync.Mutex
	active, retry string
	stop          context.CancelFunc
	// Cancellation RPCs run on separate threads and can arrive out of order.
	// Keep recent IDs for first attempts; retries always require a matching grant.
	cancelled [16]string
}

func CancelUpdateCheck(_ context.Context, req *CancelUpdateCheckRequest) (*CancelUpdateCheckResponse, error) {
	id := req.GetCheckId()
	if id == "" || len(id) > 64 {
		return nil, errors.New("invalid update check ID")
	}
	updateCheck.Lock()
	defer updateCheck.Unlock()
	if !slices.Contains(updateCheck.cancelled[:], id) {
		copy(updateCheck.cancelled[1:], updateCheck.cancelled[:])
		updateCheck.cancelled[0] = id
	}
	if updateCheck.retry == id {
		updateCheck.retry = ""
	}
	if updateCheck.active == id {
		updateCheck.stop()
	}
	return &CancelUpdateCheckResponse{}, nil
}

func startUpdateCheck(ctx context.Context, id string, direct bool) (context.Context, func(), error) {
	updateCheck.Lock()
	defer updateCheck.Unlock()
	if slices.Contains(updateCheck.cancelled[:], id) || (direct && updateCheck.retry != id) {
		return nil, nil, context.Canceled
	}
	if len(id) > 64 || updateCheck.active != "" {
		return nil, nil, errors.New("invalid or overlapping update check")
	}
	updateCheck.retry = ""
	ctx, stop := context.WithCancel(ctx)
	updateCheck.active, updateCheck.stop = id, stop
	return ctx, func() {
		updateCheck.Lock()
		defer updateCheck.Unlock()
		stop()
		updateCheck.active, updateCheck.stop = "", nil
	}, nil
}

// UpdateNetwork identifies the physical default, never Crown's virtual
// adapter. The client asks the OS about cost for this specific interface.
func UpdateNetwork(_ context.Context, _ *UpdateNetworkRequest) (*UpdateNetworkResponse, error) {
	return updateNetworkResponse(netwatch.Current(), telemetryRoutes().ForeignVPN), nil
}

func updateNetworkResponse(n netwatch.Network, foreignVPN bool) *UpdateNetworkResponse {
	if n.Handle == 0 || n.Index <= 0 || n.Name == "" || foreignVPN {
		return &UpdateNetworkResponse{}
	}
	return &UpdateNetworkResponse{InterfaceIndex: uint32(n.Index), InterfaceName: n.Name}
}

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
			direct = request.GetTunnelAvailable() && currentDialer() != nil && updateDirectAllowed(ctx) && !updateRoutes().ForeignVPN
		}
	}
	updateCheck.Lock()
	id := request.GetCheckId()
	cancelled := id != "" && (slices.Contains(updateCheck.cancelled[:], id) || (request.GetPrevious() == "tunnel" && updateCheck.retry != id))
	updateCheck.Unlock()
	next := route.NextRoute(request.GetPrevious(), request.GetFailure(), request.GetStatus(), request.GetTunnelAvailable(), direct, cancelled || ctx.Err() != nil)
	return &UpdateRouteResponse{Route: next}, nil
}

// CheckUpdate never switches away from a tunnel itself. Direct exposes the
// user's IP and requires a fresh, explicit decision from the client. A legacy
// caller still gets only the running outbound, or normal networking when idle.
func CheckUpdate(ctx context.Context, request *CheckUpdateRequest) (*CheckUpdateResponse, error) {
	if id := request.GetCheckId(); id != "" {
		// The loopback test source starts directly and never uses a retry route.
		directRetry := request.GetSource() == "" && request.GetRoute() == "direct"
		checked, done, err := startUpdateCheck(ctx, id, directRetry)
		if err != nil {
			return nil, err
		}
		defer done()
		ctx = checked
	}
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
			routes := updateRoutes()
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
	if request.GetRoute() == "tunnel" && request.GetSource() == "" && update.CanRetry(err) {
		updateCheck.Lock()
		if ctx.Err() == nil && request.GetCheckId() != "" {
			updateCheck.retry = request.GetCheckId()
		}
		updateCheck.Unlock()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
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
