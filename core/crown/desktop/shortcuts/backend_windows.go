package shortcuts

import (
	"context"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32           = windows.NewLazySystemDLL("user32.dll")
	registerHotKey   = user32.NewProc("RegisterHotKey")
	unregisterHotKey = user32.NewProc("UnregisterHotKey")
	peekMessage      = user32.NewProc("PeekMessageW")
	waitMessage      = user32.NewProc("MsgWaitForMultipleObjectsEx")
	getLayout        = user32.NewProc("GetKeyboardLayout")
	listLayouts      = user32.NewProc("GetKeyboardLayoutList")
	scanKey          = user32.NewProc("VkKeyScanExW")
)

const (
	wmHotKey    = 0x0312
	modNoRepeat = 0x4000
)

type message struct {
	window    uintptr
	kind      uint32
	id, param uintptr
	time      uint32
	x, y      int32
	private   uint32
}

type windowsBackend []windowsSlot

type windowsSlot struct {
	action Action
	param  uintptr
}

// Supported checks backend availability without registering a key.
func Supported() bool { return true }

func openBackend() (backend, error) {
	// A dedicated thread has no UI or foreign modal loops. Let the runtime
	// retire it when the owner goroutine exits, including any queued messages.
	runtime.LockOSThread()
	return &windowsBackend{}, nil
}

func (b *windowsBackend) register(action Action, c chord) error {
	key := virtualKey(c)
	if key == 0 {
		return ErrUnsupported
	}
	var mods uintptr
	if c.mods&alt != 0 {
		mods |= 1
	}
	if c.mods&ctrl != 0 {
		mods |= 2
	}
	if c.mods&shift != 0 {
		mods |= 4
	}
	if c.mods&meta != 0 {
		mods |= 8
	}
	param := key<<16 | mods
	for _, slot := range *b {
		if slot.param == param {
			return ErrConflict
		}
	}
	id := uintptr(len(*b) + 1)
	ok, _, err := registerHotKey.Call(0, id, mods|modNoRepeat, key)
	if ok == 0 {
		if err == windows.ERROR_HOTKEY_ALREADY_REGISTERED {
			return ErrConflict
		}
		return ErrUnsupported
	}
	*b = append(*b, windowsSlot{action, param})
	return nil
}

func (b *windowsBackend) close() {
	for i := range *b {
		unregisterHotKey.Call(0, uintptr(i+1))
	}
}

func (b *windowsBackend) next(ctx context.Context) (Action, bool) {
	const qsHotKey, inputAvailable, remove = 0x80, 4, 1
	for ctx.Err() == nil {
		// Bound cancellation even if the native queue is full or idle.
		res, _, _ := waitMessage.Call(0, 0, 150, qsHotKey, inputAvailable)
		if uint32(res) == windows.WAIT_FAILED {
			break
		}
		var m message
		ok, _, _ := peekMessage.Call(uintptr(unsafe.Pointer(&m)), 0, wmHotKey, wmHotKey, remove)
		if ok != 0 {
			if a := b.match(m); a != "" {
				return a, true
			}
		}
	}
	return "", false
}

func (b windowsBackend) match(m message) Action {
	if m.window != 0 || m.kind != wmHotKey || m.id == 0 || m.id > uintptr(len(b)) {
		return ""
	}
	slot := b[m.id-1]
	if slot.param != m.param&^modNoRepeat {
		return ""
	}
	return slot.action
}

var virtualKeys = map[int32]uintptr{
	namedKeys["ESC"]: windows.VK_ESCAPE, namedKeys["TAB"]: windows.VK_TAB, namedKeys["BACKTAB"]: windows.VK_TAB,
	namedKeys["BACKSPACE"]: windows.VK_BACK, namedKeys["RETURN"]: windows.VK_RETURN, namedKeys["ENTER"]: windows.VK_RETURN,
	namedKeys["INS"]: windows.VK_INSERT, namedKeys["DEL"]: windows.VK_DELETE, namedKeys["PAUSE"]: windows.VK_PAUSE,
	namedKeys["PRINT"]: windows.VK_SNAPSHOT, namedKeys["PRINTER"]: windows.VK_PRINT, namedKeys["CLEAR"]: windows.VK_CLEAR,
	namedKeys["HOME"]: windows.VK_HOME, namedKeys["END"]: windows.VK_END, namedKeys["LEFT"]: windows.VK_LEFT,
	namedKeys["UP"]: windows.VK_UP, namedKeys["RIGHT"]: windows.VK_RIGHT, namedKeys["DOWN"]: windows.VK_DOWN,
	namedKeys["PGUP"]: windows.VK_PRIOR, namedKeys["PGDOWN"]: windows.VK_NEXT,
	namedKeys["CAPSLOCK"]: windows.VK_CAPITAL, namedKeys["NUMLOCK"]: windows.VK_NUMLOCK, namedKeys["SCROLLLOCK"]: windows.VK_SCROLL,
	' ': windows.VK_SPACE, namedKeys["MENU"]: windows.VK_APPS, namedKeys["HELP"]: windows.VK_HELP,
	namedKeys["SELECT"]: windows.VK_SELECT, namedKeys["EXECUTE"]: windows.VK_EXECUTE, namedKeys["SLEEP"]: windows.VK_SLEEP,
	namedKeys["PLAY"]: windows.VK_PLAY, namedKeys["ZOOM"]: windows.VK_ZOOM, namedKeys["CANCEL"]: windows.VK_CANCEL,
	namedKeys["MEDIA NEXT"]: windows.VK_MEDIA_NEXT_TRACK, namedKeys["MEDIA PREVIOUS"]: windows.VK_MEDIA_PREV_TRACK,
	namedKeys["MEDIA PLAY"]: windows.VK_MEDIA_PLAY_PAUSE, namedKeys["MEDIA PAUSE"]: windows.VK_MEDIA_PLAY_PAUSE,
	namedKeys["TOGGLE MEDIA PLAY/PAUSE"]: windows.VK_MEDIA_PLAY_PAUSE, namedKeys["MEDIA STOP"]: windows.VK_MEDIA_STOP,
	namedKeys["VOLUME DOWN"]: windows.VK_VOLUME_DOWN, namedKeys["VOLUME UP"]: windows.VK_VOLUME_UP, namedKeys["VOLUME MUTE"]: windows.VK_VOLUME_MUTE,
	namedKeys["LAUNCH MAIL"]: windows.VK_LAUNCH_MAIL, namedKeys["LAUNCH MEDIA"]: windows.VK_LAUNCH_MEDIA_SELECT,
	namedKeys["LAUNCH (0)"]: windows.VK_LAUNCH_APP1, namedKeys["LAUNCH (1)"]: windows.VK_LAUNCH_APP2,
	namedKeys["BACK"]: windows.VK_BROWSER_BACK, namedKeys["FORWARD"]: windows.VK_BROWSER_FORWARD,
	namedKeys["REFRESH"]: windows.VK_BROWSER_REFRESH, namedKeys["STOP"]: windows.VK_BROWSER_STOP,
	namedKeys["SEARCH"]: windows.VK_BROWSER_SEARCH, namedKeys["FAVORITES"]: windows.VK_BROWSER_FAVORITES,
	namedKeys["HOME PAGE"]: windows.VK_BROWSER_HOME,
}

func virtualKey(c chord) uintptr {
	k := c.key
	if c.mods&keypad != 0 {
		switch k {
		case '*':
			return windows.VK_MULTIPLY
		case '+':
			return windows.VK_ADD
		case '-':
			return windows.VK_SUBTRACT
		case '/':
			return windows.VK_DIVIDE
		case '.', ',':
			return windows.VK_DECIMAL
		}
		if k >= '0' && k <= '9' {
			return windows.VK_NUMPAD0 + uintptr(k-'0')
		}
	}
	switch {
	case k >= 'A' && k <= 'Z' || k >= '0' && k <= '9':
		return uintptr(k)
	case k >= f1 && k < f1+24:
		return windows.VK_F1 + uintptr(k-f1)
	case virtualKeys[k] != 0:
		return virtualKeys[k]
	case k < ' ' || k > 0xffff:
		return 0
	}

	// Qt records letters uppercase. Use only the virtual key byte and keep
	// the modifiers from the saved chord, even under a different layout.
	current, _, _ := getLayout.Call(0)
	count, _, _ := listLayouts.Call(0, 0)
	layouts := []uintptr{current}
	if count > 0 && count <= 1024 {
		other := make([]uintptr, count)
		n, _, _ := listLayouts.Call(count, uintptr(unsafe.Pointer(&other[0])))
		if n <= count {
			layouts = append(layouts, other[:n]...)
		}
	}
	for _, layout := range layouts {
		v, _, _ := scanKey.Call(uintptr(k), layout)
		if key := v & 0xff; key != 0xff && key != 0 {
			return key
		}
	}
	return 0
}
