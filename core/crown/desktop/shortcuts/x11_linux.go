//go:build linux && !android && (amd64 || arm64)

package shortcuts

import (
	"context"
	"os"
	"strings"
	"unicode"
	"unsafe"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/unix"
)

// Bind only on opt-in. The coordinator is cross-built with CGO_ENABLED=0.
// Layouts below are the fixed wire headers from xcb/xproto.h. All cookies
// are one unsigned sequence number on both supported Linux ABIs.
type setup struct {
	_              [34]byte
	minKey, maxKey uint8
}
type screens struct {
	root             *uint32
	remaining, index int32
}
type mapping struct {
	kind, width uint8
	sequence    uint16
	words       uint32
	_           [24]byte
}
type keyEvent struct {
	kind, code uint8
	sequence   uint16
	time       uint32
	_          [20]byte
	state      uint16
}

type x11 struct {
	lib                uintptr
	display            string
	slots              []*grab
	connect            func(string, uintptr) uintptr
	disconnect         func(uintptr)
	failed             func(uintptr) int32
	fd                 func(uintptr) int32
	setup              func(uintptr) *setup
	roots              func(*setup) screens
	advance            func(*screens)
	keys               func(uintptr, uint8, uint8) uint32
	modifiers          func(uintptr) uint32
	keyReply, modReply func(uintptr, uint32, uintptr) *mapping
	grab               func(uintptr, uint8, uint32, uint16, uint8, uint8, uint8) uint32
	check              func(uintptr, uint32) *[32]byte
	poll               func(uintptr) *keyEvent
	free               func(unsafe.Pointer)
}

// A private connection per action makes every set of passive grabs atomic
// from our perspective. Disconnect rolls back even a partial registration.
type grab struct {
	conn     uintptr
	action   Action
	code     uint8
	mods     uint16
	released uint32
}

func openX11() (backend, error) {
	display := os.Getenv("DISPLAY")
	if !strings.HasPrefix(display, ":") && !strings.HasPrefix(display, "unix:") {
		return nil, ErrUnsupported
	}
	lib, err := purego.Dlopen("libxcb.so.1", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return nil, ErrUnsupported
	}
	x := &x11{lib: lib, display: display}
	for name, fn := range map[string]any{
		"xcb_connect": &x.connect, "xcb_disconnect": &x.disconnect, "xcb_connection_has_error": &x.failed,
		"xcb_get_file_descriptor": &x.fd, "xcb_get_setup": &x.setup, "xcb_setup_roots_iterator": &x.roots,
		"xcb_screen_next": &x.advance, "xcb_get_keyboard_mapping": &x.keys, "xcb_get_modifier_mapping": &x.modifiers,
		"xcb_get_keyboard_mapping_reply": &x.keyReply, "xcb_get_modifier_mapping_reply": &x.modReply,
		"xcb_grab_key_checked": &x.grab, "xcb_request_check": &x.check, "xcb_poll_for_event": &x.poll, "free": &x.free,
	} {
		sym, err := purego.Dlsym(lib, name)
		if err != nil {
			x.close()
			return nil, ErrUnsupported
		}
		purego.RegisterFunc(fn, sym)
	}
	return x, nil
}

func (x *x11) close() {
	for _, slot := range x.slots {
		x.disconnect(slot.conn)
	}
	purego.Dlclose(x.lib)
}

func (x *x11) register(a Action, c chord) error {
	conn := x.connect(x.display, 0)
	if conn == 0 {
		return ErrUnsupported
	}
	g := &grab{conn: conn, action: a, mods: xModifiers(c.mods)}
	if err := x.bind(g, c); err != nil {
		x.disconnect(conn)
		return err
	}
	x.slots = append(x.slots, g)
	return nil
}

func (x *x11) bind(g *grab, c chord) error {
	conn := g.conn
	if x.failed(conn) != 0 {
		return ErrUnsupported
	}
	info := x.setup(conn)
	if info == nil || info.minKey == 0 || info.maxKey < info.minKey {
		return ErrUnsupported
	}
	count := info.maxKey - info.minKey + 1
	km := x.keyReply(conn, x.keys(conn, info.minKey, count), 0)
	if km == nil {
		return ErrUnsupported
	}
	defer x.free(unsafe.Pointer(km))
	mm := x.modReply(conn, x.modifiers(conn), 0)
	if mm == nil {
		return ErrUnsupported
	}
	defer x.free(unsafe.Pointer(mm))
	if km.width == 0 || km.words != uint32(count)*uint32(km.width) || mm.words != 2*uint32(mm.width) {
		return ErrUnsupported
	}
	keys := unsafe.Slice((*uint32)(unsafe.Add(unsafe.Pointer(km), 32)), km.words)
	mods := unsafe.Slice((*byte)(unsafe.Add(unsafe.Pointer(mm), 32)), mm.words*4)
	g.code = keycode(xSymbol(c), info.minKey, int(km.width), keys)
	// 0 is XCB_GRAB_ANY. Never issue a wildcard request.
	if g.code == 0 {
		return ErrUnsupported
	}
	locks := lockMasks(info.minKey, int(km.width), keys, mods)
	roots := x.roots(info)
	if roots.remaining == 0 {
		return ErrUnsupported
	}
	for ; roots.remaining > 0; x.advance(&roots) {
		for _, lock := range locks {
			const async = 1
			cookie := x.grab(conn, 1, *roots.root, g.mods|lock, g.code, async, async)
			if failure := x.check(conn, cookie); failure != nil {
				defer x.free(unsafe.Pointer(failure))
				if failure[1] == 10 {
					return ErrConflict
				} // XCB_ACCESS
				return ErrUnsupported
			}
			if x.failed(conn) != 0 {
				return ErrUnsupported
			}
		}
	}
	return nil
}

func keycode(symbol uint32, minKey uint8, width int, keys []uint32) uint8 {
	if symbol == 0 {
		return 0
	}
	// Prefer a base level to a shifted symbol on a different physical key.
	for col := 0; col < width; col++ {
		for i := col; i < len(keys); i += width {
			if keys[i] == symbol {
				return minKey + uint8(i/width)
			}
		}
	}
	return 0
}

func lockMasks(minKey uint8, width int, keys []uint32, mods []byte) []uint16 {
	masks := []uint16{0, 2} // Caps Lock
	for i, code := range mods {
		pos := (int(code) - int(minKey)) * width
		if pos < 0 || pos >= len(keys) || keys[pos] != 0xff7f && keys[pos] != 0xff14 {
			continue
		}
		bit := uint16(1) << (i / (len(mods) / 8))
		if bit&(1|2|4|8|64) != 0 || masks[len(masks)-1]&bit != 0 {
			continue
		}
		for _, m := range masks {
			masks = append(masks, m|bit)
		}
	}
	return masks
}

func xModifiers(m int32) uint16 {
	var mask uint16
	if m&shift != 0 {
		mask |= 1
	}
	if m&ctrl != 0 {
		mask |= 4
	}
	if m&alt != 0 {
		mask |= 8
	}
	if m&meta != 0 {
		mask |= 64
	}
	return mask
}

func xSymbol(c chord) uint32 {
	k := c.key
	if c.mods&keypad != 0 {
		if k >= '0' && k <= '9' {
			return uint32(k-'0') + 0xffb0
		}
		if sym := map[int32]uint32{'*': 0xffaa, '+': 0xffab, ',': 0xffac, '-': 0xffad, '.': 0xffae, '/': 0xffaf, '=': 0xffbd}[k]; sym != 0 {
			return sym
		}
	}
	switch {
	case k >= f1 && k < f1+35:
		return 0xffbe + uint32(k-f1)
	case k <= unicode.MaxRune:
		r := unicode.ToLower(k)
		if r <= 0xff {
			return uint32(r)
		}
		// Legacy Cyrillic keysyms, in keysymdef.h order.
		for base, letters := range map[uint32]string{0x6c0: "юабцдефгхийклмнопярстужвьызшэщчъ", 0x6a1: "ђѓёєѕіїјљњћќґўџ"} {
			for i, ch := range []rune(letters) {
				if ch == r {
					return base + uint32(i)
				}
			}
		}
		return 0x01000000 | uint32(r)
	}
	return map[int32]uint32{
		0x01000000: 0xff1b, 0x01000001: 0xff09, 0x01000002: 0xfe20, 0x01000003: 0xff08,
		0x01000004: 0xff0d, 0x01000005: 0xff8d, 0x01000006: 0xff63, 0x01000007: 0xffff,
		0x01000008: 0xff13, 0x01000009: 0xff61, 0x0100000a: 0xff15, 0x0100000b: 0xff0b,
		0x01000010: 0xff50, 0x01000011: 0xff57, 0x01000012: 0xff51, 0x01000013: 0xff52,
		0x01000014: 0xff53, 0x01000015: 0xff54, 0x01000016: 0xff55, 0x01000017: 0xff56,
		0x01000024: 0xffe5, 0x01000025: 0xff7f, 0x01000026: 0xff14, 0x01000055: 0xff67, 0x01000058: 0xff6a,
		0x01000070: 0x1008ff11, 0x01000071: 0x1008ff12, 0x01000072: 0x1008ff13,
		0x01000080: 0x1008ff14, 0x01000081: 0x1008ff15, 0x01000082: 0x1008ff16, 0x01000083: 0x1008ff17,
		0x01000084: 0x1008ff1c, 0x01000085: 0x1008ff31, 0x01000086: 0x1008ff14,
	}[k]
}

func (g *grab) matches(e keyEvent) bool {
	if e.code != g.code {
		return false
	}
	if e.kind == 3 {
		g.released = e.time
	} // auto-repeat sends release and press at the same time
	return e.kind == 2 && e.time != g.released && e.state&(1|4|8|64) == g.mods
}

func (x *x11) next(ctx context.Context) (Action, bool) {
	fds := make([]unix.PollFd, len(x.slots))
	for i, g := range x.slots {
		fds[i] = unix.PollFd{Fd: x.fd(g.conn), Events: unix.POLLIN}
	}
	for ctx.Err() == nil {
		for _, g := range x.slots {
			for ctx.Err() == nil {
				p := x.poll(g.conn)
				if p == nil {
					break
				}
				e := *p
				x.free(unsafe.Pointer(p))
				// Stop when the keymap changes. Do not silently fire on a
				// different key or accept the high bit of XSendEvent copies.
				if e.kind == 34 && e.code != 2 {
					return "", false
				}
				if g.matches(e) {
					return g.action, true
				}
			}
			if x.failed(g.conn) != 0 {
				return "", false
			}
		}
		if _, err := unix.Poll(fds, 150); err != nil && err != unix.EINTR {
			break
		}
	}
	return "", false
}
