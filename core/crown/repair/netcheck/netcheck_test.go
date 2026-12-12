package netcheck

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"ThroneCore/crown/checkconfig"
	"ThroneCore/crown/prober"
	"ThroneCore/crown/regime"
)

func TestSecondLookRepeatsAQuickFailure(t *testing.T) {
	s := testSettings(nil)
	for _, c := range []struct {
		name  string
		tries int
		fails int
		looks int
	}{
		{"passes at once", 3, 0, 1},
		{"passes on the second look", 3, 1, 2},
		{"fails every look", 2, 5, 2},
		{"three looks at most", 3, 5, 3},
		{"one try", 1, 5, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			looks := 0
			result := secondLook(context.Background(), c.tries, func(ok bool) bool { return !ok }, func(context.Context) bool {
				looks++
				return looks > c.fails
			}, s)
			if looks != c.looks || result != (c.fails < c.looks) {
				t.Fatalf("%d looks with result %v, want %d", looks, result, c.looks)
			}
		})
	}
}

func TestSecondLookDoesNotRepeatAFailureByTimeout(t *testing.T) {
	s := testSettings(nil)
	s.secondLookQuick = 50 * time.Millisecond
	looks := 0
	secondLook(context.Background(), 3, func(ok bool) bool { return !ok }, func(context.Context) bool {
		looks++
		// It waited out its time limit.
		time.Sleep(60 * time.Millisecond)
		return false
	}, s)
	if looks != 1 {
		t.Fatalf("%d looks, want 1: a failure by timeout had no answer to miss", looks)
	}
}

func TestSecondLookStopsWhenCancelled(t *testing.T) {
	s := testSettings(nil)
	s.secondLookPause = time.Minute
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	looks := 0
	started := time.Now()
	secondLook(ctx, 3, func(ok bool) bool { return !ok }, func(context.Context) bool {
		looks++
		return false
	}, s)
	if looks != 1 || time.Since(started) > time.Second {
		t.Fatalf("%d looks in %v, want the pause cut short", looks, time.Since(started))
	}
}

func TestSecondLookOfDNS(t *testing.T) {
	// The DNS results tell their own failure: no answer is one, an unsupported server or a stopped core is not.
	for _, c := range []struct {
		result DNSResult
		looks  int
	}{
		{DNSResult{}, 2},
		{DNSResult{Unsupported: true}, 1},
		{DNSResult{VPNOff: true}, 1},
	} {
		looks := 0
		secondLook(context.Background(), 2, DNSResult.Failed, func(context.Context) DNSResult {
			looks++
			return c.result
		}, testSettings(nil))
		if looks != c.looks {
			t.Fatalf("%+v: %d looks, want %d", c.result, looks, c.looks)
		}
	}
}

// fakeNetwork is a network of a test known by its name.
type fakeNetwork struct {
	testNetwork
	name string
}

func networksOf(networks ...*fakeNetwork) Networks {
	var next atomic.Int32
	return func() (prober.Network, bool) {
		i := int(next.Add(1)) - 1
		if len(networks) == 0 {
			return nil, false
		}
		return networks[min(i, len(networks)-1)], true
	}
}

func TestInternetWithoutANetwork(t *testing.T) {
	result := internet(context.Background(), networksOf(), checkconfig.Config{}, testSettings(nil),
		func(context.Context, prober.Network, checkconfig.Config, bool) prober.Result {
			t.Fatal("probed without a network")
			return prober.Result{}
		})
	if !result.NoNetwork() {
		t.Fatalf("result %+v, want no network", result)
	}
}

func TestInternetCountsEveryAnswer(t *testing.T) {
	wifi := &fakeNetwork{name: "wifi"}
	var probes int
	result := internet(context.Background(), networksOf(wifi), checkconfig.Config{}, testSettings(nil),
		func(_ context.Context, network prober.Network, _ checkconfig.Config, stopAtNormal bool) prober.Result {
			probes++
			if stopAtNormal {
				t.Fatal("«Починка» stops at the first blocked answer")
			}
			return prober.Result{
				Allowed: []regime.ProbeOutcome{regime.Reachable, regime.Reachable},
				Blocked: []regime.ProbeOutcome{regime.Reachable, regime.Timeout},
			}
		})
	if probes != 1 || result.Rechecked || result.Network != wifi || result.Result.Regime() != regime.Normal {
		t.Fatalf("result %+v after %d probes, want one normal look on wifi", result, probes)
	}
}

func TestInternetLooksAgainOnTheNetworkOfThatMoment(t *testing.T) {
	for _, c := range []struct {
		name  string
		first prober.Result
	}{
		{"network gone", prober.Result{Allowed: []regime.ProbeOutcome{regime.NetworkGone}, LinkLost: true}},
		{"partial whitelists", prober.Result{
			Allowed: []regime.ProbeOutcome{regime.Reachable, regime.Timeout},
			Blocked: []regime.ProbeOutcome{regime.Timeout},
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			wifi, cellular := &fakeNetwork{name: "wifi"}, &fakeNetwork{name: "cellular"}
			var probed []string
			result := internet(context.Background(), networksOf(wifi, cellular), checkconfig.Config{}, testSettings(nil),
				func(_ context.Context, network prober.Network, _ checkconfig.Config, _ bool) prober.Result {
					probed = append(probed, network.(*fakeNetwork).name)
					if len(probed) == 1 {
						return c.first
					}
					return prober.Result{Allowed: []regime.ProbeOutcome{regime.Unreachable}}
				})
			if len(probed) != 2 || probed[1] != "cellular" || !result.Rechecked || result.Network != cellular ||
				result.Result.Regime() != regime.NoInternet {
				t.Fatalf("probed %v, result %+v: want the second look on cellular", probed, result)
			}
		})
	}
}

func TestInternetStopsWhenCancelled(t *testing.T) {
	s := testSettings(nil)
	s.recheckDelay = time.Minute
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	probes := 0
	started := time.Now()
	internet(ctx, networksOf(&fakeNetwork{}), checkconfig.Config{}, s,
		func(context.Context, prober.Network, checkconfig.Config, bool) prober.Result {
			probes++
			return prober.Result{LinkLost: true}
		})
	if probes != 1 || time.Since(started) > time.Second {
		t.Fatalf("%d probes in %v, want the pause cut short", probes, time.Since(started))
	}
}
