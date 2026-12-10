package netwatch

import (
	"errors"
	"net"
	"net/netip"

	"ThroneCore/internal/netmon"

	"github.com/sagernet/sing/common/control"
)

// route is a default route: the interface it goes through (by index, or by name where the OS lists names) and its
// next hop, unspecified for an on-link route.
type route struct {
	index   int
	name    string
	gateway netip.Addr
}

// kind is what the OS tells about an interface beyond net.Interface.
type kind struct {
	virtual  bool
	cellular bool
}

// systemSource reads the OS: interfaces, default routes and the interface kinds; the default interface is
// internal/netmon's, the choice of sing-box's auto_detect_interface.
type systemSource struct {
	// Its own, not netmon's: netmon's monitor updates its finder on a goroutine of its own.
	finder *control.DefaultInterfaceFinder
}

func newSystemSource() *systemSource {
	netmon.Start()
	return &systemSource{finder: control.NewDefaultInterfaceFinder()}
}

func (s *systemSource) snapshot() (Snapshot, error) {
	if err := s.finder.Update(); err != nil {
		return Snapshot{}, err
	}
	routes, err := defaultRoutes()
	if err != nil {
		return Snapshot{}, err
	}
	var snapshot Snapshot
	if ifc := netmon.DefaultInterface(); ifc != nil {
		snapshot.Default = ifc.Index
	}
	for _, ifc := range s.finder.Interfaces() {
		k := kindOf(ifc)
		it := Interface{
			Index:     ifc.Index,
			Name:      ifc.Name,
			Up:        ifc.Flags&net.FlagUp != 0 && ifc.Flags&net.FlagRunning != 0,
			Addresses: ifc.Addresses,
			Virtual:   k.virtual || ifc.Flags&net.FlagLoopback != 0,
			Cellular:  k.cellular,
		}
		for _, r := range routes {
			if r.index == ifc.Index || r.index == 0 && r.name == ifc.Name {
				it.Gateways = append(it.Gateways, r.gateway)
			}
		}
		snapshot.Interfaces = append(snapshot.Interfaces, it)
	}
	return snapshot, nil
}

func (s *systemSource) watch(changed func()) (func(), error) {
	updates, monitor := netmon.UpdateMonitor(), netmon.Monitor()
	if updates == nil || monitor == nil {
		return nil, errors.New("internal/netmon is not running")
	}
	// Route and interface changes, all of them: a network that is not the default can reconnect too.
	onUpdate := updates.RegisterCallback(changed)
	// The default interface, which netmon settles on a second after the last change.
	onDefault := monitor.RegisterCallback(func(*control.Interface, int) { changed() })
	return func() {
		updates.UnregisterCallback(onUpdate)
		monitor.UnregisterCallback(onDefault)
	}, nil
}

func (s *systemSource) dnsServers(index int, name string) []netip.Addr {
	return interfaceDNS(index, name)
}
