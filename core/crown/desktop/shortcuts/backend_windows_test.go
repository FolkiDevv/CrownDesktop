package shortcuts

import (
	"testing"

	"golang.org/x/sys/windows"
)

func TestWindowsKeys(t *testing.T) {
	for raw, want := range map[string]uintptr{
		"Ctrl+A": 'A', "Meta+1": '1', "Alt+Num+1": windows.VK_NUMPAD1, "Alt+Num++": windows.VK_ADD,
		"Ctrl+PgUp": windows.VK_PRIOR, "Ctrl+Enter": windows.VK_RETURN, "F24": windows.VK_F24, "F25": 0,
		"Volume Up": windows.VK_VOLUME_UP,
	} {
		c, ok := parseChord(raw)
		if !ok || virtualKey(c) != want {
			t.Errorf("wrong virtual key for %s", raw)
		}
	}
}

func TestWindowsFiltersMessages(t *testing.T) {
	const param = 'A'<<16 | 2
	b := windowsBackend{{ShowMainWindow, param}}
	m := message{kind: wmHotKey, id: 1, param: param}
	if b.match(m) != ShowMainWindow {
		t.Fatal("activation dropped")
	}
	for _, other := range []message{
		{kind: wmHotKey, id: 0, param: param}, {kind: wmHotKey, id: 2, param: param},
		{kind: wmHotKey, id: 1, param: param + 1}, {kind: wmHotKey, id: 1, param: param, window: 1},
		{kind: 0x100, id: 1, param: param},
	} {
		if b.match(other) != "" {
			t.Errorf("accepted %#v", other)
		}
	}
}
