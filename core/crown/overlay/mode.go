package overlay

import (
	"context"
	"strconv"
	"strings"
	"sync"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/common/trafficcontrol"
	"github.com/sagernet/sing-box/experimental/clashmode"
	E "github.com/sagernet/sing/common/exceptions"
	"github.com/sagernet/sing/service"
)

// Sync sets the clash mode the client wants right after the core started: the mode manager took the mode its cache
// file kept from the last run, not InitialMode.
func Sync(ctx context.Context, wanted string) error {
	_, err := SetMode(ctx, wanted)
	return err
}

// SetMode switches the running core, whose context is ctx, to mode (empty is ModeDefault) and closes every connection,
// so the apps reconnect by the new rules; the core and the TUN stay. A core whose config does not carry the overlay
// is left as it is: its mode list lacks ModeWhitelist, it routes by its profile. Without a change nothing is closed.
func SetMode(ctx context.Context, mode string) (changed bool, err error) {
	manager := service.PtrFromContext[clashmode.Manager](ctx)
	if manager == nil {
		// No mode manager: no clash_mode rule matches, the core routes by its profile as in ModeDefault.
		return false, nil
	}
	modes := manager.ModeList()
	if !hasMode(modes, ModeWhitelist) {
		return false, nil
	}
	if mode == "" {
		mode = ModeDefault
	}
	if !hasMode(modes, mode) {
		return false, E.New("clash mode ", strconv.Quote(mode), " is not one of the core's ", strings.Join(modes, ", "))
	}
	// The manager does not guard its mode: the check, the switch and the reset go as one.
	setModeAccess.Lock()
	defer setModeAccess.Unlock()
	if strings.EqualFold(manager.Mode(), mode) {
		return false, nil
	}
	manager.SetMode(mode)
	resetConnections(ctx)
	return true, nil
}

var setModeAccess sync.Mutex

func hasMode(modes []string, mode string) bool {
	for _, it := range modes {
		if strings.EqualFold(it, mode) {
			return true
		}
	}
	return false
}

// resetConnections closes what the connection manager holds, as the Android core's resetNetwork does, and every
// connection the traffic manager tracks, as the CloseConnections RPC does: the latter include the ones an outbound
// handles itself.
func resetConnections(ctx context.Context) {
	if connections := service.FromContext[adapter.ConnectionManager](ctx); connections != nil {
		connections.CloseAll()
	}
	if traffic := service.PtrFromContext[trafficcontrol.Manager](ctx); traffic != nil {
		traffic.CloseAllConnections()
	}
}
