package logs

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"regexp"
	"strings"
	"testing"
)

// The scenarios of LogBundleTest.kt (FolkiDevv/Crown) for the zip, plus the cleaning and the «Починка» archive.

var pairs = []Identity{
	{Sub: strings.Repeat("a", 64), HWID: "TESTHWID00000001"},
	{Sub: strings.Repeat("b", 64), HWID: "TESTHWID00000002"},
}

const bundleID = "6f1c2d3e-4b5a-4c6d-8e7f-90a1b2c3d4e5"

func testMeta(reason Reason, crashID string) Meta {
	m := Meta{ID: bundleID, Identities: pairs, Reason: reason, VC: 1234, VN: "1.2.3", Core: "abcdef12", Process: "ui"}
	if crashID != "" {
		m.CrashID, m.Exception, m.MarkedT = crashID, "runtime.Error", 1_799_999_999_000
	}
	return m
}

// same is a cleaning that changes nothing.
func same(text []byte) ([]byte, error) { return text, nil }

type entry struct {
	name string
	data []byte
}

// entries reads every entry of zip with archive/zip, in order.
func entries(t *testing.T, bundle []byte) []entry {
	t.Helper()
	reader, err := zip.NewReader(bytes.NewReader(bundle), int64(len(bundle)))
	if err != nil {
		t.Fatalf("archive/zip cannot read the bundle: %v", err)
	}
	var out []entry
	for _, f := range reader.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatalf("%s: %v", f.Name, err)
		}
		out = append(out, entry{f.Name, data})
	}
	return out
}

func entryMap(t *testing.T, bundle []byte) map[string][]byte {
	out := map[string][]byte{}
	for _, e := range entries(t, bundle) {
		out[e.name] = e.data
	}
	return out
}

func names(t *testing.T, bundle []byte) []string {
	var out []string
	for _, e := range entries(t, bundle) {
		out = append(out, e.name)
	}
	return out
}

var contractName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// assertBackendAccepts runs the backend's own checks (crown-telemetry `ingest/logzip.rs`): one end record that ends
// the file, one disk, no zip64, ≤ 16 plain unique names, stored/deflate, no encryption, local headers agreeing with
// the central directory (zero sizes only with a data descriptor), `meta.json` present.
func assertBackendAccepts(t *testing.T, bundle []byte) {
	t.Helper()
	le := binary.LittleEndian
	u16 := func(at int) int { return int(le.Uint16(bundle[at:])) }
	u32 := func(at int) uint32 { return le.Uint32(bundle[at:]) }
	eocd := len(bundle) - 22
	if u32(eocd) != 0x06054b50 {
		t.Fatal("the end record does not end the file")
	}
	if u16(eocd+4) != 0 {
		t.Fatal("more than one disk")
	}
	count := u16(eocd + 10)
	if count < 1 || count > 16 {
		t.Fatalf("%d files", count)
	}
	at := int(u32(eocd + 16))
	if at+int(u32(eocd+12)) != eocd {
		t.Fatal("the central directory is not right before the end record")
	}
	seen := map[string]bool{}
	for range count {
		if u32(at) != 0x02014b50 {
			t.Fatal("not a central directory header")
		}
		flags, method := u16(at+8), u16(at+10)
		crc, compressed, inflated := u32(at+16), u32(at+20), u32(at+24)
		nameLen, extraLen, commentLen := u16(at+28), u16(at+30), u16(at+32)
		local := int(u32(at + 42))
		name := string(bundle[at+46 : at+46+nameLen])
		if !contractName.MatchString(name) || seen[name] {
			t.Fatalf("name %q", name)
		}
		seen[name] = true
		if method != 0 && method != 8 {
			t.Fatalf("method %d", method)
		}
		if flags&0x41 != 0 {
			t.Fatal("encrypted")
		}
		if compressed == 0xffffffff || inflated == 0xffffffff {
			t.Fatal("zip64")
		}
		if u32(local) != 0x04034b50 {
			t.Fatal("not a local header")
		}
		localFlags := u16(local + 6)
		if u16(local+8) != method || localFlags&0x41 != 0 {
			t.Fatalf("local header of %s", name)
		}
		descriptor := localFlags&0x08 != 0
		for offset, value := range map[int]uint32{14: crc, 18: compressed, 22: inflated} {
			if l := u32(local + offset); l != value && !(descriptor && l == 0) {
				t.Fatalf("local field %d of %s", offset, name)
			}
		}
		if string(bundle[local+30:local+30+u16(local+26)]) != name {
			t.Fatalf("local name of %s", name)
		}
		at += 46 + nameLen + extraLen + commentLen
	}
	if !seen[MetaName] {
		t.Fatal("no meta.json")
	}
}

func TestABundleIsAZipTheBackendAccepts(t *testing.T) {
	bundle, err := Build(testMeta(ReasonRepair, ""), []byte("line 1\nline 2\n"), []byte(`{"a":1}`), []byte(`{"b":2}`), same)
	if err != nil {
		t.Fatal(err)
	}
	assertBackendAccepts(t, bundle)
	if got := strings.Join(names(t, bundle), ","); got != "meta.json,log.txt,report.json,config.json" {
		t.Fatal(got)
	}
	if got := string(entryMap(t, bundle)[LogName]); got != "line 1\nline 2\n" {
		t.Fatal(got)
	}
	// Without «Починка»: only the meta and the log.
	bundle, err = Build(testMeta(ReasonButton, ""), []byte("x\n"), nil, nil, same)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(names(t, bundle), ","); got != "meta.json,log.txt" {
		t.Fatal(got)
	}
}

func TestTheHeadersEqualMetaJSON(t *testing.T) {
	const crashID = "0123456789abcdef0123456789abcdef"
	for _, m := range []Meta{testMeta(ReasonButton, ""), testMeta(ReasonCrash, crashID)} {
		bundle, err := Build(m, []byte("x\n"), nil, nil, same)
		if err != nil {
			t.Fatal(err)
		}
		var meta map[string]json.RawMessage
		if err := json.Unmarshal(entryMap(t, bundle)[MetaName], &meta); err != nil {
			t.Fatal(err)
		}
		headers := Headers(m.ID, m.Identities)
		var id string
		json.Unmarshal(meta["id"], &id)
		if id != headers[HeaderLogID] || !uuidForm.MatchString(id) {
			t.Fatalf("id %q, header %q", id, headers[HeaderLogID])
		}
		if string(meta["identities"]) != headers[HeaderIdentity] {
			t.Fatalf("identities %s, header %s", meta["identities"], headers[HeaderIdentity])
		}
		// As the backend parses them: each pair exactly {sub, hwid}.
		var header []map[string]string
		if err := json.Unmarshal([]byte(headers[HeaderIdentity]), &header); err != nil || len(header) != 2 {
			t.Fatal(headers[HeaderIdentity])
		}
		for _, pair := range header {
			if len(pair) != 2 || pair["sub"] == "" || pair["hwid"] == "" {
				t.Fatal(pair)
			}
		}
		// The stored form gives the same headers.
		stored, err := metaOf(bundle)
		if err != nil {
			t.Fatal(err)
		}
		if fmt.Sprint(Headers(stored.ID, stored.Identities)) != fmt.Sprint(headers) {
			t.Fatal("the stored pairs give other headers")
		}
		if string(meta["reason"]) != `"`+string(m.Reason)+`"` {
			t.Fatal(string(meta["reason"]))
		}
	}
	bundle, _ := Build(testMeta(ReasonCrash, crashID), nil, nil, nil, same)
	var crash Meta
	json.Unmarshal(entryMap(t, bundle)[MetaName], &crash)
	if crash.CrashID != crashID || crash.Exception != "runtime.Error" || crash.MarkedT != 1_799_999_999_000 {
		t.Fatalf("%+v", crash)
	}
	// The optional fields are left out when empty.
	bundle, _ = Build(testMeta(ReasonButton, ""), nil, nil, nil, same)
	text := string(entryMap(t, bundle)[MetaName])
	for _, field := range []string{"crash_id", "exception", "marked_t", "remote_change_id"} {
		if strings.Contains(text, field) {
			t.Fatalf("%s in %s", field, text)
		}
	}
	for _, field := range []string{`"vc":1234`, `"vn":"1.2.3"`, `"core":"abcdef12"`, `"process":"ui"`} {
		if !strings.Contains(text, field) {
			t.Fatalf("%s not in %s", field, text)
		}
	}
}

func TestTheFreeFieldsOfMetaAreMadeSafe(t *testing.T) {
	m := testMeta(ReasonRemote, "")
	m.RemoteChangeID = "not-a-uuid"
	m.CrashID = strings.Repeat("c", 65)
	m.Exception = "a\nb" + strings.Repeat("e", 300)
	m.VN = "1.2.3\x00" // a NUL makes the backend refuse the bundle
	bundle, err := Build(m, nil, nil, nil, same)
	if err != nil {
		t.Fatal(err)
	}
	var got Meta
	json.Unmarshal(entryMap(t, bundle)[MetaName], &got)
	if got.RemoteChangeID != "" || got.CrashID != "" || len(got.Exception) != 256 || strings.ContainsRune(got.Exception, '\n') ||
		got.VN != "1.2.3" {
		t.Fatalf("%+v", got)
	}
	m.RemoteChangeID = "11111111-2222-4333-8444-555555555555"
	bundle, _ = Build(m, nil, nil, nil, same)
	json.Unmarshal(entryMap(t, bundle)[MetaName], &got)
	if got.RemoteChangeID != m.RemoteChangeID {
		t.Fatal(got.RemoteChangeID)
	}
}

func TestAMetaTheBackendRefusesMakesNoBundle(t *testing.T) {
	for name, change := range map[string]func(*Meta){
		"id":           func(m *Meta) { m.ID = "42" },
		"no pairs":     func(m *Meta) { m.Identities = nil },
		"a bad pair":   func(m *Meta) { m.Identities = []Identity{{Sub: "x", HWID: "TESTHWID00000001"}} },
		"17 pairs":     func(m *Meta) { m.Identities = make([]Identity, 17) },
		"other reason": func(m *Meta) { m.Reason = "boredom" },
		"huge meta":    func(m *Meta) { m.VN = strings.Repeat("v", MaxMetaBytes) },
	} {
		m := testMeta(ReasonButton, "")
		change(&m)
		if _, err := Build(m, []byte("x\n"), nil, nil, same); !errors.Is(err, ErrMeta) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// noisyLog is lines of random hex: they do not compress below about half, so 5 MiB of them must be cut.
func noisyLog(lines int) []byte {
	random := rand.New(rand.NewSource(7))
	var b bytes.Buffer
	for i := range lines {
		fmt.Fprintf(&b, "line %d ", i)
		for range 16 {
			fmt.Fprintf(&b, "%x", random.Uint32())
		}
		b.WriteByte('\n')
	}
	return b.Bytes()
}

func TestABigLogLosesItsStartAndTheZipFits(t *testing.T) {
	log := noisyLog(40_000) // about 5.5 MiB
	if len(log) <= 2*MaxBytes {
		t.Fatal(len(log))
	}
	bundle, err := Build(testMeta(ReasonRepair, ""), log, []byte(`{"r":true}`), nil, same)
	if err != nil {
		t.Fatal(err)
	}
	if len(bundle) > MaxBytes {
		t.Fatal(len(bundle))
	}
	assertBackendAccepts(t, bundle)
	files := entryMap(t, bundle)
	text := string(files[LogName])
	lines := strings.Split(string(log), "\n")
	// The newest lines stay, the first ones went; the cut starts at a whole line and says so.
	if !strings.HasSuffix(text, lines[39999]+"\n") || strings.Contains(text, "\nline 0 ") || !strings.HasPrefix(text, "[") {
		t.Fatal("not cut from the start")
	}
	firstKept := strings.Split(text, "\n")[1]
	if !regexp.MustCompile(`^line \d+ [0-9a-f]+$`).MatchString(firstKept) {
		t.Fatal(firstKept)
	}
	// The other files are whole.
	if string(files[ReportName]) != `{"r":true}` || files[MetaName] == nil {
		t.Fatal("the other files changed")
	}
}

func TestABundleThatCannotFitIsNotMade(t *testing.T) {
	_, err := Build(testMeta(ReasonRepair, ""), []byte("x"), nil, noisyLog(40_000), same)
	if !errors.Is(err, ErrTooLarge) {
		t.Fatal(err)
	}
}

func TestTailStartsAtAWholeLine(t *testing.T) {
	tail := string(Tail([]byte("first line\nsecond line\nthird\n"), 10))
	if !strings.HasSuffix(tail, "\nthird\n") || strings.Contains(tail, "second") {
		t.Fatal(tail)
	}
	if got := string(Tail([]byte("abc\n"), 100)); got != "abc\n" {
		t.Fatal(got)
	}
	// Multibyte text is never split inside a character.
	if got := string(Tail([]byte("журнал один\nжурнал два\n"), 25)); !strings.HasSuffix(got, "журнал два\n") {
		t.Fatal(got)
	}
}

// ---------------------------------------------------------------------------------------------------- the cleaning

func TestWithoutCleaningThereIsNoBundle(t *testing.T) {
	m := testMeta(ReasonRepair, "")
	if _, err := Build(m, []byte("x\n"), nil, nil, nil); !errors.Is(err, ErrNoRedact) {
		t.Fatal(err)
	}
	broken := errors.New("pattern rejected")
	for _, failOn := range []string{"log", "report", "config"} {
		redact := func(text []byte) ([]byte, error) {
			if string(text) == failOn {
				return nil, broken
			}
			return text, nil
		}
		bundle, err := Build(m, []byte("log"), []byte("report"), []byte("config"), redact)
		if bundle != nil || !errors.Is(err, ErrNoRedact) || !errors.Is(err, broken) {
			t.Fatalf("%s: %v", failOn, err)
		}
	}
}

func TestEveryTextIsCleanedButMeta(t *testing.T) {
	const secret = "vless://secret@203.0.113.7:443"
	redact := func(text []byte) ([]byte, error) {
		return bytes.ReplaceAll(text, []byte(secret), []byte("<server>")), nil
	}
	in := []byte("dial " + secret + "\n")
	bundle, err := Build(testMeta(ReasonRepair, ""), in, in, in, redact)
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range entryMap(t, bundle) {
		if bytes.Contains(data, []byte(secret)) {
			t.Fatalf("%s holds the secret", name)
		}
		if name != MetaName && !bytes.Contains(data, []byte("<server>")) {
			t.Fatalf("%s not cleaned", name)
		}
	}
	// The cleaning sees at most the newest RawLogMax bytes of the log.
	var seen int
	measure := func(text []byte) ([]byte, error) {
		seen = max(seen, len(text))
		return text, nil
	}
	if _, err := Build(testMeta(ReasonButton, ""), noisyLog(40_000), nil, nil, measure); err != nil {
		t.Fatal(err)
	}
	if seen > RawLogMax+64 {
		t.Fatal(seen)
	}
}

// ------------------------------------------------------------------------------------------- the «Починка» archive

func repairArchive(t *testing.T, files ...entry) []byte {
	t.Helper()
	var out bytes.Buffer
	w := zip.NewWriter(&out)
	for _, f := range files {
		fw, err := w.CreateHeader(&zip.FileHeader{Name: f.name, Method: zip.Deflate})
		if err != nil {
			t.Fatal(err)
		}
		fw.Write(f.data)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestARepairArchiveBecomesABundle(t *testing.T) {
	archive := repairArchive(t,
		entry{"report.json", []byte(`{"verdict":"ok"}`)},
		entry{"report.txt", []byte("Verdict: ok\n")},
		entry{"core.log", []byte("core line\n")},
		entry{"config.json", []byte(`{"outbounds":[]}`)},
	)
	bundle, err := FromRepairArchive(archive, testMeta(ReasonButton, ""), same)
	if err != nil {
		t.Fatal(err)
	}
	assertBackendAccepts(t, bundle)
	if got := strings.Join(names(t, bundle), ","); got != "meta.json,log.txt,report.json,config.json" {
		t.Fatal(got)
	}
	files := entryMap(t, bundle)
	if string(files[LogName]) != "core line\n" || string(files[ReportName]) != `{"verdict":"ok"}` ||
		string(files[ConfigName]) != `{"outbounds":[]}` {
		t.Fatal("the files changed")
	}
	meta, err := metaOf(bundle)
	if err != nil || meta.Reason != ReasonRepair {
		t.Fatalf("%+v %v", meta, err)
	}
}

func TestARepairArchiveIsCleanedToo(t *testing.T) {
	const secret = "203.0.113.7:443"
	archive := repairArchive(t,
		entry{"report.json", []byte(`{"server":"` + secret + `"}`)},
		entry{"core.log", []byte("dial " + secret + "\n")},
		entry{"config.json", []byte(`{"server":"` + secret + `"}`)},
	)
	m := testMeta(ReasonRepair, "")
	if _, err := FromRepairArchive(archive, m, nil); !errors.Is(err, ErrNoRedact) {
		t.Fatal(err)
	}
	broken := func([]byte) ([]byte, error) { return nil, errors.New("pattern rejected") }
	if _, err := FromRepairArchive(archive, m, broken); !errors.Is(err, ErrNoRedact) {
		t.Fatal(err)
	}
	redact := func(text []byte) ([]byte, error) {
		return bytes.ReplaceAll(text, []byte(secret), []byte("<server>")), nil
	}
	bundle, err := FromRepairArchive(archive, m, redact)
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range entryMap(t, bundle) {
		if bytes.Contains(data, []byte(secret)) {
			t.Fatalf("%s holds the secret", name)
		}
	}
}

func TestTheCoreLogOfARepairArchiveIsCutToFit(t *testing.T) {
	archive := repairArchive(t,
		entry{"report.json", []byte(`{}`)},
		entry{"core.log", noisyLog(40_000)},
	)
	bundle, err := FromRepairArchive(archive, testMeta(ReasonRepair, ""), same)
	if err != nil {
		t.Fatal(err)
	}
	if len(bundle) > MaxBytes {
		t.Fatal(len(bundle))
	}
	assertBackendAccepts(t, bundle)
	text := string(entryMap(t, bundle)[LogName])
	if !strings.HasPrefix(text, "[") || !strings.HasSuffix(text, "\n") || strings.Contains(text, "\nline 0 ") {
		t.Fatal("not cut from the start")
	}
}

func TestABadRepairArchiveIsRefused(t *testing.T) {
	m := testMeta(ReasonRepair, "")
	for name, archive := range map[string][]byte{
		"not a zip":      []byte("hello"),
		"foreign name":   repairArchive(t, entry{"report.json", nil}, entry{"secrets.txt", nil}),
		"directory":      repairArchive(t, entry{"report.json", nil}, entry{"x/core.log", nil}),
		"no report":      repairArchive(t, entry{"core.log", []byte("x\n")}),
		"twice":          repairArchive(t, entry{"report.json", nil}, entry{"report.json", nil}),
		"too many files": repairArchive(t, append([]entry{{"report.json", nil}}, make([]entry, 16)...)...),
	} {
		if _, err := FromRepairArchive(archive, m, same); !errors.Is(err, ErrArchive) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A config that cannot fit even without the log: no bundle.
	huge := repairArchive(t, entry{"report.json", nil}, entry{"config.json", noisyLog(40_000)})
	if _, err := FromRepairArchive(huge, m, same); !errors.Is(err, ErrTooLarge) {
		t.Fatal(err)
	}
	// Over 32 MiB unpacked (a zip bomb): refused before it is read whole.
	bomb := repairArchive(t, entry{"report.json", nil}, entry{"core.log", make([]byte, maxUnpacked+1)})
	if _, err := FromRepairArchive(bomb, m, same); !errors.Is(err, ErrArchive) {
		t.Fatal(err)
	}
}
