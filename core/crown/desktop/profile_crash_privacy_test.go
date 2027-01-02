package desktop

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"testing"
	"time"

	"ThroneCore/crown/api"
	store "ThroneCore/crown/desktop/telemetry"
	"ThroneCore/crown/telemetry/crash"
	"google.golang.org/protobuf/proto"
)

// Keep the legacy fixture independent of the production encoder. Check
// even a failed replacement before it can create a temporary file.
type queuePrivacyFiles struct {
	store.Files
	t           *testing.T
	interrupted bool
	writes      int
}

func (f *queuePrivacyFiles) Save(name string, data []byte) error {
	f.t.Helper()
	if name != standCrashFile {
		f.t.Fatal("unexpected file")
	}
	f.writes++
	checkQueuePrivacy(f.t, data)
	if f.interrupted {
		return errors.New("synthetic replacement interrupted")
	}
	return f.Files.Save(name, data)
}

func checkQueuePrivacy(t *testing.T, data []byte) {
	t.Helper()
	for _, marker := range []string{"RAWVALUE", "example.invalid", "token=", "private-path", "STACKONLY", "legacy_extra", "CANARY"} {
		if bytes.Contains(data, []byte(marker)) {
			t.Fatal("unfiltered crash content")
		}
	}
}

func queuePrivacyFolder(f store.Files) *standCrashFolder {
	return &standCrashFolder{files: f, epoch: 19, group: 23, revision: 41}
}

func queuePrivacyTail(label string) *api.TelemetryReportCrashRequest {
	return &api.TelemetryReportCrashRequest{Source: "core_stderr", ExitCode: 2, UptimeS: 25,
		Payload: []byte("panic: RAWVALUE https://example.invalid/?token=CANARY" + label + "\nSTACKONLY\n\t/private-path/file.go:12\n")}
}

func queuePrivacyNative(when time.Time) *api.TelemetryReportCrashRequest {
	return &api.TelemetryReportCrashRequest{Source: "native_record", UptimeS: 7, Payload: []byte(fmt.Sprintf(
		"{\"v\":1,\"id\":\"00000000-0000-4000-8000-000000000123\",\"t\":%d,\"vn\":\"1.0.0-pre.3\",\"uptime_s\":7,\"abort\":true,\"legacy_extra\":{\"file\":\"/private-path/CANARY\"}}", when.UnixMilli()))}
}

func queuePrivacyRow(t *testing.T, when time.Time, r *api.TelemetryReportCrashRequest) []byte {
	t.Helper()
	body, err := proto.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	row := make([]byte, 12)
	binary.LittleEndian.PutUint64(row, uint64(when.UnixMilli()))
	binary.LittleEndian.PutUint32(row[8:], uint32(len(body)))
	return append(row, body...)
}

func queuePrivacySeed(t *testing.T, when time.Time, requests ...*api.TelemetryReportCrashRequest) (*queuePrivacyFiles, []byte) {
	t.Helper()
	raw := make([]byte, 24)
	binary.LittleEndian.PutUint64(raw, 19)
	binary.LittleEndian.PutUint64(raw[8:], 23)
	binary.LittleEndian.PutUint64(raw[16:], 41)
	for i, r := range requests {
		raw = append(raw, queuePrivacyRow(t, when.Add(time.Duration(i)*time.Second), r)...)
	}
	f := &queuePrivacyFiles{Files: store.Dir(telemetryOwnerDir(t)), t: t}
	if err := f.Files.Save(standCrashFile, raw); err != nil {
		t.Fatal(err)
	}
	return f, raw
}

func queuePrivacyLoad(t *testing.T, f store.Files) []byte {
	t.Helper()
	raw, err := f.Load(standCrashFile)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// Inspect the saved bytes directly. A decoder which cleans on read alone
// cannot satisfy the requirement to migrate the whole queue before RPC.
func queuePrivacyDisk(t *testing.T, f store.Files, times ...time.Time) []*api.TelemetryReportCrashRequest {
	t.Helper()
	raw := queuePrivacyLoad(t, f)
	checkQueuePrivacy(t, raw)
	if len(raw) < 24 || binary.LittleEndian.Uint64(raw) != 19 || binary.LittleEndian.Uint64(raw[8:]) != 23 || binary.LittleEndian.Uint64(raw[16:]) != 41 {
		t.Fatal("registration changed")
	}
	raw = raw[24:]
	var requests []*api.TelemetryReportCrashRequest
	for _, when := range times {
		if len(raw) < 12 {
			t.Fatal("lost entry")
		}
		ts := int64(binary.LittleEndian.Uint64(raw))
		if ts <= 0 || !when.IsZero() && ts != when.UnixMilli() {
			t.Fatal("timestamp changed")
		}
		n := int(binary.LittleEndian.Uint32(raw[8:]))
		r := new(api.TelemetryReportCrashRequest)
		if n <= 0 || n > len(raw)-12 || proto.Unmarshal(raw[12:12+n], r) != nil || !standCrashMethod().accepts(r, &api.TelemetryReportCrashResponse{}) {
			t.Fatal("invalid migrated entry")
		}
		requests = append(requests, r)
		raw = raw[12+n:]
	}
	if len(raw) != 0 {
		t.Fatal("extra queue data")
	}
	return requests
}

func queuePrivacyID(t *testing.T, r *api.TelemetryReportCrashRequest) string {
	t.Helper()
	checkQueuePrivacy(t, r.Payload)
	event, ok := crash.FromCoreStderr(r.Payload, int(r.ExitCode), time.Duration(r.UptimeS)*time.Second)
	if r.Source != "core_stderr" || r.ExitCode != 2 || r.UptimeS != 25 || !ok || event.ID == "" || event.Fields.Kind != crash.KindGoPanic || event.Fields.Panic != "<redacted>" || !bytes.Equal(r.Payload, crash.SafeCoreTail(r.Payload, int(r.ExitCode), r.UptimeS)) {
		t.Fatal("unsafe or unrecognizable core crash")
	}
	return event.ID
}

func TestStandQueueLegacyRestart(t *testing.T) {
	base := time.Now().Add(-time.Hour)
	at := []time.Time{base, base.Add(time.Second), base.Add(2 * time.Second)}
	native := queuePrivacyNative(at[1])
	f, _ := queuePrivacySeed(t, base, queuePrivacyTail("A"), native, queuePrivacyTail("B"))
	var clean []*api.TelemetryReportCrashRequest
	// A failed RPC keeps every entry. The next owner acknowledges one,
	// then withholds the next acknowledgement to model a failed export.
	for round := range 3 {
		q := queuePrivacyFolder(f)
		next := []int{0, 0, 1}[round]
		q.drain(time.Now(), func(r *api.TelemetryReportCrashRequest) bool {
			disk := queuePrivacyDisk(t, f, at[next:]...)
			if clean == nil {
				clean = disk
			}
			if len(disk) == 0 || !proto.Equal(r, disk[0]) || !proto.Equal(r, clean[next]) {
				t.Fatal("wrong head or changed payload on restart")
			}
			next++
			return round == 2 || round == 1 && next == 1
		})
		if next != round+1 {
			t.Fatal("unexpected delivery count")
		}
		first := []int{0, 1, 3}[round]
		pending := queuePrivacyDisk(t, f, at[first:]...)
		for i, r := range pending {
			if !proto.Equal(r, clean[first+i]) {
				t.Fatal("unconfirmed entry changed")
			}
		}
	}
	if queuePrivacyID(t, clean[0]) == queuePrivacyID(t, clean[2]) {
		t.Fatal("distinct tails collapsed")
	}
	original, err := crash.FromNativeRecord(native.Payload)
	after, errAfter := crash.FromNativeRecord(clean[1].Payload)
	if err != nil || errAfter != nil || clean[1].Source != "native_record" || original.ID != after.ID || after.Fields.UptimeS != 7 || after.Fields.Abort != "abort" {
		t.Fatal("native identity or classification changed")
	}
	if !queuePrivacyFolder(f).record(base, queuePrivacyTail("A")) {
		t.Fatal("fresh record")
	}
	fresh := queuePrivacyDisk(t, f, base)
	if queuePrivacyID(t, fresh[0]) != queuePrivacyID(t, clean[0]) {
		t.Fatal("legacy and fresh event IDs differ")
	}
}

func TestStandQueueAppendAndRetire(t *testing.T) {
	base := time.Now().Add(-time.Hour)
	second := base.Add(time.Second)
	for _, mode := range []string{"record", "append", "retire"} {
		t.Run(mode, func(t *testing.T) {
			f, _ := queuePrivacySeed(t, base, queuePrivacyTail("A"), queuePrivacyNative(second))
			q := queuePrivacyFolder(f)
			var last time.Time
			switch mode {
			case "record":
				last = base.Add(2 * time.Second)
				if !q.record(last, queuePrivacyTail("B")) {
					t.Fatal("append before registration")
				}
			case "append":
				if !q.appendReport(t.Context(), queuePrivacyTail("B")) {
					t.Fatal("active append")
				}
			case "retire":
				// The acknowledged head is already safe. An older-format suffix
				// must not be copied through the next atomic replacement verbatim.
				if !q.record(second, queuePrivacyTail("B")) {
					t.Fatal("seed safe head")
				}
				head := queuePrivacyRow(t, base, queuePrivacyDisk(t, f, base, second, second)[0])
				raw := queuePrivacyLoad(t, f)[:24:24]
				raw = append(raw, head...)
				raw = append(raw, queuePrivacyRow(t, second, queuePrivacyTail("B"))...)
				if err := f.Files.Save(standCrashFile, raw); err != nil {
					t.Fatal(err)
				}
				if !q.retire(time.Now(), head) {
					t.Fatal("retirement failed")
				}
				queuePrivacyID(t, queuePrivacyDisk(t, f, second)[0])
				return
			}
			rows := queuePrivacyDisk(t, f, base, second, last)
			if rows[1].Source != "native_record" || queuePrivacyID(t, rows[0]) == queuePrivacyID(t, rows[2]) {
				t.Fatal("append lost identity")
			}
		})
	}
}

func TestStandQueueAppendDuringDelivery(t *testing.T) {
	base := time.Now().Add(-time.Hour)
	f, _ := queuePrivacySeed(t, base, queuePrivacyTail("A"))
	q := queuePrivacyFolder(f)
	var pending *api.TelemetryReportCrashRequest
	q.drain(time.Now(), func(r *api.TelemetryReportCrashRequest) bool {
		if pending != nil || !q.appendReport(t.Context(), queuePrivacyTail("B")) {
			t.Fatal("late addition failed or joined old batch")
		}
		rows := queuePrivacyDisk(t, f, base, time.Time{})
		if !proto.Equal(r, rows[0]) || queuePrivacyID(t, r) == queuePrivacyID(t, rows[1]) {
			t.Fatal("head changed")
		}
		pending = rows[1]
		return true
	})
	if pending == nil || !proto.Equal(pending, queuePrivacyDisk(t, f, time.Time{})[0]) {
		t.Fatal("late addition was lost on retirement")
	}
}

func TestStandQueueInterruptedMigration(t *testing.T) {
	base := time.Now().Add(-time.Hour)
	f, original := queuePrivacySeed(t, base, queuePrivacyTail("A"), queuePrivacyNative(base.Add(time.Second)))
	f.interrupted = true
	queuePrivacyFolder(f).drain(time.Now(), func(*api.TelemetryReportCrashRequest) bool { t.Fatal("sent before durable replacement"); return false })
	if f.writes == 0 || !bytes.Equal(queuePrivacyLoad(t, f), original) {
		t.Fatal("failed replacement lost original")
	}
	f.interrupted = false
	sent := 0
	queuePrivacyFolder(f).drain(time.Now(), func(*api.TelemetryReportCrashRequest) bool { sent++; return true })
	if sent != 2 {
		t.Fatal("could not resume migration")
	}
	queuePrivacyDisk(t, f)
}

func TestStandQueueDamagedOrForeignFile(t *testing.T) {
	base := time.Now().Add(-time.Hour)
	f, original := queuePrivacySeed(t, base, queuePrivacyTail("A"), queuePrivacyTail("B"))
	head := queuePrivacyRow(t, base, queuePrivacyTail("A"))
	for _, damage := range []string{"epoch", "group", "revision", "header", "length", "truncated", "unordered", "future"} {
		t.Run(damage, func(t *testing.T) {
			raw := bytes.Clone(original)
			switch damage {
			case "epoch":
				raw[0]++
			case "group":
				raw[8]++
			case "revision":
				raw[16]++
			case "header":
				raw = raw[:23]
			case "length":
				binary.LittleEndian.PutUint32(raw[32:], ^uint32(0))
			case "truncated":
				raw = raw[:len(raw)-1]
			case "unordered":
				binary.LittleEndian.PutUint64(raw[24+len(head):], uint64(base.Add(-time.Second).UnixMilli()))
			case "future":
				binary.LittleEndian.PutUint64(raw[24+len(head):], uint64(time.Now().Add(time.Hour).UnixMilli()))
			}
			if err := f.Files.Save(standCrashFile, raw); err != nil {
				t.Fatal(err)
			}
			q := queuePrivacyFolder(f)
			q.drain(time.Now(), func(*api.TelemetryReportCrashRequest) bool { t.Fatal("unreadable file sent"); return false })
			if q.record(time.Now(), queuePrivacyTail("C")) || q.appendReport(t.Context(), queuePrivacyTail("D")) || q.retire(time.Now(), head) || f.writes != 0 || !bytes.Equal(queuePrivacyLoad(t, f), raw) {
				t.Fatal("unreadable file changed")
			}
		})
	}
}
