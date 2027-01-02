package crash

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
)

func safeRoundTrip(t *testing.T, data []byte) ([]byte, Crash) {
	t.Helper()
	original := bytes.Clone(data)
	clean, err := SafeNativeRecord(data)
	if err != nil || len(clean) == 0 || len(clean) > MaxRecordBytes || !bytes.Equal(original, data) {
		t.Fatal("failed bounded projection", err)
	}
	again, err := SafeNativeRecord(clean)
	if err != nil || !bytes.Equal(again, clean) {
		t.Fatal("unstable native record", err)
	}
	before, err := FromNativeRecord(original)
	if err != nil {
		t.Fatal(err)
	}
	event, err := FromNativeRecord(clean)
	if err != nil || event.ID != before.ID || event.Process != ProcessUI || event.Fields.ExitProcess != ProcessUI ||
		!event.Happened.Equal(before.Happened) || event.Version != before.Version || event.Fields.UptimeS != before.Fields.UptimeS ||
		event.Fields.Kind != before.Fields.Kind || event.Fields.Signal != before.Fields.Signal || event.Fields.WinException != before.Fields.WinException ||
		event.Fields.Abort != before.Fields.Abort || len(event.Fields.Frames) != len(before.Fields.Frames) {
		t.Fatal("crash identity or facts changed")
	}
	for i, f := range event.Fields.Frames {
		if f.RelPC != before.Fields.Frames[i].RelPC {
			t.Fatal("changed frame offset")
		}
	}
	checkContract(t, event.Fields)
	return clean, event
}

func TestSafeNativeQtRecords(t *testing.T) {
	windows, err := os.ReadFile("testdata/native_record.windows.json")
	if err != nil {
		t.Fatal(err)
	}
	posix := []byte(`{"v":1,"id":"3f2a1b4c-5d6e-4f70-8a9b-0c1d2e3f4a5b","t":1796212790000,"uptime_s":12,
  "vn":"1.0.0-pre.3","signal":6,"abort":true,"frames":[{"module":"libQt6Core.so.6","rel_pc":"0x00ABC"}]}`)
	for _, data := range [][]byte{windows, posix} {
		clean, event := safeRoundTrip(t, data)
		before, _ := FromNativeRecord(data)
		if !reflect.DeepEqual(event.Fields, before.Fields) || bytes.Contains(clean, []byte("qt_version")) {
			t.Fatal("Qt evidence changed or unknown key retained")
		}
	}
}

const safeNativeHeader = `{"v":1,"id":"3f2a1b4c5d6e4f708a9b0c1d2e3f4a5b","t":1796212790000,"uptime_s":0,"vn":"1.0.0-pre.3"`

func TestSafeNativeMinimalClient(t *testing.T) {
	for _, marker := range []string{`,"abort":true`, `,"coordinator_panic":true`} {
		raw := []byte(safeNativeHeader + marker + "}")
		clean, _ := safeRoundTrip(t, raw)
		if !bytes.Equal(clean, raw) {
			t.Fatal("changed minimal client bytes")
		}
		extra := []byte(safeNativeHeader + marker + `,"build_id":"0123456789abcdef","panic":"CANARY","trace":{"raw":["CANARY"]},"process":"core"}`)
		projected, _ := safeRoundTrip(t, extra)
		if !bytes.Equal(projected, raw) {
			t.Fatal("client payload retained extra data")
		}
	}
	for _, version := range []string{"1.0", "1.0.0", "v1.0.0", "1.0.0-pre.3"} {
		raw := []byte(strings.Replace(safeNativeHeader, "1.0.0-pre.3", version, 1) + `,"signal":11}`)
		clean, _ := safeRoundTrip(t, raw)
		if !bytes.Equal(clean, raw) {
			t.Fatal("changed client version")
		}
	}
}

func TestSafeNativeFrameBuildID(t *testing.T) {
	record := func(module, id string) []byte {
		return []byte(safeNativeHeader + `,"frames":[{"module":"` + module + `","rel_pc":"0x1","build_id":` + id + `}]}`)
	}
	for _, n := range []int{16, 64} {
		id := strings.Repeat("a", n)
		raw := record("CrownUI.exe", `"`+id+`"`)
		clean, event := safeRoundTrip(t, raw)
		if !bytes.Equal(clean, raw) || event.Fields.BuildID != "" || len(event.Fields.Frames) != 1 || event.Fields.Frames[0].BuildID != id {
			t.Fatal("lost or misplaced client build ID")
		}
	}
	for _, module := range []string{"ntdll.dll", "Qt6Core.dll", "CANARY.dll", "/home/CANARY/Crown"} {
		raw := record(module, `"0123456789abcdef"`)
		direct, err := FromNativeRecord(raw)
		clean, _ := safeRoundTrip(t, raw)
		if err != nil || len(direct.Fields.Frames) != 1 || direct.Fields.Frames[0].BuildID != "" || bytes.Contains(clean, []byte("build_id")) {
			t.Fatal("retained a non-client build ID")
		}
	}
	for _, bad := range []string{`""`, `"0123456789abcde"`, `"0123456789abcdeF"`, `"` + strings.Repeat("a", 65) + `"`, `123`} {
		raw := record("Crown", bad)
		if _, err := FromNativeRecord(raw); !errors.Is(err, ErrBadRecord) {
			t.Fatal("accepted invalid frame build ID")
		}
		if clean, err := SafeNativeRecord(raw); clean != nil || !errors.Is(err, ErrBadRecord) {
			t.Fatal("stored invalid frame build ID")
		}
	}
}

func TestSafeNativeStripsFrameData(t *testing.T) {
	data := []byte(safeNativeHeader + `,"note":{"token":"CANARY"},"win_exception":"c0000005","frames":[
  {"module":"C:\\Users\\CANARY\\Crown.exe","rel_pc":"0x001","source":"CANARY"},
  {"module":"/home/CANARY/libQt6Core.so.6","rel_pc":"0x2"},
  {"module":"some CANARY text.dll","rel_pc":"0x3"},
  {"module":"CANARY.invalid","rel_pc":"0x4"},
  {"module":"CANARY.dll","rel_pc":"0x5"},
  {"module":"Crown.exe","rel_pc":"0x00ABC","function":{"user":["CANARY"]}}
 ]}`)
	clean, event := safeRoundTrip(t, data)
	if bytes.Contains(clean, []byte("CANARY")) || event.Fields.WinException != "0xC0000005" {
		t.Fatal("retained private native data")
	}
	for i, f := range event.Fields.Frames {
		if i < 5 && f.Module != "?" || i == 5 && (f.Module != "Crown.exe" || f.RelPC != "0xabc") {
			t.Fatal("wrong stored frame")
		}
	}
	var shape struct {
		Frames []map[string]json.RawMessage `json:"frames"`
	}
	if json.Unmarshal(clean, &shape) != nil || len(shape.Frames) != 6 {
		t.Fatal("missing frames")
	}
	for _, frame := range shape.Frames {
		if len(frame) != 2 || frame["module"] == nil || frame["rel_pc"] == nil {
			t.Fatal("unexpected frame field")
		}
	}
}

func TestSafeNativeRejectsInvalid(t *testing.T) {
	for _, bad := range []string{
		"", "null", "[]", safeNativeHeader + "}{}",
		safeNativeHeader + `,"signal":0}`,
		safeNativeHeader + `,"abort":true,"coordinator_panic":true}`,
		safeNativeHeader + `,"signal":6,"signal":11}`,
		safeNativeHeader + `,"frames":[{"module":"Crown.exe","rel_pc":"bad"}]}`,
		safeNativeHeader + `,"frames":[{"module":"Crown.exe","module":"ntdll.dll","rel_pc":"0x1"}]}`,
		strings.Replace(safeNativeHeader, "1.0.0-pre.3", "canary.invalid", 1) + "}",
		strings.Replace(safeNativeHeader, "1.0.0-pre.3", "1.0.0+SECRET", 1) + "}",
		strings.Replace(safeNativeHeader, "1.0.0-pre.3", "1.0.0-pre.CANARY", 1) + "}",
		strings.Replace(safeNativeHeader, `"uptime_s":0`, `"uptime_s":99999999999`, 1) + "}",
	} {
		if clean, err := SafeNativeRecord([]byte(bad)); !errors.Is(err, ErrBadRecord) || clean != nil {
			t.Fatal("accepted invalid record")
		}
	}
	valid := safeNativeHeader + "}"
	exact := []byte(valid + strings.Repeat(" ", MaxRecordBytes-len(valid)))
	safeRoundTrip(t, exact)
	if clean, err := SafeNativeRecord(append(exact, ' ')); !errors.Is(err, ErrRecordTooBig) || clean != nil {
		t.Fatal("oversized record")
	}
}
