package crash

import (
	"encoding/json"
	"regexp"
	"testing"
	"time"
	"unicode/utf8"
)

// The rules of CrashEvent and ExitCommon in crown-telemetry contract/openapi.yaml 1.5.0 for the fields this package
// writes.
var (
	contractProperties = map[string]bool{
		"exit_process": true, "exit_t": true, "vc": true, "core": true, "uptime_s": true, "abi": true, "kind": true,
		"vpn_state": true, "exception": true, "thread": true, "frames": true, "causes": true, "panic": true,
		"fault_rel_pc": true, "build_id": true, "signal": true, "win_exception": true, "code": true, "fault": true,
		"abort": true, "anr_type": true, "main_state": true, "blocked_by": true,
	}
	contractRelPC        = regexp.MustCompile(`^0x[0-9a-f]+$`)
	contractBuildID      = regexp.MustCompile(`^([0-9a-f]{16,64}|[A-Za-z0-9_=-]{1,64}(/[A-Za-z0-9_=-]{1,64}){1,3})$`)
	contractWinException = regexp.MustCompile(`^0x[0-9A-F]{8}$`)
)

func checkContract(t *testing.T, f Fields) {
	t.Helper()
	body, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(body, &object); err != nil {
		t.Fatal(err)
	}
	for key := range object {
		if !contractProperties[key] {
			t.Fatalf("%s is not a field of CrashEvent: %s", key, body)
		}
	}
	for _, required := range []string{"exit_process", "exit_t", "vc", "core", "abi", "kind"} {
		if _, ok := object[required]; !ok {
			t.Fatalf("no %s: %s", required, body)
		}
	}
	bad := func(field string) { t.Fatalf("%s breaks the contract: %s", field, body) }
	if f.ExitProcess != ProcessCore && f.ExitProcess != ProcessUI {
		bad("exit_process")
	}
	if f.Kind != KindGoPanic && f.Kind != KindGoFatal && f.Kind != KindNative {
		bad("kind")
	}
	if utf8.RuneCountInString(f.Core) > 64 || utf8.RuneCountInString(f.ABI) > 32 || utf8.RuneCountInString(f.Panic) > 300 ||
		utf8.RuneCountInString(f.Signal) > 16 || utf8.RuneCountInString(f.Abort) > 200 {
		bad("a length")
	}
	if f.FaultRelPC != "" && !contractRelPC.MatchString(f.FaultRelPC) {
		bad("fault_rel_pc")
	}
	if f.BuildID != "" && !contractBuildID.MatchString(f.BuildID) {
		bad("build_id")
	}
	if f.WinException != "" && !contractWinException.MatchString(f.WinException) {
		bad("win_exception")
	}
	if len(f.Frames) > 30 {
		bad("frames")
	}
	for _, frame := range f.Frames {
		if frame.Module == "" || utf8.RuneCountInString(frame.Module) > 200 || !contractRelPC.MatchString(frame.RelPC) ||
			utf8.RuneCountInString(frame.Function) > 300 || (frame.BuildID != "" && !frameBuildIDRe.MatchString(frame.BuildID)) ||
			(frame.Function != "") != (frame.Offset != nil) {
			bad("frames")
		}
	}
}

func TestTheCoreCrashesKeepTheContract(t *testing.T) {
	useImage(t, generatorImage)
	for _, name := range []string{"windows_nil.stderr", "windows_value.stderr", "windows_fatal.stderr"} {
		c, ok := FromCoreStderr(readTestdata(t, name), 2, time.Minute)
		if !ok {
			t.Fatal(name)
		}
		c.Fields.VC, c.Fields.Core = 10000003, "1.0.0-pre.3"
		checkContract(t, c.Fields)
	}
}
