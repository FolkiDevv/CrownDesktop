//go:build darwin && !ios && (amd64 || arm64)

package shortcuts

import (
	"context"
	"runtime"
	"sync/atomic"
	"unicode"

	"github.com/ebitengine/purego"
)

// RunMain must be called from main after runtime.LockOSThread in the
// executable's init. Only Start loads Carbon or requests any shortcuts.
func RunMain(run func()) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	m := &mainLoop{calls: make(chan func()), done: make(chan struct{})}
	sym, err := purego.Dlsym(purego.RTLD_DEFAULT, "pthread_main_np")
	if err != nil {
		run()
		return
	}
	var isMain func() int32
	purego.RegisterFunc(&isMain, sym)
	if isMain() == 0 || !current.CompareAndSwap(nil, m) {
		run()
		return
	}
	defer current.Store(nil)
	defer close(m.done)
	finished := make(chan struct{})
	go func() { defer close(finished); run() }()
	for {
		select {
		case f := <-m.calls:
			f()
		case <-finished:
			if m.active != nil {
				m.active.release()
			}
			return
		}
	}
}

var current atomic.Pointer[mainLoop]

type mainLoop struct {
	calls  chan func()
	done   chan struct{}
	active *carbon
	lastID uint32
}

func (m *mainLoop) call(f func()) bool {
	completed := make(chan struct{})
	select {
	case <-m.done:
		return false
	case m.calls <- func() { f(); close(completed) }:
		<-completed
		return true
	}
}

type hotKeyID struct{ Signature, ID uint32 }
type carbon struct {
	main                *mainLoop
	lib                 uintptr
	target              func() uintptr
	add                 func(uint32, uint32, hotKeyID, uintptr, uint32, *uintptr) int32
	remove              func(uintptr) int32
	receive             func(uint32, *[4]uint32, float64, uint8, *uintptr) int32
	eventKind           func(uintptr) uint32
	parameter           func(uintptr, uint32, uint32, uintptr, uintptr, uintptr, *hotKeyID) int32
	releaseEvent        func(uintptr)
	layout, asciiLayout func() uintptr
	property            func(uintptr, uintptr) uintptr
	data                func(uintptr) uintptr
	cfRelease           func(uintptr)
	keyboardType        func() uint8
	translate           func(uintptr, uint16, uint16, uint32, uint32, uint32, *uint32, uintptr, *uintptr, *uint16) int32
	layoutProperty      uintptr
	refs                map[hotKeyID]uintptr
	actions             map[hotKeyID]Action
}

// Supported checks backend availability without registering a key.
func Supported() bool { return current.Load() != nil }

func openBackend() (backend, error) {
	m := current.Load()
	if m == nil {
		return nil, ErrUnsupported
	}
	var b *carbon
	m.call(func() {
		if m.active == nil {
			b = loadCarbon(m)
			m.active = b
		}
	})
	if b == nil {
		return nil, ErrUnsupported
	}
	return b, nil
}

func loadCarbon(m *mainLoop) *carbon {
	lib, err := purego.Dlopen("/System/Library/Frameworks/Carbon.framework/Carbon", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return nil
	}
	b := &carbon{main: m, lib: lib, refs: make(map[hotKeyID]uintptr), actions: make(map[hotKeyID]Action)}
	var lookup func(uintptr, string) *uintptr
	for name, fn := range map[string]any{
		"GetApplicationEventTarget": &b.target, "RegisterEventHotKey": &b.add, "UnregisterEventHotKey": &b.remove,
		"ReceiveNextEvent": &b.receive, "GetEventKind": &b.eventKind, "GetEventParameter": &b.parameter, "ReleaseEvent": &b.releaseEvent,
		"TISCopyCurrentKeyboardLayoutInputSource": &b.layout, "TISCopyCurrentASCIICapableKeyboardLayoutInputSource": &b.asciiLayout,
		"TISGetInputSourceProperty": &b.property, "CFDataGetBytePtr": &b.data, "CFRelease": &b.cfRelease,
		"LMGetKbdType": &b.keyboardType, "UCKeyTranslate": &b.translate, "dlsym": &lookup,
	} {
		handle := lib
		if name == "dlsym" {
			handle = purego.RTLD_DEFAULT
		}
		sym, err := purego.Dlsym(handle, name)
		if err != nil {
			purego.Dlclose(lib)
			return nil
		}
		purego.RegisterFunc(fn, sym)
	}
	property := lookup(lib, "kTISPropertyUnicodeKeyLayoutData")
	if property == nil || *property == 0 {
		purego.Dlclose(lib)
		return nil
	}
	b.layoutProperty = *property
	return b
}

func (b *carbon) close() { b.main.call(b.release) }

func (b *carbon) release() {
	for _, ref := range b.refs {
		b.remove(ref)
	}
	purego.Dlclose(b.lib)
	b.main.active = nil
}

func (b *carbon) register(a Action, c chord) error {
	err := ErrUnsupported
	b.main.call(func() {
		code, shifted, ok := b.keyCode(c)
		if !ok {
			return
		}
		// Qt swaps Control (Command) and Meta (Control) on macOS.
		var mods uint32
		if c.mods&ctrl != 0 {
			mods |= 1 << 8
		}
		if c.mods&shift != 0 || shifted {
			mods |= 1 << 9
		}
		if c.mods&alt != 0 {
			mods |= 1 << 11
		}
		if c.mods&meta != 0 {
			mods |= 1 << 12
		}
		b.main.lastID++
		id := hotKeyID{0x4352574e, b.main.lastID} // CRWN, unique across session replacements
		var ref uintptr
		switch b.add(code, mods, id, b.target(), 0, &ref) {
		case -9878:
			err = ErrConflict
		case 0:
			b.refs[id], b.actions[id] = ref, a
			err = nil
		}
	})
	return err
}

func (b *carbon) next(ctx context.Context) (Action, bool) {
	// Drain hotkey releases too. Never request ordinary keyboard events.
	const keyboard, pressed, released = 0x6b657962, 5, 6
	filter := [4]uint32{keyboard, pressed, keyboard, released}
	for ctx.Err() == nil {
		var a Action
		var status int32
		if !b.main.call(func() {
			var event uintptr
			status = b.receive(2, &filter, 0.15, 1, &event)
			if status != 0 {
				return
			}
			defer b.releaseEvent(event)
			if b.eventKind(event) != pressed {
				return
			}
			var id hotKeyID
			// Direct object ('----') of type EventHotKeyID ('hkid').
			if b.parameter(event, 0x2d2d2d2d, 0x686b6964, 0, 8, 0, &id) == 0 {
				a = b.actions[id]
			}
		}) || status != 0 && status != -9875 {
			break
		} // eventLoopTimedOutErr
		if a != "" {
			return a, true
		}
	}
	return "", false
}

func (b *carbon) keyCode(c chord) (uint32, bool, bool) {
	k := c.key
	if c.mods&keypad != 0 {
		if code, ok := map[int32]uint32{
			'0': 82, '1': 83, '2': 84, '3': 85, '4': 86, '5': 87, '6': 88, '7': 89, '8': 91, '9': 92,
			'.': 65, ',': 65, '*': 67, '+': 69, '-': 78, '/': 75, '=': 81,
		}[k]; ok {
			return code, false, true
		}
	}
	if k >= f1 && k < f1+20 {
		return [...]uint32{122, 120, 99, 118, 96, 97, 98, 100, 101, 109, 103, 111, 105, 107, 113, 106, 64, 79, 80, 90}[k-f1], false, true
	}
	if code, ok := map[int32]uint32{
		' ': 49, 0x01000000: 53, 0x01000001: 48, 0x01000002: 48, 0x01000003: 51, 0x01000004: 36, 0x01000005: 76,
		0x01000007: 117, 0x0100000b: 71, 0x01000010: 115, 0x01000011: 119, 0x01000012: 123, 0x01000013: 126,
		0x01000014: 124, 0x01000015: 125, 0x01000016: 116, 0x01000017: 121, 0x01000024: 57, 0x01000058: 114,
		0x01000070: 73, 0x01000071: 74, 0x01000072: 72,
	}[k]; ok {
		return code, false, true
	}
	if k <= 0xffff {
		for _, get := range []func() uintptr{b.layout, b.asciiLayout} {
			if source := get(); source != 0 {
				code, shifted, ok := b.character(source, k)
				b.cfRelease(source)
				if ok {
					return code, shifted, true
				}
			}
		}
	}
	return 0, false, false
}

func (b *carbon) character(source uintptr, key int32) (uint32, bool, bool) {
	data := b.property(source, b.layoutProperty)
	if data == 0 {
		return 0, false, false
	}
	layout := b.data(data)
	if layout == 0 {
		return 0, false, false
	}
	kind := uint32(b.keyboardType())
	for _, state := range []uint32{0, 2} {
		// Prefer main keys. Shift can be implicit in a Qt character like '!'.
		for code := uint16(0); code < 64; code++ {
			var dead uint32
			var n uintptr // UniCharCount is unsigned long on 64-bit Carbon.
			var text [4]uint16
			if b.translate(layout, code, 3, state, kind, 1, &dead, 4, &n, &text[0]) == 0 && n == 1 && unicode.ToUpper(rune(text[0])) == key {
				return uint32(code), state != 0, true
			}
		}
	}
	return 0, false, false
}
