package repair

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	shared "ThroneCore/crown/repair"
)

// memSettings is a settings store in memory; fail makes reads or writes of a key fail.
type memSettings struct {
	mu        sync.Mutex
	values    map[string]string
	failRead  map[string]bool
	failWrite map[string]bool
	writes    int
}

func newMem(kv ...string) *memSettings {
	m := &memSettings{values: map[string]string{}, failRead: map[string]bool{}, failWrite: map[string]bool{}}
	for i := 0; i+1 < len(kv); i += 2 {
		m.values[kv[i]] = kv[i+1]
	}
	return m
}

func (m *memSettings) Read(key string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failRead[key] {
		return "", errors.New("busy")
	}
	v, ok := m.values[key]
	if !ok {
		return "", ErrUnknownSetting
	}
	return v, nil
}

func (m *memSettings) Write(key, value string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failWrite[key] {
		return errors.New("disk full at 10.1.2.3")
	}
	m.values[key] = value
	m.writes++
	return nil
}

func (m *memSettings) get(key string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.values[key]
}

// qtJournal is a file as src/crown/repair/RepairJournal.cpp writes it (QJsonDocument::Indented, keys sorted).
const qtJournal = `{
    "changes": [
        {
            "after": "1280",
            "at_ms": 1766600000000,
            "before": "1500",
            "id": "5b0c8f4e-2a7d-4c33-9a51-0d6f4b2e9c11",
            "keep_if": "sites_vpn",
            "kind": "mtu_lowered",
            "setting": "vpn_mtu",
            "step": "sites_vpn"
        },
        {
            "after": "x",
            "id": "",
            "setting": "vpn_mtu",
            "before": "y"
        }
    ],
    "version": 1
}
`

func TestJournalFileReadsQtFormatAndWritesItBack(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, JournalFileName)
	if err := os.WriteFile(path, []byte(qtJournal), 0o600); err != nil {
		t.Fatal(err)
	}
	f := JournalFileIn(dir)
	recs, err := f.Records()
	if err != nil {
		t.Fatal(err)
	}
	// The record without an id is skipped, as the Qt client skips it.
	if len(recs) != 1 || recs[0].Setting != "vpn_mtu" || recs[0].Before != "1500" || recs[0].AtMs != 1766600000000 {
		t.Fatalf("records = %+v", recs)
	}
	if err := f.Add(Record{ID: "b", Step: "dns_vpn", Kind: "vpn_dns_alternative", KeepIf: "dns_vpn", Setting: "remote_dns",
		Before: "a", After: "b"}); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	if doc["version"] != float64(1) || len(doc["changes"].([]any)) != 2 {
		t.Fatalf("doc = %s", data)
	}
	first := doc["changes"].([]any)[0].(map[string]any)
	for _, key := range []string{"id", "step", "kind", "keep_if", "setting", "before", "after", "at_ms"} {
		if _, ok := first[key]; !ok {
			t.Fatalf("key %s missing in %s", key, data)
		}
	}
	// Removing the last records removes the file: a healthy data directory has none.
	_ = f.Remove(recs[0].ID)
	_ = f.Remove("b")
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("file still there: %v", err)
	}
}

func TestJournalFileDamagedSetAsideNewerLeftAlone(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, JournalFileName)
	_ = os.WriteFile(path, []byte("{broken"), 0o600)
	f := JournalFileIn(dir)
	if recs, err := f.Records(); err != nil || len(recs) != 0 {
		t.Fatalf("damaged: %v %v", recs, err)
	}
	if _, err := os.Stat(path + ".damaged"); err != nil {
		t.Fatal("damaged file not set aside")
	}

	for _, newer := range []string{
		`{"version": 2, "changes": [{"id":"x","setting":"s","before":"a","after":"b"}]}`,
		`{"version": 2, "changes": {}}`,
	} {
		_ = os.WriteFile(path, []byte(newer), 0o600)
		g := JournalFileIn(dir)
		if _, err := g.Records(); !errors.Is(err, ErrJournalUnreadable) {
			t.Fatalf("newer format: %v", err)
		}
		if err := g.Add(Record{ID: "y", Setting: "s"}); err == nil {
			t.Fatal("wrote over a newer format")
		}
		if data, _ := os.ReadFile(path); string(data) != newer {
			t.Fatal("newer file changed")
		}
	}
}

func TestJournalRecordBeforeApplyKeepAndRestore(t *testing.T) {
	dir := t.TempDir()
	f := JournalFileIn(dir)
	s := newMem("vpn_mtu", "1500")
	j := NewJournal(f)
	fix, err := NewSettingFix(shared.FixMTULowered, s, "vpn_mtu", "1280")
	if err != nil {
		t.Fatal(err)
	}
	e, err := recordFix(j, shared.SitesVPN, fix)
	if err != nil {
		t.Fatal(err)
	}
	// On disk before the change is made.
	if recs, _ := f.Records(); len(recs) != 1 || recs[0].Before != "1500" || recs[0].After != "1280" {
		t.Fatalf("records = %+v", recs)
	}
	if s.get("vpn_mtu") != "1500" {
		t.Fatal("recorded change applied already")
	}
	_ = fix.Apply(t.Context())
	j.Keep(e)
	if recs, _ := f.Records(); len(recs) != 0 {
		t.Fatal("kept change still on disk")
	}
	// The stop of this run still puts it back.
	if got := j.RestoreAll(); len(got) != 1 || !got[0].Reversed() || s.get("vpn_mtu") != "1500" {
		t.Fatalf("restore: %v %s", got, s.get("vpn_mtu"))
	}
}

func TestJournalRecordFailsWhenFileUnwritable(t *testing.T) {
	dir := t.TempDir()
	// A directory where the file should be: nothing can be written.
	_ = os.Mkdir(filepath.Join(dir, JournalFileName), 0o700)
	j := NewJournal(JournalFileIn(dir))
	_, err := j.Record(shared.DNSVPN, shared.FixVPNDNSAlternative, RecordOptions{Persist: &Persist{"remote_dns", "a", "b"}},
		func() error { return nil })
	if !errors.Is(err, ErrNotRecorded) && !errors.Is(err, ErrJournalUnreadable) {
		t.Fatalf("err = %v", err)
	}
	if len(j.Applied()) != 0 {
		t.Fatal("unrecorded change in the journal")
	}
}

func TestJournalCompareBeforeRestoreKeepsUserChange(t *testing.T) {
	s := newMem("remote_dns", "user")
	j := NewJournal(nil)
	fix, _ := NewSettingFix(shared.FixVPNDNSAlternative, s, "remote_dns", "alt")
	e, _ := recordFix(j, shared.DNSVPN, fix)
	_ = fix.Apply(t.Context())
	// The user changes it meanwhile.
	_ = s.Write("remote_dns", "mine")
	superseded := 0
	j.OnSuperseded = func(*Entry) { superseded++ }
	if !j.Restore(e) || superseded != 1 || s.get("remote_dns") != "mine" || e.Reversed() {
		t.Fatalf("user change overwritten: %s superseded=%d", s.get("remote_dns"), superseded)
	}
}

func TestJournalChainRuleAndFailedCompare(t *testing.T) {
	s := newMem("k", "A")
	j := NewJournal(nil)
	f1, _ := NewSettingFix("f1", s, "k", "B")
	e1, _ := recordFix(j, "s1", f1)
	_ = f1.Apply(t.Context())
	f2, _ := NewSettingFix("f2", s, "k", "C")
	_, _ = recordFix(j, "s2", f2)
	_ = f2.Apply(t.Context())
	s.failWrite["k"] = true
	if got := j.RestoreAll(); len(got) != 0 {
		t.Fatalf("restored %d with a failing write", len(got))
	}
	// The older change waits for the newer one: not dropped as superseded.
	if len(j.Unrestored()) != 2 || e1.Reversed() {
		t.Fatal("chain rule broken")
	}
	s.failWrite["k"] = false
	if got := j.RetryFailed(); len(got) != 2 || s.get("k") != "A" {
		t.Fatalf("retry: %d %s", len(got), s.get("k"))
	}

	// A compare that cannot answer writes nothing and keeps the change.
	t2 := newMem("m", "1")
	j2 := NewJournal(nil)
	f3, _ := NewSettingFix("f3", t2, "m", "2")
	e3, _ := recordFix(j2, "s", f3)
	_ = f3.Apply(t.Context())
	t2.failRead["m"] = true
	if j2.Restore(e3) || t2.get("m") != "2" || len(j2.Unrestored()) != 1 {
		t.Fatal("restored without a compare")
	}
}

func TestRecoverInterrupted(t *testing.T) {
	dir := t.TempDir()
	f := JournalFileIn(dir)
	add := func(id, key, before, after string) {
		if err := f.Add(Record{ID: id, Step: "x", Kind: "k", Setting: key, Before: before, After: after}); err != nil {
			t.Fatal(err)
		}
	}
	add("1", "vpn_mtu", "1500", "1280")  // killed between record and keep: put back
	add("2", "remote_dns", "old", "alt") // the user changed it since: kept
	add("3", "gone_setting", "a", "b")   // another build's key: dropped
	add("4", "direct_dns", "d0", "d1")   // cannot be written: stays for the next start
	s := newMem("vpn_mtu", "1280", "remote_dns", "user", "direct_dns", "d1")
	s.failWrite["direct_dns"] = true
	var lines []string
	res, err := RecoverInterrupted(f, s, func(l string) { lines = append(lines, l) })
	if err != nil {
		t.Fatal(err)
	}
	want := Recovery{Restored: 1, Superseded: 1, Failed: 1, Dropped: 1}
	if res != want {
		t.Fatalf("recovery = %+v", res)
	}
	if s.get("vpn_mtu") != "1500" || s.get("remote_dns") != "user" {
		t.Fatalf("values = %v", s.values)
	}
	recs, _ := f.Records()
	if len(recs) != 1 || recs[0].ID != "4" {
		t.Fatalf("left = %+v", recs)
	}
	for _, l := range lines {
		if strings.Contains(l, "10.1.2.3") || strings.Contains(l, "d0") || strings.Contains(l, "1500") {
			t.Fatalf("value in log: %q", l)
		}
	}
	// The second start does not apply anything twice: only the failed record is left, and it is put back once.
	s.failWrite["direct_dns"] = false
	writes := s.writes
	res, _ = RecoverInterrupted(f, s, nil)
	if res != (Recovery{Restored: 1}) || s.writes != writes+1 || s.get("direct_dns") != "d0" {
		t.Fatalf("second start = %+v", res)
	}
	if res, _ = RecoverInterrupted(f, s, nil); res.Any() {
		t.Fatalf("third start = %+v", res)
	}
}

func TestRecoverInterruptedUnreadableFileTouchesNothing(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, JournalFileName), []byte(`{"version":9,"changes":[]}`), 0o600)
	s := newMem()
	if _, err := RecoverInterrupted(JournalFileIn(dir), s, nil); !errors.Is(err, ErrJournalUnreadable) || s.writes != 0 {
		t.Fatalf("err = %v writes = %d", err, s.writes)
	}
}
