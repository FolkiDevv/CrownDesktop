// Package shortcuts owns the two opt-in global keyboard shortcuts of the Go
// coordinator. Reading settings never registers keys or changes the Qt data.
package shortcuts

import (
	"errors"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type Action string

const (
	ShowMainWindow   Action = "show-main-window"
	ToggleConnection Action = "toggle-connection"
)

var (
	ErrInvalid     = errors.New("invalid or unsafe global shortcut")
	ErrConflict    = errors.New("global shortcut already taken")
	ErrUnsupported = errors.New("global shortcut unavailable")
)

// Qt::KeyboardModifier and Qt::Key values from qnamespace.h. KDE accepts
// QKeyCombination::toCombined() directly. Keep keypad distinct from NumLock.
const (
	shift  = 0x02000000
	ctrl   = 0x04000000
	alt    = 0x08000000
	meta   = 0x10000000
	keypad = 0x20000000
	f1     = 0x01000030
)

var namedKeys = map[string]int32{
	"SPACE": ' ', "ESC": 0x01000000, "TAB": 0x01000001, "BACKTAB": 0x01000002,
	"BACKSPACE": 0x01000003, "RETURN": 0x01000004, "ENTER": 0x01000005,
	"INS": 0x01000006, "DEL": 0x01000007, "PAUSE": 0x01000008, "PRINT": 0x01000009,
	"SYSREQ": 0x0100000a, "CLEAR": 0x0100000b, "HOME": 0x01000010, "END": 0x01000011,
	"LEFT": 0x01000012, "UP": 0x01000013, "RIGHT": 0x01000014, "DOWN": 0x01000015,
	"PGUP": 0x01000016, "PGDOWN": 0x01000017, "CAPSLOCK": 0x01000024,
	"NUMLOCK": 0x01000025, "SCROLLLOCK": 0x01000026, "MENU": 0x01000055, "HELP": 0x01000058,
	"BACK": 0x01000061, "FORWARD": 0x01000062, "STOP": 0x01000063, "REFRESH": 0x01000064,
	"VOLUME DOWN": 0x01000070, "VOLUME MUTE": 0x01000071, "VOLUME UP": 0x01000072,
	"MEDIA PLAY": 0x01000080, "MEDIA STOP": 0x01000081, "MEDIA PREVIOUS": 0x01000082,
	"MEDIA NEXT": 0x01000083, "MEDIA RECORD": 0x01000084, "MEDIA PAUSE": 0x01000085,
	"TOGGLE MEDIA PLAY/PAUSE": 0x01000086,
	"HOME PAGE":               0x01000090, "FAVORITES": 0x01000091, "SEARCH": 0x01000092,
	"LAUNCH MAIL": 0x010000a0, "LAUNCH MEDIA": 0x010000a1,
	"LAUNCH (0)": 0x010000a2, "LAUNCH (1)": 0x010000a3,
	"SELECT": 0x01010000, "CANCEL": 0x01020001, "PRINTER": 0x01020002,
	"EXECUTE": 0x01020003, "SLEEP": 0x01020004, "PLAY": 0x01020005, "ZOOM": 0x01020006,
}

type chord struct {
	mods, key int32
}

func parseKey(s string) int32 {
	if n := namedKeys[s]; n != 0 {
		return n
	}
	if strings.HasPrefix(s, "F") && len(s) > 1 {
		if n, err := strconv.Atoi(s[1:]); err == nil && n >= 1 && n <= 35 && strconv.Itoa(n) == s[1:] {
			return f1 + int32(n-1)
		}
	}
	if r, n := utf8.DecodeRuneInString(s); r != utf8.RuneError && n == len(s) && unicode.IsPrint(r) {
		return r
	}
	return 0
}

// Match DialogIntegration's single PortableText chord and typing guard.
// '+' and ',' are themselves valid keys. Never truncate a multi-chord input.
func parseChord(raw string) (chord, bool) {
	if len(raw) > 96 || !utf8.ValidString(raw) {
		return chord{}, false
	}
	s := strings.ToUpper(raw)
	var mods int32
	for s != "+" {
		part, tail, found := strings.Cut(s, "+")
		if !found {
			break
		}
		var bit int32
		switch part {
		case "SHIFT":
			bit = shift
		case "CTRL":
			bit = ctrl
		case "ALT":
			bit = alt
		case "META":
			bit = meta
		case "NUM":
			bit = keypad
		default:
			return chord{}, false
		}
		if mods&bit != 0 {
			return chord{}, false
		}
		mods |= bit
		s = tail
	}
	key := parseKey(s)
	if key == 0 || key < f1 && mods&(ctrl|alt|meta) == 0 {
		return chord{}, false
	}
	return chord{mods, key}, true
}

type Binding struct {
	Action   Action
	Sequence string
	chord    chord
}

// Parse validates only the two global settings, in Qt registration order.
// Empty or missing entries are disabled. The local menu JSON ("shortcuts")
// and the five retired global settings stay in the caller's store verbatim.
func Parse(settings map[string]string) ([]Binding, map[Action]error) {
	var bindings []Binding
	failures := make(map[Action]error)
	for _, pref := range []struct {
		action Action
		key    string
	}{
		{ShowMainWindow, "hk_mw"}, {ToggleConnection, "hk_startstop"},
	} {
		a, raw := pref.action, settings[pref.key]
		if raw == "" {
			continue
		}
		c, ok := parseChord(raw)
		switch {
		case !ok:
			failures[a] = ErrInvalid
		case len(bindings) > 0 && bindings[0].chord == c:
			failures[a] = ErrConflict
		default:
			bindings = append(bindings, Binding{a, raw, c})
		}
	}
	if len(failures) == 0 {
		return bindings, nil
	}
	return bindings, failures
}
