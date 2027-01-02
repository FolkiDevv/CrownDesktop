package crash

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

const coordinatorRecord = `{"v":1,"id":"3f2a1b4c-5d6e-4f70-8a9b-0c1d2e3f4a5b","t":1796212790000,"uptime_s":12,"vn":"1.0.0-pre.3"`

func TestCoordinatorPanicEvent(t *testing.T) {
	record := coordinatorRecord + `,"coordinator_panic":true,"panic":"CANARY","trace":"/home/synthetic","process":"core","exit_process":"core","kind":"native"}`
	got, err := FromNativeRecord([]byte(record))
	if err != nil {
		t.Fatal(err)
	}
	if got.Process != ProcessUI || got.Version != "1.0.0-pre.3" || !got.Happened.Equal(time.UnixMilli(1796212790000)) || !idRe.MatchString(got.ID) {
		t.Fatal("wrong coordinator identity")
	}
	want := Fields{ExitProcess: ProcessUI, ExitT: 1796212790000, UptimeS: 12, ABI: runtime.GOARCH, Kind: KindGoPanic}
	if !reflect.DeepEqual(got.Fields, want) {
		t.Fatal("unexpected coordinator fields")
	}
	got.Fields.VC, got.Fields.Core = 10000003, got.Version
	checkContract(t, got.Fields)
	raw, err := json.Marshal(got.Fields)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"CANARY", "/home", "coordinator_panic", `"panic":`, `"trace":`, `"frames":`} {
		if strings.Contains(string(raw), key) {
			t.Fatal("coordinator data reached event")
		}
	}
	replay, err := FromNativeRecord([]byte(coordinatorRecord + `,"coordinator_panic":true}`))
	if err != nil || replay.ID != got.ID {
		t.Fatal("unstable coordinator identity")
	}
}

func TestCoordinatorPanicRejectsNativeEvidence(t *testing.T) {
	for _, extra := range []string{
		`"frames":[{"module":"Crown.exe","rel_pc":"0x1"}]`, `"frames":[]`, `"signal":11`, `"win_exception":"0xC0000005"`, `"abort":true`, `"abort":false`,
	} {
		record := coordinatorRecord + `,"coordinator_panic":true,` + extra + "}"
		if _, err := FromNativeRecord([]byte(record)); !errors.Is(err, ErrBadRecord) {
			t.Errorf("accepted mixed evidence %s", extra)
		}
	}
	if _, err := FromNativeRecord([]byte(coordinatorRecord + `,"coordinator_panic":"true"}`)); !errors.Is(err, ErrBadRecord) {
		t.Fatal("accepted non-boolean marker")
	}
}

func TestCoordinatorPanicLegacy(t *testing.T) {
	const suffix = `,"signal":11,"abort":true,"frames":[{"module":"Crown.exe","rel_pc":"0x1"}]}`
	old, err := FromNativeRecord([]byte(coordinatorRecord + suffix))
	if err != nil || old.Process != ProcessUI || old.Fields.Kind != KindNative || old.Fields.Signal != "SIGSEGV" || old.Fields.Abort != "abort" || len(old.Fields.Frames) != 1 {
		t.Fatal("legacy event changed")
	}
	explicit, err := FromNativeRecord([]byte(coordinatorRecord + `,"coordinator_panic":false` + suffix))
	if err != nil || !reflect.DeepEqual(old, explicit) {
		t.Fatal("disabled marker changed legacy event")
	}
	marked, err := FromNativeRecord([]byte(coordinatorRecord + `,"coordinator_panic":true}`))
	if err != nil || marked.ID != old.ID {
		t.Fatal("marker changed the existing deduplication key")
	}
}

// testdata/native_record.windows.json is the record the client writes for the contract's fixture
// events/crash.native.windows.json (contract 1.5.0), with a field the format does not know.
func TestANativeRecordIsANativeCrashOfTheContract(t *testing.T) {
	record, err := os.ReadFile("testdata/native_record.windows.json")
	if err != nil {
		t.Fatal(err)
	}
	c, err := FromNativeRecord(record)
	if err != nil {
		t.Fatal(err)
	}
	if c.Process != ProcessUI || c.Version != "1.0.0-pre.3" || !c.Happened.Equal(time.UnixMilli(1796212790000)) || !idRe.MatchString(c.ID) {
		t.Fatalf("%+v", c)
	}
	c.Fields.VC, c.Fields.Core = 10000003, "1.0.0-pre.3" // the caller's
	got, err := json.Marshal(c.Fields)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(got, &fields); err != nil {
		t.Fatal(err)
	}
	// The fixture's own fields; module names have no path in the record.
	var want map[string]any
	if err := json.Unmarshal([]byte(`{
	  "exit_process": "ui",
	  "exit_t": 1796212790000,
	  "vc": 10000003,
	  "core": "1.0.0-pre.3",
	  "uptime_s": 3600,
	  "abi": "`+runtime.GOARCH+`",
	  "kind": "native",
	  "win_exception": "0xC0000005",
	  "frames": [
	    {"module": "ntdll.dll", "rel_pc": "0x9f2a4"},
	    {"module": "Qt6Core.dll", "rel_pc": "0x1a2b3c"},
	    {"module": "Crown.exe", "rel_pc": "0x4d5e6f", "build_id": "0c0871ff8f8d4745be11eb19fd931f421"}
	  ]
	}`), &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(fields, want) {
		t.Fatalf("%s", got)
	}
	checkContract(t, c.Fields)
}

func TestAPosixRecordHasItsSignalAndAbort(t *testing.T) {
	c, err := FromNativeRecord([]byte(`{"v":1,"id":"3f2a1b4c-5d6e-4f70-8a9b-0c1d2e3f4a5b","t":1796212790000,"uptime_s":12,
		"vn":"1.0.0-pre.3","signal":6,"abort":true,"frames":[{"module":"libQt6Core.so.6","rel_pc":"0x00ABC"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	f := c.Fields
	if f.Signal != "SIGABRT" || f.Abort != "abort" || f.WinException != "" || f.Frames[0].RelPC != "0xabc" || f.Frames[0].Function != "" {
		t.Fatalf("%+v", f)
	}
	checkContract(t, f)
	if SignalName(11) != "SIGSEGV" || SignalName(63) != "SIG63" {
		t.Fatal(SignalName(11), SignalName(63))
	}
	if c, _ := FromNativeRecord([]byte(`{"v":1,"id":"3f2a1b4c-5d6e-4f70-8a9b-0c1d2e3f4a5b","t":1,"vn":"x","abort":false}`)); c.Fields.Abort != "" {
		t.Fatalf("abort false: %+v", c.Fields)
	}
}

func TestABrokenOrTooBigRecordIsRejected(t *testing.T) {
	const good = `{"v":1,"id":"3f2a1b4c-5d6e-4f70-8a9b-0c1d2e3f4a5b","t":1796212790000,"vn":"1.0.0-pre.3"}`
	if _, err := FromNativeRecord([]byte(good)); err != nil {
		t.Fatal(err)
	}
	frames := func(n int, frame string) string {
		return strings.Replace(good, `"vn"`, `"frames":[`+strings.TrimSuffix(strings.Repeat(frame+",", n), ",")+`],"vn"`, 1)
	}
	for _, record := range []string{
		``,
		`not json`,
		`[1]`,
		`null`,
		good + `{}`,
		strings.Replace(good, `"v":1`, `"v":2`, 1),
		strings.Replace(good, `"v":1,`, ``, 1),
		strings.Replace(good, `"v":1`, `"v":"1"`, 1),
		strings.Replace(good, `3f2a1b4c-5d6e-4f70-8a9b-0c1d2e3f4a5b`, `not-a-uuid`, 1),
		strings.Replace(good, `1796212790000`, `0`, 1),
		strings.Replace(good, `1796212790000`, `"1796212790000"`, 1),
		strings.Replace(good, `"1.0.0-pre.3"`, `""`, 1),
		strings.Replace(good, `"1.0.0-pre.3"`, `"`+strings.Repeat("1", 65)+`"`, 1),
		strings.Replace(good, `"vn"`, `"uptime_s":-1,"vn"`, 1),
		strings.Replace(good, `"vn"`, `"win_exception":"C0000005x","vn"`, 1),
		strings.Replace(good, `"vn"`, `"win_exception":"Access violation","vn"`, 1),
		strings.Replace(good, `"vn"`, `"signal":0,"vn"`, 1),
		strings.Replace(good, `"vn"`, `"signal":"SIGSEGV","vn"`, 1),
		strings.Replace(good, `"vn"`, `"abort":"qFatal: secret","vn"`, 1),
		frames(MaxFrames+1, `{"module":"Crown.exe","rel_pc":"0x1"}`),
		frames(1, `{"module":"Crown.exe","rel_pc":"4d5e6f"}`),
		frames(1, `{"module":"Crown.exe","rel_pc":"0x"}`),
		frames(1, `{"module":"Crown.exe"}`),
		frames(1, `{"module":"Crown.exe","rel_pc":"0x1","build_id":"alice"}`),
		frames(1, `"Crown.exe+0x1"`),
	} {
		if c, err := FromNativeRecord([]byte(record)); !errors.Is(err, ErrBadRecord) {
			t.Fatalf("%s: %+v, %v", record, c, err)
		}
	}
	// 30 frames are fine; unknown fields, nulls for the optional ones and a padding past 64 KiB are not.
	if _, err := FromNativeRecord([]byte(frames(MaxFrames, `{"module":"Crown.exe","rel_pc":"0x1","function":"x"}`))); err != nil {
		t.Fatal(err)
	}
	if _, err := FromNativeRecord([]byte(strings.Replace(good, `"vn"`, `"signal":null,"message":"secret","vn"`, 1))); err != nil {
		t.Fatal(err)
	}
	big := strings.Replace(good, `"vn"`, `"pad":"`+strings.Repeat("x", MaxRecordBytes)+`","vn"`, 1)
	if _, err := FromNativeRecord([]byte(big)); !errors.Is(err, ErrRecordTooBig) {
		t.Fatal(err)
	}
}

// The extra fields of the record are dropped: only the format's fields reach the event.
func TestTheEventCarriesNoUnknownField(t *testing.T) {
	c, err := FromNativeRecord([]byte(`{"v":1,"id":"3f2a1b4c-5d6e-4f70-8a9b-0c1d2e3f4a5b","t":1796212790000,"vn":"1.0.0-pre.3",
		"message":"access violation at C:\\Users\\alice","path":"/home/alice","frames":[{"module":"Crown.exe","rel_pc":"0x1","file":"main.cpp"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(c.Fields)
	for _, leak := range []string{"alice", "message", "main.cpp", "path"} {
		if strings.Contains(string(body), leak) {
			t.Fatalf("%s carries %q", body, leak)
		}
	}
}

// Free text in vn and a record with trailing brackets are broken records; a module name with a path or free text
// becomes "?" and the frame stays.
func TestARecordWithFreeTextIsRejected(t *testing.T) {
	const good = `{"v":1,"id":"3f2a1b4c-5d6e-4f70-8a9b-0c1d2e3f4a5b","t":1796212790000,"vn":"1.0.0-pre.3","frames":[{"module":"Crown.exe","rel_pc":"0x1"}]}`
	for _, record := range []string{
		strings.Replace(good, `"1.0.0-pre.3"`, `"1.0.0 for alice"`, 1),
		good + `}`,
		good + `]`,
	} {
		if _, err := FromNativeRecord([]byte(record)); !errors.Is(err, ErrBadRecord) {
			t.Fatalf("%s: %v", record, err)
		}
	}
}

func TestAModuleNameWithAPathOrFreeTextIsHidden(t *testing.T) {
	for _, module := range []string{`C:\\Program Files\\Crown\\Crown.exe`, `/usr/lib/libc.so.6`, ``, `Foo Hook (x64).dll`, `alice secret.dll`} {
		record := `{"v":1,"id":"3f2a1b4c-5d6e-4f70-8a9b-0c1d2e3f4a5b","t":1796212790000,"vn":"1.0.0-pre.3",
			"frames":[{"module":"` + module + `","rel_pc":"0x1"},{"module":"Crown.exe","rel_pc":"0x2"}]}`
		c, err := FromNativeRecord([]byte(record))
		if err != nil {
			t.Fatal(module, err)
		}
		if len(c.Fields.Frames) != 2 || c.Fields.Frames[0].Module != "?" || c.Fields.Frames[1].Module != "Crown.exe" {
			t.Fatalf("%s: %+v", module, c.Fields.Frames)
		}
	}
}
