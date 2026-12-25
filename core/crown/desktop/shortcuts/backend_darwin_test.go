//go:build darwin && !ios && (amd64 || arm64)

package shortcuts

import (
	"context"
	"testing"
)

func TestCarbonDispatch(t *testing.T) {
	// All function pointers are fake. Do not initialize Carbon in tests.
	m := &mainLoop{calls: make(chan func()), done: make(chan struct{})}
	go func() {
		for f := range m.calls {
			f()
		}
		close(m.done)
	}()
	defer func() { close(m.calls); <-m.done }()
	b := &carbon{main: m, refs: make(map[hotKeyID]uintptr), actions: make(map[hotKeyID]Action)}
	b.target = func() uintptr { return 7 }
	var key hotKeyID
	b.add = func(code, mods uint32, id hotKeyID, target uintptr, _ uint32, out *uintptr) int32 {
		if code != 122 || mods != 1<<8|1<<11 || target != 7 {
			t.Error("wrong Carbon mapping")
		}
		if key.ID != 0 {
			return -9878
		}
		key = id
		*out = 8
		return 0
	}
	c := chord{ctrl | alt, f1}
	if b.register(ShowMainWindow, c) != nil || b.register(ToggleConnection, c) != ErrConflict {
		t.Fatal("registration")
	}
	var called, freed uintptr
	b.receive = func(n uint32, types *[4]uint32, _ float64, _ uint8, e *uintptr) int32 {
		if n != 2 || *types != [4]uint32{0x6b657962, 5, 0x6b657962, 6} {
			t.Error("unexpected event filter")
		}
		called++
		*e = called
		if called == 1 {
			return -9875
		}
		if called > 4 {
			return -1
		}
		return 0
	}
	b.releaseEvent = func(uintptr) { freed++ }
	b.eventKind = func(e uintptr) uint32 {
		if e == 2 {
			return 6
		}
		return 5
	}
	b.parameter = func(e uintptr, _ uint32, _ uint32, _ uintptr, _ uintptr, _ uintptr, id *hotKeyID) int32 {
		*id = key
		if e == 3 {
			id.Signature = 0
		}
		return 0
	}
	if a, ok := b.next(context.Background()); !ok || a != ShowMainWindow || called != 4 || freed != 3 {
		t.Fatal(a, ok, called, freed)
	}
}

func TestCarbonLayout(t *testing.T) {
	b := &carbon{}
	b.property = func(uintptr, uintptr) uintptr { return 1 }
	b.data = func(uintptr) uintptr { return 2 }
	b.keyboardType = func() uint8 { return 3 }
	b.translate = func(_ uintptr, code, _ uint16, mods, _, _ uint32, _ *uint32, _ uintptr, n *uintptr, text *uint16) int32 {
		if code == 18 && mods == 2 {
			*n = 1
			*text = '!'
		}
		return 0
	}
	if code, shifted, ok := b.character(1, '!'); !ok || !shifted || code != 18 {
		t.Fatal(code, shifted, ok)
	}
}
