//go:build linux && !android && (amd64 || arm64)

package shortcuts

import (
	"context"
	"slices"
	"testing"
	"unsafe"

	"github.com/godbus/dbus/v5"
)

func TestXKeymapAndLocks(t *testing.T) {
	keys := []uint32{'1', '!', '!', 0, 0xff7f, 0, 0xff14, 0}
	if keycode('!', 8, 2, keys) != 9 || keycode(0, 8, 2, keys) != 0 || keycode('a', 8, 2, keys) != 0 {
		t.Fatal("wrong key level or wildcard")
	}
	if got := lockMasks(8, 2, keys, []byte{0, 0, 0, 0, 10, 11, 0, 0}); !slices.Equal(got, []uint16{0, 2, 16, 18, 32, 34, 48, 50}) {
		t.Fatal(got)
	}
	for raw, want := range map[string]uint32{"Ctrl+Я": 0x6d1, "Alt+Num++": 0xffab, "F35": 0xffe0, "Meta+Left": 0xff51, "Ctrl+W": 'w'} {
		c, ok := parseChord(raw)
		if !ok || xSymbol(c) != want {
			t.Errorf("%s: %x", raw, xSymbol(c))
		}
	}
}

func TestXEvents(t *testing.T) {
	g := grab{mods: xModifiers(ctrl | alt), code: 23}
	for _, e := range []keyEvent{
		{kind: 0x82, code: 23, state: 12, time: 1}, {kind: 2, code: 23, state: 0, time: 1},
		{kind: 2, code: 24, state: 12, time: 1}, {kind: 3, code: 23, state: 12, time: 2}, {kind: 2, code: 23, state: 12, time: 2},
	} {
		if g.matches(e) {
			t.Fatalf("accepted %#v", e)
		}
	}
	if !g.matches(keyEvent{kind: 2, code: 23, state: 14, time: 3}) {
		t.Fatal("Caps Lock hid the hotkey")
	}
}

func TestXCBLayout(t *testing.T) {
	// Resolve the optional library, but use only an in-memory setup. No
	// display connection or real key registration, even on a live desktop.
	t.Setenv("DISPLAY", ":0")
	b, err := openX11()
	if err != nil {
		t.Skip("libxcb unavailable")
	}
	defer b.close()
	x := b.(*x11)
	var data [128]byte
	data[28] = 1  // roots_len
	data[40] = 19 // root
	it := x.roots((*setup)(unsafe.Pointer(&data[0])))
	if it.remaining != 1 || it.root == nil || *it.root != 19 {
		t.Fatal("incorrect xcb_screen_iterator_t")
	}
	x.advance(&it)
	if it.remaining != 0 {
		t.Fatal("incorrect xcb_screen_next")
	}
}

func TestKDESignalFilter(t *testing.T) {
	k := kdeBackend{owner: ":1.3", signals: make(chan *dbus.Signal, 4)}
	for _, s := range []*dbus.Signal{
		{Sender: ":1.4", Path: kdePath, Name: kdeInterface + ".globalShortcutPressed", Body: []any{kdeComponent, "toggle-connection"}},
		{Sender: k.owner, Path: kdePath, Name: kdeInterface + ".globalShortcutPressed", Body: []any{"other", "toggle-connection"}},
		{Sender: k.owner, Path: kdePath, Name: kdeInterface + ".globalShortcutPressed", Body: []any{kdeComponent, "show-main-window", int64(100)}},
		{Sender: "org.freedesktop.DBus", Name: "org.freedesktop.DBus.NameOwnerChanged", Body: []any{kdeService, k.owner, ""}},
	} {
		k.signals <- s
	}
	close(k.signals)
	if a, ok := k.next(context.Background()); !ok || a != ShowMainWindow {
		t.Fatal(a, ok)
	}
	if _, ok := k.next(context.Background()); ok {
		t.Fatal("service lost")
	}
	if sig := dbus.SignatureOf([]kdeKey{{[]int32{ctrl | 'W', 0, 0, 0}}}).String(); sig != "a(ai)" {
		t.Fatal(sig)
	}
}
