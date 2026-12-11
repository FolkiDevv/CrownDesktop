package telemetry

import (
	"sync"

	"ThroneCore/crown/netwatch"
)

// netContext is EventCommon.net of an event recorded now: the kind of the physical default network netwatch sees.
// Tests replace it.
var netContext = func() NetContext { return NetContext{Type: netKinds.of(netwatch.Current())} }

// netKinds keeps the kind of the networks seen, asked of the OS once per network.
var netKinds kindCache

type kindCache struct {
	access sync.Mutex
	handle netwatch.Handle
	kind   string
}

func (c *kindCache) of(network netwatch.Network) string {
	if network.Handle == 0 {
		return NetNone
	}
	c.access.Lock()
	defer c.access.Unlock()
	if c.handle != network.Handle {
		c.handle, c.kind = network.Handle, interfaceKind(network.Index, network.Name)
	}
	return c.kind
}
