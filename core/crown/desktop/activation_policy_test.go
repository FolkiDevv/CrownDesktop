package desktop

import (
	"strings"
	"testing"
)

func TestRetiredAutomationNeverActivatesGUI(t *testing.T) {
	for _, name := range []string{"headless", "service", "health", "check", "print-connection", "restart-mode", "no-resume", "no-kill-switch", "log-format", "api-listen", "api-key-file", "api-admin-lan", "api-allow"} {
		for _, prefix := range []string{"-", "--"} {
			for _, tail := range []string{"", "=off", "=sensitive key path"} {
				err := CheckLaunch([]string{"-tray", "--version", prefix + name + tail, "sensitive key path"}, "off")
				if err != ErrAutomationRetired || strings.Contains(err.Error(), "sensitive") {
					t.Fatalf("bad refusal for %s", name)
				}
			}
		}
	}
	for _, v := range []string{"1", "yes", " TRUE ", "unknown"} {
		if CheckLaunch(nil, v) != ErrAutomationRetired {
			t.Fatal("headless silently accepted")
		}
	}
	for _, v := range []string{"", "0", " NO ", " False ", "OFF"} {
		for _, args := range [][]string{nil, {"-tray"}, {"-appdata", "D:/Второй путь"}, {"-debug"}, {"--elevated-helper", "grant"}, {"crown://addsub?url=--headless"}} {
			if err := CheckLaunch(args, v); err != nil {
				t.Errorf("GUI blocked: %v", err)
			}
		}
	}
	if CheckLaunch([]string{"--many"}, "") != ErrMultipleRetired || CheckLaunch([]string{"-dump-configs"}, "") != ErrDumpRetired {
		t.Fatal("retired GUI flags accepted")
	}
}

func TestRetiredRouteNeverReachesPreview(t *testing.T) {
	s := testSimple(t)
	s.services.Preview = func(string) (string, error) { t.Fatal("route reached subscription preview"); return "", nil }
	for _, arg := range []string{"crown://route/abc", "THRONE://route/abc", "throne://remoteroute?url=sensitive", "crown://remoteroute/abc"} {
		if CheckLaunch([]string{arg}, "") != ErrRouteRetired {
			t.Fatal("route command acknowledged")
		}
		s.handle(command{Action: "import", URL: arg})
		if s.pending != "" || s.state.Error != ErrRouteRetired.Error() {
			t.Fatal("route command entered confirmation")
		}
	}
}
