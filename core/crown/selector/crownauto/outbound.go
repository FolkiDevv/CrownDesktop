package crownauto

import (
	"context"
	"io"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

	"ThroneCore/crown/selector"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/adapter/outbound"
	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/protocol/group"
	"github.com/sagernet/sing/common"
	E "github.com/sagernet/sing/common/exceptions"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
	"github.com/sagernet/sing/service"
)

// Register adds the type to registry.
func Register(registry *outbound.Registry) {
	outbound.Register[Options](registry, Type, New)
}

var (
	_ adapter.OutboundGroup           = (*Outbound)(nil)
	_ adapter.URLTestGroup            = (*Outbound)(nil)
	_ adapter.Referrer                = (*Outbound)(nil)
	_ adapter.InterfaceUpdateListener = (*Outbound)(nil)
	_ adapter.DialFailureListener     = (*Outbound)(nil)
	_ group.AutoSelectorGroup         = (*Outbound)(nil)
)

// Outbound is one crown-auto-selector: a policy of the runner of its box.
type Outbound struct {
	outbound.Adapter
	ctx      context.Context
	logger   log.ContextLogger
	manager  adapter.OutboundManager
	runner   *runner
	options  Options
	tiers    [][]string
	priority map[string]int
	retries  int

	// Set at start: the servers, and the handles of the plain ones (Selected).
	members map[string]adapter.Outbound
	handles map[string]adapter.Outbound

	// Under runner.access. preferred is the tier that goes first (PreferWhitelists).
	preferred        int
	pinned           string
	lastSwitchAt     time.Time
	lastSwitchReason string
	left             string // the server that move left
	unexplained      bool   // the memory does not know the selection under this name of the network (explainLocked)
	// unproven: the selection is what the memory gave, and has not answered yet. It is not stored as the last selection
	// until it does: that one is for the runs without the memory too.
	unproven bool

	closeOnce sync.Once
}

// New builds a crown-auto-selector; the outbound registry calls it.
func New(ctx context.Context, _ adapter.Router, logger log.ContextLogger, tag string, options Options) (adapter.Outbound, error) {
	if len(options.Outbounds) == 0 {
		return nil, E.New("missing tags")
	}
	switch options.Strategy {
	case "", group.StrategyLatency, group.StrategyPriority:
	default:
		return nil, E.New("unknown strategy: ", options.Strategy)
	}
	tiers, err := options.tiers()
	if err != nil {
		return nil, err
	}
	o := &Outbound{
		Adapter:  outbound.NewAdapter(Type, tag, []string{N.NetworkTCP, N.NetworkUDP}, options.Outbounds),
		ctx:      ctx,
		logger:   logger,
		manager:  service.FromContext[adapter.OutboundManager](ctx),
		options:  options,
		tiers:    tiers,
		priority: map[string]int{},
		retries:  options.DialRetries,
	}
	if o.retries <= 0 {
		o.retries = defaultDialRetries
	}
	if options.Strategy == group.StrategyPriority {
		for i, tier := range tiers {
			for _, member := range tier {
				o.priority[member] = i
			}
		}
	}
	if slices.Contains(options.Outbounds, options.Pinned) {
		o.pinned = options.Pinned
	}
	if tier := o.whitelistTier(); options.PreferLast && tier > 0 {
		o.preferred = tier
	}
	o.runner = hubOf(ctx).runner(ctx, logger, &o.options)
	o.runner.add(o)
	return o, nil
}

// policyConfig is the policy of o for the machine.
func (o *Outbound) policyConfig() selector.PolicyConfig {
	config := selector.PolicyConfig{Tag: o.Tag(), Tiers: o.tiers, Selected: o.cachedSelection(), Preferred: o.preferred}
	if o.options.Strategy != group.StrategyPriority {
		config.Strategy = selector.ByLatency
	}
	return config
}

// whitelistTier is the tier of the servers no tier of the priority strategy lists: in «Авто», the servers for
// whitelists. -1 when there are none, or no tiers.
func (o *Outbound) whitelistTier() int {
	if o.options.Strategy != group.StrategyPriority || len(o.options.Tiers) == 0 || len(o.tiers) <= len(o.options.Tiers) {
		return -1
	}
	return len(o.tiers) - 1
}

// PreferWhitelists puts the servers no tier lists (in «Авто», the servers for whitelists) first, or back last, on the
// run: the «Авто» watcher calls it with the switch of the whitelist rules (ADR 0013, «Входы и выходы»). False when o
// has no such servers.
func (o *Outbound) PreferWhitelists(on bool) bool {
	tier := o.whitelistTier()
	if tier < 0 {
		return false
	}
	if !on {
		tier = 0
	}
	o.runner.prefer(o, tier)
	return true
}

// cachedSelection is the selection the cache file kept from the last run, "" without one or with restore_selected
// false.
func (o *Outbound) cachedSelection() string {
	if o.options.RestoreSelected != nil && !*o.options.RestoreSelected {
		return ""
	}
	if cacheFile := service.FromContext[adapter.CacheFile](o.ctx); cacheFile != nil {
		return cacheFile.LoadSelected(o.Tag())
	}
	return ""
}

// switched notes when the selection moved and why. A search may move it twice, off a server that froze and then up a tier
// from the first one that answered: where the client tells the user why (learns), the cause is that of the first move.
func (o *Outbound) switched(now time.Time, a selector.Select, learns bool) {
	reason := a.Reason
	if learns && a.Cause != "" {
		reason = a.Cause
	}
	o.lastSwitchAt, o.lastSwitchReason, o.left, o.unexplained = now, string(reason), a.From, false
}

func (o *Outbound) storeSelected(server string) {
	if cacheFile := service.FromContext[adapter.CacheFile](o.ctx); cacheFile != nil {
		if err := cacheFile.StoreSelected(o.Tag(), server); err != nil {
			o.logger.Debug("crown-auto-selector: store selected: ", err)
		}
	}
}

func (o *Outbound) Start(stage adapter.StartStage, scope *adapter.Scope) error {
	switch stage {
	case adapter.StartStateStart:
		members := make(map[string]adapter.Outbound, len(o.options.Outbounds))
		handles := make(map[string]adapter.Outbound, len(o.options.Outbounds))
		for i, tag := range o.options.Outbounds {
			detour, loaded := o.manager.Outbound(tag)
			if !loaded {
				return E.New("outbound ", i, " not found: ", tag)
			}
			members[tag] = detour
			_, isGroup := detour.(adapter.OutboundGroup)
			_, isFlow := detour.(adapter.FlowOutbound)
			if !isGroup && !isFlow {
				handles[tag] = &memberHandle{Outbound: detour, group: o}
			}
		}
		o.members, o.handles = members, handles
		if scope != nil {
			scope.Add(o.Close)
		}
		return o.runner.start(o, members)
	case adapter.StartStateStarted:
		o.runner.run()
	}
	return nil
}

// Close stops o; the last crown-auto-selector of a runner stops it.
func (o *Outbound) Close() error {
	o.closeOnce.Do(func() {
		if o.members != nil {
			o.runner.release()
		}
	})
	return nil
}

func (o *Outbound) All() []string { return o.options.Outbounds }

// Selected is what the router resolves the group to. A plain server comes as a memberHandle: the router dials it
// through the group, which retries a failed dial through a backup and keeps the connection by server. Nested groups
// and flow outbounds come as they are.
func (o *Outbound) Selected(network string) adapter.Outbound {
	tag := o.runner.pick(o, network == N.NetworkUDP, nil, false)
	if handle := o.handles[tag]; handle != nil {
		return handle
	}
	if detour := o.members[tag]; detour != nil {
		return detour
	}
	return nil
}

// AttachConnection keeps a routed connection of a nested group or a flow outbound with the server it went through.
// A plain server's connections are kept by the dial (DialContext); the router attaches those too, with nothing to do.
func (o *Outbound) AttachConnection(closer io.Closer) func() {
	tag := o.runner.pick(o, false, nil, false)
	if _, plain := o.handles[tag]; plain || tag == "" {
		return func() {}
	}
	return o.runner.connsOf(o.Tag(), tag).Add(closer, false)
}

// References are the servers carrying new connections, for the idle connections of on-demand outbounds.
func (o *Outbound) References() ([]string, []string) {
	tcp := o.runner.pick(o, false, nil, false)
	udp := o.runner.pick(o, true, nil, false)
	references := []string{tcp}
	if udp != tcp {
		references = append(references, udp)
	}
	return references, nil
}

func (o *Outbound) DialContext(ctx context.Context, network string, destination M.Socksaddr) (net.Conn, error) {
	switch N.NetworkName(network) {
	case N.NetworkTCP, N.NetworkUDP:
	default:
		return nil, E.Extend(N.ErrUnknownNetwork, network)
	}
	if N.NetworkName(network) == N.NetworkUDP && o.refusesQUIC(ctx, destination) {
		return refusedFlow{destination}, nil
	}
	var conn net.Conn
	tag, err := o.dial(ctx, N.NetworkName(network), nil, func(detour adapter.Outbound) (io.Closer, error) {
		var err error
		conn, err = detour.DialContext(ctx, network, destination)
		return conn, err
	})
	if err != nil {
		return nil, err
	}
	// The traffic of a plain server is watched for silence; a UDP «connection» (udp_connect) closes with its server
	// like a TCP one.
	if N.NetworkName(network) == N.NetworkUDP {
		conn = &trackedConn{Conn: conn, track: o.runner.traffic.watch(&track{udp: true, quic: isQUIC(ctx, destination)}, tag)}
	} else {
		to, host, own := site(ctx, destination)
		tracked := &trackedConn{Conn: conn}
		if !own {
			tracked.host, host = host, "" // until the application shows it
		}
		tracked.track = o.runner.traffic.open(o.Tag(), tag, to, host)
		conn = tracked
	}
	return o.runner.connsOf(o.Tag(), tag).NewConn(conn, false), nil
}

// site is the address of a connection to destination, by the name the router knows it by (the one the application asked
// for, or the one sniffed) when there is one, and that name when it may be the one of a TLS site: the host a check may ask,
// once the application showed it (trackedConn.look). own: a connection of the core itself, to a DNS server. It comes with
// the name that server is asked for, so it goes by its address, which is no secret.
func site(ctx context.Context, destination M.Socksaddr) (to, host string, own bool) {
	metadata := adapter.ContextFrom(ctx)
	own = metadata == nil || !metadata.Destination.IsValid()
	switch {
	case destination.IsDomain() || own:
		host = destination.AddrString()
	case metadata.Destination.IsDomain() || metadata.Destination.Addr.Unmap() == destination.Addr.Unmap(): // else another hop
		host = metadata.Domain
	}
	if host == "" {
		return destination.String(), "", own
	}
	to = M.ParseSocksaddrHostPort(host, destination.Port).String()
	hop := !own && destination.IsDomain() && !strings.EqualFold(host, metadata.Destination.Fqdn) && !strings.EqualFold(host, metadata.Domain)
	if destination.Port != 443 || hop {
		host = ""
	}
	return to, host, own
}

// refusesQUIC reports whether destination is a QUIC one and QUIC does not pass through the server for UDP. That is no
// failure of the server and no reason to look for another one: the application takes TCP, which works. What the router
// knows to be something else than QUIC, or looked at and did not recognise (WireGuard, a game), has a chance yet.
func (o *Outbound) refusesQUIC(ctx context.Context, destination M.Socksaddr) bool {
	if metadata := adapter.ContextFrom(ctx); metadata != nil && metadata.Protocol == "" && metadata.SniffError != nil {
		return false
	}
	return isQUIC(ctx, destination) && o.runner.traffic.withoutQUIC(o.runner.pick(o, true, nil, false))
}

// isQUIC: a UDP flow to destination may be QUIC.
func isQUIC(ctx context.Context, destination M.Socksaddr) bool {
	if destination.Port != quicPort {
		return false
	}
	metadata := adapter.ContextFrom(ctx)
	return metadata == nil || metadata.Protocol == "" || metadata.Protocol == C.ProtocolQUIC
}

func (o *Outbound) ListenPacket(ctx context.Context, destination M.Socksaddr) (net.PacketConn, error) {
	if o.refusesQUIC(ctx, destination) {
		return refusedFlow{destination}, nil
	}
	tag, conn, err := o.openPacket(ctx, destination, "")
	if err != nil {
		return nil, err
	}
	flow := &udpFlow{group: o, ctx: ctx, destination: destination, conn: conn, server: tag,
		track: o.runner.traffic.watch(&track{udp: true, quic: isQUIC(ctx, destination)}, tag)}
	o.runner.addFlow(o.Tag(), tag, flow)
	return flow, nil
}

// dial opens a connection through the selection (for UDP, Machine.ForUDP); a failed attempt is a bad result for its
// server and is tried again through the best other server, up to retries more. The servers of skip are not tried. It
// returns the server the connection opened through.
func (o *Outbound) dial(ctx context.Context, network string, skip []string, open func(adapter.Outbound) (io.Closer, error)) (string, error) {
	var (
		tried   = slices.Clone(skip)
		lastErr error
	)
	for attempts := 0; attempts <= o.retries; {
		tag := o.runner.pick(o, network == N.NetworkUDP, tried, len(tried) > len(skip))
		if tag == "" || slices.Contains(tried, tag) {
			break
		}
		tried = append(tried, tag)
		detour := o.members[tag]
		if detour == nil || !common.Contains(detour.Network(), network) {
			continue
		}
		attempts++
		started := o.runner.stamp()
		closer, err := open(detour)
		if err != nil && closer != nil {
			closer.Close() // an outbound that returns both: keep nothing of a failed attempt
		}
		if err == nil {
			o.runner.dialed(tag, started, nil)
			return tag, nil
		}
		lastErr = err
		if ctx.Err() != nil {
			// The caller gave up: no word on the server.
			break
		}
		o.logger.DebugContext(ctx, "crown-auto-selector: ", tag, " failed: ", err)
		o.runner.dialed(tag, started, err)
	}
	if lastErr == nil {
		lastErr = E.New("no usable outbound")
	}
	return "", lastErr
}

// DialFailed is the bad result of a server the router dials itself (a nested group or a flow outbound): a
// memberHandle's dial already counted its own.
func (o *Outbound) DialFailed(detour adapter.Outbound, _ string, err error) {
	if _, isHandle := detour.(*memberHandle); isHandle {
		return
	}
	if E.IsMulti(err, context.Canceled, net.ErrClosed) {
		return // the client gave up, the server did nothing wrong
	}
	if _, member := o.members[detour.Tag()]; member {
		o.runner.dialed(detour.Tag(), time.Time{}, err)
	}
}

// InterfaceUpdated: without a NetworkSource, sing-box's word on the interfaces is the only sign of another network.
// One crown-auto-selector of the runner passes it on.
func (o *Outbound) InterfaceUpdated(_ context.Context) {
	o.runner.interfaceUpdated(o)
}

// URLTest checks every server now and returns the latencies of those that answered, for the clash API. The results
// stay out of the model: it runs its own checks.
func (o *Outbound) URLTest(ctx context.Context) (map[string]uint16, error) {
	timeout := o.runner.params.ProbeTimeout
	if timeout <= 0 {
		timeout = selector.DefaultParams().ProbeTimeout
	}
	var (
		access sync.Mutex
		wait   sync.WaitGroup
	)
	delays := map[string]uint16{}
	for tag, detour := range o.members {
		wait.Go(func() {
			probeCtx, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()
			latency, err := o.runner.probe(probeCtx, o.runner.link, detour)
			if err != nil {
				return
			}
			access.Lock()
			delays[tag] = uint16(min(latency.Milliseconds(), 65535))
			access.Unlock()
		})
	}
	wait.Wait()
	return delays, nil
}

// PerformUpdateCheck: the model takes no word from the clash API.
func (o *Outbound) PerformUpdateCheck() {}

// CheckOutbounds checks every server again now («recheck» of the client): every server is taken as untested, as after
// a change of network, so the selected one and the backups are checked at once and the rest soon after.
// Without a network it does nothing: NetworkChanged says a network is there, and the checks would fail for its want.
func (o *Outbound) CheckOutbounds() {
	o.runner.recheck()
}

// SelectOutbound pins tag, "" releases the pin; false for a tag that is not a server of o.
func (o *Outbound) SelectOutbound(tag string) bool {
	if tag != "" && !slices.Contains(o.options.Outbounds, tag) {
		return false
	}
	o.runner.access.Lock()
	o.pinned = tag
	if o.runner.view != nil {
		o.runner.view.Hold(o.Tag(), tag != "")
	}
	o.runner.access.Unlock()
	return true
}

func (o *Outbound) Status() group.AutoSelectorStatus {
	return o.runner.status(o)
}

// memberHandle carries a server's identity, so routing, traffic accounting and the clash API see the server, while the
// dial goes through the group.
type memberHandle struct {
	adapter.Outbound
	group *Outbound
}

func (h *memberHandle) DialContext(ctx context.Context, network string, destination M.Socksaddr) (net.Conn, error) {
	return h.group.DialContext(ctx, network, destination)
}

func (h *memberHandle) ListenPacket(ctx context.Context, destination M.Socksaddr) (net.PacketConn, error) {
	return h.group.ListenPacket(ctx, destination)
}
