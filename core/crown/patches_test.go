package crown

import (
	"context"
	"net"
	"testing"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/adapter/outbound"
	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/include"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing-box/protocol/group"
	"github.com/sagernet/sing/common/json"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
	"github.com/sagernet/sing/service"
)

const notPatched = "core is built against unpatched sing-box: run core-patches/apply.sh (see core-patches/README.md)"

type member struct {
	outbound.Adapter
}

func (member) DialContext(context.Context, string, M.Socksaddr) (net.Conn, error) {
	return nil, net.ErrClosed
}

func (member) ListenPacket(context.Context, M.Socksaddr) (net.PacketConn, error) {
	return nil, net.ErrClosed
}

type members struct {
	adapter.OutboundManager
	byTag map[string]adapter.Outbound
}

func (m members) Outbound(tag string) (adapter.Outbound, bool) {
	detour, loaded := m.byTag[tag]
	return detour, loaded
}

// cacheFile keeps the last run's pick of each group, like the cache file of a previous start.
type cacheFile struct {
	adapter.CacheFile
	selected map[string]string
}

func (c cacheFile) LoadSelected(group string) string { return c.selected[group] }

func (c cacheFile) StoreSelected(group, selected string) error {
	c.selected[group] = selected
	return nil
}

// coldStartPick starts the auto-selector of config with "second" cached as the last run's pick and returns the member
// it selects before any probe: the cached pick or, without it, the first member.
func coldStartPick(t *testing.T, config string) string {
	t.Helper()
	ctx := include.Context(context.Background())
	parsed, err := json.UnmarshalExtendedContext[option.Outbound](ctx, []byte(config))
	if err != nil {
		t.Fatalf("%s: %v", notPatched, err)
	}
	options, isAutoSelector := parsed.Options.(*option.AutoSelectorOutboundOptions)
	if parsed.Type != C.TypeAutoSelector || !isAutoSelector {
		t.Fatalf("expected an %s outbound, got %q", C.TypeAutoSelector, parsed.Type)
	}
	byTag := make(map[string]adapter.Outbound)
	for _, tag := range options.Outbounds {
		byTag[tag] = &member{outbound.NewAdapter(C.TypeDirect, tag, []string{N.NetworkTCP, N.NetworkUDP}, nil)}
	}
	ctx = service.ContextWith[adapter.OutboundManager](ctx, members{byTag: byTag})
	ctx = service.ContextWith[adapter.CacheFile](ctx, cacheFile{selected: map[string]string{parsed.Tag: "second"}})
	selector, err := group.NewAutoSelector(ctx, nil, log.NewNOPFactory().NewLogger("test"), parsed.Tag, *options)
	if err != nil {
		t.Fatal(err)
	}
	// The start stage alone picks the first member; the probe loops only run from the started stage.
	if err := selector.(adapter.Lifecycle).Start(adapter.StartStateStart, nil); err != nil {
		t.Fatal(err)
	}
	picked := selector.(adapter.OutboundGroup).Selected(N.NetworkTCP)
	if picked == nil {
		t.Fatal("the auto-selector picked no member at start")
	}
	return picked.Tag()
}

// core-patches/sing-box/0003: restore_selected false makes a cold start ignore the cache file's last pick.
func TestRestoreSelectedFalseSkipsCachedPick(t *testing.T) {
	pick := coldStartPick(t, `{"type": "auto-selector", "tag": "auto", "outbounds": ["first", "second"], "restore_selected": false}`)
	if pick != "first" {
		t.Fatalf("restore_selected false: want the first member, got the cached pick %q", pick)
	}
}

// Without restore_selected, or with it true, the last run's pick comes back as before the patch.
func TestRestoreSelectedKeepsCachedPickByDefault(t *testing.T) {
	for _, config := range []string{
		`{"type": "auto-selector", "tag": "auto", "outbounds": ["first", "second"]}`,
		`{"type": "auto-selector", "tag": "auto", "outbounds": ["first", "second"], "restore_selected": true}`,
	} {
		if pick := coldStartPick(t, config); pick != "second" {
			t.Fatalf("%s: want the cached pick \"second\", got %q", config, pick)
		}
	}
}
