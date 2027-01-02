package crash

import (
	"bytes"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// The testdata/windows_*.stderr files are the real stderr of testdata/generator, a Go binary built as the core is
// (-trimpath -ldflags "-s -w") and run with GOTRACEBACK=crash on Windows amd64. It printed its own offsets:
//
//	goexit_rva=0x7e6c0 serve_rva=0xa7360 handle_rva=0xa7340 badvalue_rva=0xa73a0 mapwriter_rva=0xa7480
var generatorImage = image{
	module:    "ThroneCore.exe",
	goexitRel: 0x7e6c0,
	anchored:  true,
	buildID:   "TestBuildIdAction000/TestBuildIdContent00/TestBuildIdLink00000/TestBuildIdFinal0000",
}

func useImage(t *testing.T, self image) {
	t.Helper()
	old := selfImage
	selfImage = func() image { return self }
	t.Cleanup(func() { selfImage = old })
}

func useNow(t *testing.T, at time.Time) {
	t.Helper()
	old := now
	now = func() time.Time { return at }
	t.Cleanup(func() { now = old })
}

func readTestdata(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func frameOf(fields Fields, function string) (Frame, bool) {
	for _, f := range fields.Frames {
		if f.Function == function {
			return f, true
		}
	}
	return Frame{}, false
}

// TelemetryExitsTest.aGoPanicTombstoneWithItsLogLinesIsAGoPanic, on the core's stderr.
func TestAGoPanicOfTheCoreWithItsTracebackIsAGoPanic(t *testing.T) {
	useImage(t, generatorImage)
	at := time.UnixMilli(1_796_212_800_000)
	useNow(t, at)
	c, ok := FromCoreStderr(readTestdata(t, "windows_nil.stderr"), 2, 321*time.Second)
	if !ok {
		t.Fatal("a Go panic is not a crash")
	}
	f := c.Fields
	if c.Process != ProcessCore || f.ExitProcess != ProcessCore || f.Kind != KindGoPanic {
		t.Fatalf("%+v", c)
	}
	if f.Panic != "runtime error: invalid memory address or nil pointer dereference" {
		t.Fatalf("panic %q", f.Panic)
	}
	// [signal 0xc0000005 code=0x0 addr=0x8 pc=0x7ff7c9a57343]: in main.(*conn).handle, at 0xa7340 + 3.
	if f.FaultRelPC != "0xa7343" {
		t.Fatalf("fault_rel_pc %q", f.FaultRelPC)
	}
	if f.BuildID != generatorImage.buildID || f.UptimeS != 321 || f.ExitT != at.UnixMilli() || !c.Happened.Equal(at) {
		t.Fatalf("%+v", f)
	}
	if c.Version != "" {
		t.Fatalf("a core crash is of the running version: %q", c.Version)
	}
	// The panicking goroutine's frames, from the panic down to runtime.goexit; each relative to the module's base.
	want := []struct {
		function, relPC string
		offset          int64
	}{
		{"panic", "0x78739", 0x159},
		{"runtime.sigpanic", "0x5a155", 0x195},
		{"main.(*conn).handle", "0xa7343", 0x3},
		{"main.serve", "0xa7373", 0x13},
		{"main.main.func1", "0xa7c0a", 0x2a},
		{"runtime.goexit", "0x7e6c1", 0x1},
	}
	if len(f.Frames) != len(want) {
		t.Fatalf("frames %+v", f.Frames)
	}
	for i, w := range want {
		got := f.Frames[i]
		if got.Module != "ThroneCore.exe" || got.Function != w.function || got.RelPC != w.relPC || got.Offset == nil || *got.Offset != w.offset {
			t.Fatalf("frame %d: %+v, want %+v", i, got, w)
		}
	}
}

// The same panic on Linux: a non-PIE binary at 0x400000, the signal by its name.
func TestAGoPanicOfTheCoreOnLinux(t *testing.T) {
	useImage(t, image{module: "ThroneCore", goexitRel: 0x7f120, anchored: true, buildID: generatorImage.buildID})
	c, ok := FromCoreStderr(readTestdata(t, "linux_nil.stderr"), 134, time.Second)
	if !ok || c.Fields.Kind != KindGoPanic || c.Fields.FaultRelPC != "0x9f563" {
		t.Fatalf("%+v %v", c, ok)
	}
	if f, ok := frameOf(c.Fields, "main.(*conn).handle"); !ok || f.Module != "ThroneCore" || f.RelPC != "0x9f563" {
		t.Fatalf("main.(*conn).handle at 0x9f560 + 3: %+v", c.Fields.Frames)
	}
	checkContract(t, c.Fields)
}

// TelemetryExitsTest.aGoPanicWithItsOwnValueIsRedactedAndCut, on the core's stderr.
func TestAGoPanicWithItsOwnValueIsRedactedAndCut(t *testing.T) {
	useImage(t, generatorImage)
	c, ok := FromCoreStderr(readTestdata(t, "windows_value.stderr"), 2, 5*time.Second)
	if !ok || c.Fields.Kind != KindGoPanic {
		t.Fatalf("%+v %v", c, ok)
	}
	panic := c.Fields.Panic
	if !strings.HasPrefix(panic, "dial tcp <ip> via <url> profile <uuid> at <path> ptr <addr> host <host> xxx") {
		t.Fatalf("panic %q", panic)
	}
	for _, leak := range []string{"secret", "token", "203.0.113", "3f2a1b4c", "alice", "Roaming", "config.json", "0xc000"} {
		if strings.Contains(panic, leak) {
			t.Fatalf("%q leaks %q", panic, leak)
		}
	}
	if utf8.RuneCountInString(panic) != 200 {
		t.Fatalf("panic of %d characters", utf8.RuneCountInString(panic))
	}
	// No signal: an own panic has no fault pc.
	if c.Fields.FaultRelPC != "" {
		t.Fatalf("fault_rel_pc %q", c.Fields.FaultRelPC)
	}
	if f, ok := frameOf(c.Fields, "main.badValue"); !ok || f.RelPC != "0xa7474" {
		t.Fatalf("main.badValue at 0xa73a0 + 0xd4: %+v", c.Fields.Frames)
	}
}

// TelemetryExitsTest's go_fatal scenario: a fatal error is its line whole.
func TestAFatalErrorOfTheCoreIsAGoFatal(t *testing.T) {
	useImage(t, generatorImage)
	c, ok := FromCoreStderr(readTestdata(t, "windows_fatal.stderr"), 2, 0)
	if !ok {
		t.Fatal("a fatal error is not a crash")
	}
	f := c.Fields
	if f.Kind != KindGoFatal || f.Panic != "fatal error: concurrent map writes" || f.FaultRelPC != "" || f.UptimeS != 0 {
		t.Fatalf("%+v", f)
	}
	if got, ok := frameOf(f, "main.mapWriter"); !ok || got.RelPC != "0xa74d7" || *got.Offset != 0x57 {
		t.Fatalf("main.mapWriter at 0xa7480 + 0x57: %+v", f.Frames)
	}
	if f.Frames[0].Function != "runtime.fatal" {
		t.Fatalf("the first frame is %+v", f.Frames[0])
	}
}

// The log lines before the panic, a log line that starts like one and a long dump of other goroutines after it
// change nothing.
func TestThePanicIsFoundInTheTail(t *testing.T) {
	useImage(t, generatorImage)
	traceback := readTestdata(t, "windows_nil.stderr")
	tracebackOnly, _ := FromCoreStderr(traceback, 2, time.Second)
	logs := []byte("2026/12/11 08:00:00 [Info] crown: started\r\nsome line mentioning a panic: inside\r\n" +
		"fatal error: remote said no at vpn.secret.example\r\n")
	withLogs, ok := FromCoreStderr(append(logs, traceback...), 2, time.Second)
	if !ok || withLogs.Fields.Kind != KindGoPanic || withLogs.Fields.Panic != tracebackOnly.Fields.Panic ||
		len(withLogs.Fields.Frames) != len(tracebackOnly.Fields.Frames) {
		t.Fatalf("%+v", withLogs)
	}
	// Thousands of goroutines dumped after the panicking one.
	i := bytes.Index(traceback, []byte("\ngoroutine 1 "))
	others := traceback[i:]
	huge := append(append(bytes.Repeat([]byte("log line without a crash\n"), 20_000), traceback[:i]...), bytes.Repeat(others, 300)...)
	long, ok := FromCoreStderr(huge, 2, time.Second)
	if !ok || long.Fields.FaultRelPC != "0xa7343" || len(long.Fields.Frames) != len(tracebackOnly.Fields.Frames) {
		t.Fatalf("%+v", long)
	}
}

// A traceback of another binary (the core was updated before the record was reported) gives a base off the image
// alignment: no frames.
func TestAnotherBinarysTracebackHasNoFrames(t *testing.T) {
	other := generatorImage
	other.goexitRel += 0x40
	useImage(t, other)
	c, ok := FromCoreStderr(readTestdata(t, "windows_nil.stderr"), 2, time.Second)
	if !ok || c.Fields.Frames != nil || c.Fields.FaultRelPC != "" || c.Fields.Kind != KindGoPanic {
		t.Fatalf("%+v", c)
	}
}

// Without the module's base (GOTRACEBACK below crash, or macOS) a crash keeps its kind and text but has no frames.
func TestWithoutTheBaseACoreCrashHasNoFrames(t *testing.T) {
	useImage(t, image{module: "ThroneCore", buildID: generatorImage.buildID})
	c, ok := FromCoreStderr(readTestdata(t, "windows_nil.stderr"), 2, time.Second)
	if !ok || c.Fields.Kind != KindGoPanic || c.Fields.Frames != nil || c.Fields.FaultRelPC != "" || c.Fields.BuildID == "" {
		t.Fatalf("%+v", c)
	}
	useImage(t, generatorImage)
	var plain bytes.Buffer
	for _, line := range strings.Split(string(readTestdata(t, "windows_nil.stderr")), "\n") {
		// GOTRACEBACK=all: no fp, sp, pc.
		if i := strings.Index(line, " fp=0x"); i >= 0 {
			line = line[:i]
		}
		plain.WriteString(line + "\n")
	}
	c, ok = FromCoreStderr(plain.Bytes(), 2, time.Second)
	if !ok || c.Fields.Frames != nil || c.Fields.FaultRelPC != "" {
		t.Fatalf("%+v", c)
	}
}

// TelemetryExitsTest.garbageIsNotATombstone: stderr without a panic is not a crash, no event.
func TestGarbageIsNotACrash(t *testing.T) {
	useImage(t, generatorImage)
	for _, tail := range [][]byte{
		nil,
		{0x0a, 0x7f, 1, 2},
		[]byte("not a tombstone at all\n"),
		[]byte("2026/12/11 08:00:00 [Info] crown: stopped\nexit status 1\n"),
		[]byte("log: the user typed panic: here\n\tpanic: nested only\n"),
	} {
		if c, ok := FromCoreStderr(tail, 1, time.Second); ok {
			t.Fatalf("%q is a crash: %+v", tail, c)
		}
	}
}

var idRe = regexp.MustCompile(`^[0-9a-f]{32}$`)

// TelemetryExitsTest.theIdIsAHashOfProcessPidAndTime: the id is a hash of the record, so the same record sent again
// gives the same id; another record, another id.
func TestTheIdIsAHashOfTheRecord(t *testing.T) {
	useImage(t, generatorImage)
	tail := readTestdata(t, "windows_nil.stderr")
	a, _ := FromCoreStderr(tail, 2, 321*time.Second)
	useNow(t, time.Now().Add(time.Hour)) // reported again after a restart
	again, _ := FromCoreStderr(tail, 2, 321*time.Second)
	if !idRe.MatchString(a.ID) || a.ID != again.ID {
		t.Fatalf("%q, %q", a.ID, again.ID)
	}
	other := []string{}
	for _, c := range []Crash{
		must(FromCoreStderr(tail, 3, 321*time.Second)),
		must(FromCoreStderr(tail, 2, 322*time.Second)),
		must(FromCoreStderr(readTestdata(t, "windows_fatal.stderr"), 2, 321*time.Second)),
	} {
		other = append(other, c.ID)
	}
	for _, id := range other {
		if id == a.ID {
			t.Fatalf("another record has the id %q", id)
		}
	}

	record := `{"v":1,"id":"3f2a1b4c-5d6e-4f70-8a9b-0c1d2e3f4a5b","t":1796212790000,"vn":"1.0.0-pre.3"}`
	n1, err := FromNativeRecord([]byte(record))
	if err != nil {
		t.Fatal(err)
	}
	n2, _ := FromNativeRecord([]byte(record))
	if !idRe.MatchString(n1.ID) || n1.ID != n2.ID || n1.ID == a.ID {
		t.Fatalf("%q, %q", n1.ID, n2.ID)
	}
	for _, changed := range []string{
		strings.Replace(record, "3f2a1b4c", "3f2a1b4d", 1),
		strings.Replace(record, "1796212790000", "1796212790001", 1),
	} {
		if c, _ := FromNativeRecord([]byte(changed)); c.ID == n1.ID {
			t.Fatalf("%s has the id of %s", changed, record)
		}
	}
	// The UUID's spelling does not matter.
	if c, _ := FromNativeRecord([]byte(strings.Replace(record, "3f2a1b4c-5d6e-4f70-8a9b-0c1d2e3f4a5b", "3F2A1B4C5D6E4F708A9B0C1D2E3F4A5B", 1))); c.ID != n1.ID {
		t.Fatal("the same record id spelled otherwise gives another id")
	}
}

func must(c Crash, ok bool) Crash {
	if !ok {
		panic("not a crash")
	}
	return c
}

func TestPanicText(t *testing.T) {
	for line, want := range map[string]string{
		"panic: runtime error: index out of range [3] with length 2":                       "runtime error: index out of range [3] with length 2",
		"panic: runtime error: slice bounds out of range [recovered]":                      "runtime error: slice bounds out of range",
		"panic: runtime error: get https://sub.example.com/a?token=1 failed":               "runtime error: get <url> failed",
		"panic: runtime error: password=hunter2 apiKey=abc":                                "runtime error: password <redacted> apiKey <redacted>",
		"panic: runtime error: open /home/alice/.config/crown/x.json":                      "runtime error: open <path>",
		`panic: runtime error: open C:\Users\alice\config.json`:                            "runtime error: open <path>",
		"panic: runtime error: bad id a1b2c3d4e5f6g7h8i9":                                  "runtime error: bad id <token>",
		"panic: boom [recovered, repanicked]":                                              "boom",
		"panic: seq.Inc: unknown refnum: -2000000000":                                      "<host>: unknown refnum: -2000000000",
		"panic: open /home/alice/.config/crown/x.json: denied":                             "open <path>: denied",
		"panic: interface conversion: interface {} is *tls.Conn, not *net.TCPConn":         "interface conversion: interface {} is *tls.Conn, not *net.TCPConn",
		"panic: interface conversion: main.T is not main.I: missing method M":              "interface conversion: main.T is not main.I: missing method M",
		"panic: interface conversion: interface {} is func(), not map[string]interface {}": "interface conversion: interface {} is func(), not map[string]interface {}",
		"panic: interface conversion: token at vpn.example.com":                            "interface conversion: token <redacted> <host>",
		"panic: (main.T) 0xc000012345":                                                     "(main.T) <addr>",
	} {
		if got := PanicText(line); got != want {
			t.Fatalf("%q: %q, want %q", line, got, want)
		}
	}
	long := "panic: runtime error: " + strings.Repeat("out of range ", 32)
	if got := PanicText(long); utf8.RuneCountInString(got) != 300 {
		t.Fatalf("a runtime error of %d characters", utf8.RuneCountInString(got))
	}
	// Cutting first would leave only nine characters of this token,
	// too short for the redactor to recognize it.
	prefix := "runtime error: " + strings.Repeat("ok ", 92)
	if got := PanicText("panic: " + prefix + "a1b2c3d4e5f6g7h8i9"); got != prefix+"<token>" {
		t.Fatal("runtime panic was cut before redaction")
	}
}

func TestRuntimeErrorPanicRedactedInCoreTraceback(t *testing.T) {
	useImage(t, generatorImage)
	trace := readTestdata(t, "windows_nil.stderr")
	end := bytes.IndexByte(trace, '\n')
	if end < 0 {
		t.Fatal("missing traceback")
	}
	line := "panic: runtime error: https://sub.example.com/a?token=1 password=hunter2 /home/alice/config.json a1b2c3d4e5f6g7h8i9 [recovered]\r"
	c, ok := FromCoreStderr(append([]byte(line), trace[end:]...), 2, time.Second)
	if !ok || c.Fields.Kind != KindGoPanic || len(c.Fields.Frames) == 0 ||
		c.Fields.Panic != "runtime error: <url> password <redacted> <path> <token>" {
		t.Fatal("runtime panic lost its traceback or retained private text")
	}
}

func TestRedact(t *testing.T) {
	for text, want := range map[string]string{
		"get https://sub.example.com/a?token=1 failed":                                          "get <url> failed",
		"user alice@example.com":                                                                "user <email>",
		"id 3F2A1B4C-5D6E-4F70-8A9B-0C1D2E3F4A5B gone":                                          "id <uuid> gone",
		`read C:\Users\alice\Crown\a.db: locked`:                                                "read <path>: locked",
		`share \\nas\crown\x`:                                                                   "share <path>",
		"open /etc/crown/x.json, ~/x and ./y":                                                   "open <path>, <path> and <path>",
		"dial 203.0.113.7:443 and [2001:db8::1]:8443":                                           "dial <ip> and <ip>",
		"bad ptr 0xc000123456":                                                                  "bad ptr <addr>",
		"lookup vpn.secret.example: no such host":                                               "lookup <host>: no such host",
		"unknown refnum: -2000000000 read/write tunnel":                                         "unknown refnum: -2000000000 read/write tunnel",
		"dial tcp 203.0.113.7:443: connect: connection refused":                                 "dial tcp <ip>: connect: connection refused",
		"read tcp 192.168.1.5:51234->203.0.113.7:443: wsarecv":                                  "read tcp <ip>-><ip>: wsarecv",
		"lookup VPN.Example.COM: no such host":                                                  "lookup <host>: no such host",
		"lookup Nl-Ams.MyVpn.Net and сервер.рф":                                                 "lookup <host> and <host>",
		"bad reality key: kLm9rT2x8QvWb4ZsY1nP0aJcH6gFdE3uIoR5tXyVwBs shortId 6ba85179e30d4fc2": "bad reality key <redacted> shortId <redacted>",
		"invalid password hunter2-SuperSecret for user john":                                    "invalid password <redacted> for user john",
		"bad id a1b2c3d4e5f6g7h8i9 in config":                                                   "bad id <token> in config",
		"error:/home/john/.config/crown":                                                        "error:<path>",
		"upstream:2001:db8::1 unreachable":                                                      "upstream:<ip> unreachable",
		"ip:fe80::1":                                                                            "ip:<ip>",
		"outbound vless_example.com":                                                            "outbound <host>",
		"via _sip._tcp.example.com":                                                             "via <host>",
		"short_id: a1b2c3d4":                                                                    "short_id <redacted>",
		"invalid pre_shared_key: abcdefgh":                                                      "invalid pre_shared_key <redacted>",
		"hysteria auth_str mypassword":                                                          "hysteria auth_str <redacted>",
		"bad apiKey=abc":                                                                        "bad apiKey <redacted>",
		"file Users/ivan/x.conf":                                                                "file <path>",
		`bad outbound {"password":"hunter2","short_id":"ab12"}`:                                 `bad outbound {"password <redacted>,"short_id <redacted>}`,
		`"private_key": "hunter2" and password="hunter two"`:                                    `"private_key <redacted> and password <redacted>`,
		"open bob/secret.txt failed":                                                            "open <path> failed",
		`password="hunter2`:                                                                     "password <redacted>",
		`password: "pa\"ss2word"`:                                                               "password <redacted>",
		"password=x'hunter2":                                                                    "password <redacted>",
		"invalid password it'sMine now":                                                         "invalid password <redacted> now",
		`{"password": "a\"b c"}`:                                                                `{"password <redacted>}`,
	} {
		if got := Redact(text); got != want {
			t.Fatalf("%q: %q, want %q", text, got, want)
		}
	}
}

// A line another thread wrote between a function and its location is not sent as the function.
func TestAnInterleavedLineIsNoFunction(t *testing.T) {
	useImage(t, generatorImage)
	tail := strings.Replace(string(readTestdata(t, "windows_nil.stderr")), "main.serve(0x20d17e78ffd0?)", "log: user alice connected", 1)
	c, ok := FromCoreStderr([]byte(tail), 2, time.Second)
	if !ok {
		t.Fatal("not a crash")
	}
	for _, f := range c.Fields.Frames {
		if strings.Contains(f.Function, "alice") {
			t.Fatalf("%+v", c.Fields.Frames)
		}
	}
	if f := c.Fields.Frames[3]; f.RelPC != "0xa7373" || f.Function != "" || f.Offset != nil {
		t.Fatalf("%+v", f)
	}
	checkContract(t, c.Fields)
}

func TestOnlyAGoSymbolIsAFunction(t *testing.T) {
	for name, ok := range map[string]bool{
		"main.(*conn).handle": true, "github.com/sagernet/sing-box/route.(*Router).Start.func1": true,
		"type:.eq.main.T": true, "main.F[...]": true,
		"gopkg.in/yaml%2ev2.(*parser).parse": true,
		"https://u:p@host/x":                 false, "bob@example.com": false, "a=b": false, "log: x": false,
	} {
		if symbolRe.MatchString(name) != ok {
			t.Fatal(name)
		}
	}
}
