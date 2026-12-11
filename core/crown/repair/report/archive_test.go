package report

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"
)

type noRedaction struct{}

func (noRedaction) RedactText(text string) string { return text }

func unzip(t *testing.T, archive []byte) (names []string, files map[string]string) {
	t.Helper()
	r, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		t.Fatal(err)
	}
	files = map[string]string{}
	for _, f := range r.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, f.Name)
		files[f.Name] = string(data)
	}
	return names, files
}

func TestArchiveHasTheFourFilesInOrder(t *testing.T) {
	results := testResults()
	archive, err := Archive(Input{
		Results: results, Verdict: verdictOf(results), Device: testDevice, Log: "line 1\nline 2\n",
		Config: `{"log":{"level":"info"}}`, CreatedAt: 1_700_000_100_000,
	}, noRedaction{})
	if err != nil {
		t.Fatal(err)
	}
	names, files := unzip(t, archive)
	if strings.Join(names, ",") != strings.Join(Entries, ",") {
		t.Fatalf("names %v", names)
	}
	if files["core.log"] != "line 1\nline 2\n" {
		t.Errorf("core.log %q", files["core.log"])
	}
	for _, name := range []string{"report.json", "config.json"} {
		if !json.Valid([]byte(files[name])) {
			t.Errorf("%s is not JSON:\n%s", name, files[name])
		}
	}
	if strings.Contains(files["report.txt"], "notes") {
		t.Errorf("a note without a cut:\n%s", files["report.txt"])
	}
}

// Every file goes through the redactor; the JSON files string by string, so an escaped value is found too.
type replacer struct{ from, to string }

func (r replacer) RedactText(text string) string { return strings.ReplaceAll(text, r.from, r.to) }

func TestArchiveRedactsEveryFile(t *testing.T) {
	const secret = `p"ss\w&rd/1`
	config, _ := json.Marshal(map[string]string{"password": secret}) // escapes ", \ and & (\u0026)
	archive, err := Archive(Input{
		Device: Device{App: secret, State: map[string]string{"note": secret}}, Log: "auth " + secret, Config: string(config),
	}, replacer{secret, "<redacted>"})
	if err != nil {
		t.Fatal(err)
	}
	_, files := unzip(t, archive)
	for _, name := range Entries {
		if !strings.Contains(files[name], "<redacted>") || strings.Contains(files[name], "w&rd") {
			t.Errorf("%s not cleaned:\n%s", name, files[name])
		}
		if strings.HasSuffix(name, ".json") && !json.Valid([]byte(files[name])) {
			t.Errorf("%s is not JSON:\n%s", name, files[name])
		}
	}
}

func TestRedactJSONKeepsTheRest(t *testing.T) {
	in := `{"a\"b": ["x", 1, true, null, "keep \u00e9"], "c": "x"}`
	if got, want := RedactJSON(in, replacer{"x", "<y>"}), `{"a\"b": ["<y>", 1, true, null, "keep \u00e9"], "c": "<y>"}`; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// A log over 5 MB keeps its last 5 MB, from a line start, and report.txt says it was cut.
func TestALongLogIsCutToItsLastPart(t *testing.T) {
	line := strings.Repeat("x", 99) + "\n"
	log := "FIRST LINE\n" + strings.Repeat(line, MaxLog/len(line)+10) + "LAST LINE\n"
	archive, err := Archive(Input{Log: log, Config: "{}"}, noRedaction{})
	if err != nil {
		t.Fatal(err)
	}
	_, files := unzip(t, archive)
	got := files["core.log"]
	if len(got) > MaxLog || len(got) < MaxLog-len(line) {
		t.Errorf("core.log is %d bytes", len(got))
	}
	if strings.Contains(got, "FIRST LINE") || !strings.HasSuffix(got, "LAST LINE\n") || !strings.HasPrefix(got, "xxx") {
		t.Errorf("core.log starts %q, ends %q", got[:20], got[len(got)-20:])
	}
	if !strings.HasSuffix(log, got) {
		t.Error("core.log is not the end of the log")
	}
	if !strings.Contains(files["report.txt"], "core.log: cut to its last 5 MB") {
		t.Errorf("no note:\n%s", files["report.txt"])
	}
}

func TestTailLog(t *testing.T) {
	exact := strings.Repeat("a", MaxLog)
	if got, cut := TailLog(exact); cut || got != exact {
		t.Error("a log of exactly MaxLog is cut")
	}
	// The cut falls on a line start: nothing more is dropped.
	onStart := "dropped\n" + strings.Repeat("b", MaxLog)
	if got, cut := TailLog(onStart); !cut || got != strings.Repeat("b", MaxLog) {
		t.Errorf("cut %v, %d bytes", cut, len(got))
	}
	// No newline: the cut moves to a UTF-8 character start.
	runes := strings.Repeat("я", MaxLog/2+1) // 2 bytes each, one byte over
	got, cut := TailLog(runes + "я")
	if !cut || !strings.HasPrefix(got, "я") || len(got) > MaxLog {
		t.Errorf("cut %v, %d bytes, starts %q", cut, len(got), got[:4])
	}
}

func TestConfig(t *testing.T) {
	if got := configJSON(""); !strings.Contains(got, "no config") {
		t.Error(got)
	}
	if got := configJSON(strings.Repeat(" ", MaxConfig+1)); !strings.Contains(got, "too large") {
		t.Error(got)
	}
	if got := configJSON(`{"a":1}`); got != "{\n  \"a\": 1\n}\n" {
		t.Errorf("%q", got)
	}
	if got := configJSON("not json"); got != "not json" {
		t.Errorf("%q", got)
	}
}

func TestFileName(t *testing.T) {
	at := time.Date(2026, 12, 11, 4, 5, 6, 0, time.Local).UnixMilli()
	if got := FileName(at); got != "crown-repair-20261211-040506.zip" {
		t.Error(got)
	}
}
