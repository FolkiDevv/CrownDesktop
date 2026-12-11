// Package netcheck runs the network checks of «Починка» that the core does (design.md D8): the internet without the
// VPN, which also answers the whitelists and the Russian sites, the clock, the direct DNS and the DNS through the VPN.
// It gives measurements, not statuses: the API handlers turn them into the status, findings and values of a step, so
// the package needs nothing of the model.
//
// The checks without the VPN go through the physical network of netwatch (Physical), past the TUN, as the «Авто»
// watcher's probes do (prober). Requests carry no results of the checks and no identifiers (connection-repair «Без
// автоматической отправки»). Every check gives up as soon as its context is cancelled: «Остановить» ends it at once,
// and what it returns then says nothing.
//
// It ports internet, whitelists, clock, directDns, vpnDns, russianSites and secondLook of
// S/repair/DeviceRepairChecks.kt of FolkiDevv/Crown (ADR 0003).
package netcheck

import (
	"context"
	"crypto/x509"
	"time"

	"ThroneCore/crown/checkconfig"
	"ThroneCore/crown/netwatch"
	"ThroneCore/crown/prober"
)

const (
	// RecheckDelay is the pause before «Интернет без VPN» looks again at a network that went away during the check or
	// showed whitelists with an allowed address silent (design.md D6), as the watcher does.
	RecheckDelay = 3 * time.Second
	// SecondLookPause is the pause before a failed check is looked at again (SecondLook).
	SecondLookPause = 4 * time.Second
	// SecondLookQuick: a failure quicker than this may be a fluke and gets another look; a slower one waited out its
	// time and had no answer to miss.
	SecondLookQuick = 15 * time.Second
	// DNSWait bounds one DNS server's answer, both families included.
	DNSWait = 4 * time.Second
)

// settings are the times and fakes of the checks; the tests change them.
type settings struct {
	recheckDelay, secondLookPause, secondLookQuick, dnsWait time.Duration
	// dnsPort is the port of the network's own DNS servers.
	dnsPort uint16
	// rootCAs replaces the system roots of the HTTPS requests when set.
	rootCAs *x509.CertPool
	// timeURLs are the HTTPS and HTTP addresses that tell the time of host.
	timeURLs func(host string) (https, http string)
}

var defaults = settings{
	recheckDelay:    RecheckDelay,
	secondLookPause: SecondLookPause,
	secondLookQuick: SecondLookQuick,
	dnsWait:         DNSWait,
	dnsPort:         53,
	timeURLs: func(host string) (string, string) {
		return "https://" + host + "/", "http://" + host + "/"
	},
}

// Networks gives the physical network now; ok is false when there is none.
type Networks func() (network prober.Network, ok bool)

// Physical is the physical default network of netwatch whenever it is asked. mark is the TUN's output mark under
// auto_redirect on Linux, 0 for none: without it the bound sockets still go into the TUN.
func Physical(mark uint32) Networks {
	return func() (prober.Network, bool) {
		current := netwatch.Current()
		if current.Handle == 0 {
			return nil, false
		}
		return prober.Physical(current.Handle, mark), true
	}
}

// InternetResult is what «Интернет без VPN» found. «Белые списки» and «Российские сайты напрямую» read Result again
// instead of asking a second time.
type InternetResult struct {
	// Network is the physical network the check ran on, the one the later checks (time, direct DNS) use too; nil when
	// there was none.
	Network prober.Network
	// Result counts the answers of every address: no blocked address that answers ends the check early.
	Result prober.Result
	// Rechecked: the first look was inconclusive or partial, Result is the second one.
	Rechecked bool
}

// NoNetwork reports that there was no physical network to check.
func (r InternetResult) NoNetwork() bool { return r.Network == nil }

// Internet asks every address of cfg through the physical network and counts the answers (prober.Probe without
// stopAtNormal). A network that went away during the check, or whitelists with an allowed address silent, is looked
// at once more after RecheckDelay, on the physical network of that moment.
func Internet(ctx context.Context, networks Networks, cfg checkconfig.Config) InternetResult {
	return internet(ctx, networks, cfg, defaults, prober.Probe)
}

type probeFunc func(ctx context.Context, network prober.Network, cfg checkconfig.Config, stopAtNormal bool) prober.Result

func internet(ctx context.Context, networks Networks, cfg checkconfig.Config, s settings, probe probeFunc) InternetResult {
	network, ok := networks()
	if !ok {
		return InternetResult{}
	}
	result := InternetResult{Network: network, Result: probe(ctx, network, cfg, false)}
	if ctx.Err() != nil || !result.Result.Inconclusive() && !result.Result.Partial() {
		return result
	}
	if !sleep(ctx, s.recheckDelay) {
		return result
	}
	if again, ok := networks(); ok {
		result.Network = again
	}
	result.Result = probe(ctx, result.Network, cfg, false)
	result.Rechecked = true
	return result
}

// SecondLook runs check and, while its result failed quickly, looks again after SecondLookPause, up to tries looks in
// all: a single miss (a DNS answer lost, a VPN that has just started or reloaded) must not change a setting. A failure
// that took SecondLookQuick or longer waited out its time and is not looked at again; neither is anything after ctx is
// cancelled.
func SecondLook[T any](ctx context.Context, tries int, failed func(T) bool, check func(context.Context) T) T {
	return secondLook(ctx, tries, failed, check, defaults)
}

func secondLook[T any](ctx context.Context, tries int, failed func(T) bool, check func(context.Context) T, s settings) T {
	started := time.Now()
	result := check(ctx)
	for look := 1; look < tries && failed(result) && time.Since(started) < s.secondLookQuick; look++ {
		if !sleep(ctx, s.secondLookPause) {
			break
		}
		started = time.Now()
		result = check(ctx)
	}
	return result
}

// sleep waits d unless ctx is done first; false when it is.
func sleep(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
