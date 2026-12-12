package sender

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"ThroneCore/crown/telemetry/logs"
)

// unzip is the files of a bundle the backend took.
func unzip(t *testing.T, body []byte) map[string]string {
	t.Helper()
	reader, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, f := range reader.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(rc)
		rc.Close()
		files[f.Name] = string(data)
	}
	return files
}

func (e *fixtureEnv) runSchedule(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go e.s.loop(ctx, e.s.attempt)
}

const coreConfig = `{"log":{"level":"info"},"outbounds":[{"type":"vless","tag":"Secret Server","server":"secret-host.example.net",` +
	`"server_port":28443,"uuid":"0d2c7c3e-7a55-4c55-9b1a-1f2e3d4c5b6a"}]}`

// profileConfig is a profile of the client the core never started, as SupportLog.cpp sends it.
const profileConfig = `{"outbounds":[{"type":"shadowsocks","tag":"Home Box","server":"home-box.example.org","server_port":31999,` +
	`"method":"aes-128-gcm","password":"hunter2pass"}]}`

// The button: the log is cleaned of the servers of the client's profiles, of the core's configurations and of the
// subscriptions with their HWIDs, also of a session before the last one and of a subscription deleted since, sent with
// an attempt that starts now, and the call answers with the backend's number.
func TestTheButtonSendsACleanLog(t *testing.T) {
	e := newEnv(t)
	e.s.SetConfigs([]string{coreConfig, ""})
	e.s.SetConfigs([]string{`{"outbounds":[{"type":"direct","tag":"direct"}]}`, ""})
	e.s.SetSubscriptions(subscriptionsOf(ownURL))
	e.s.SetSubscriptions(nil)
	e.runSchedule(t)
	line := "connect Secret Server secret-host.example.net:28443 uuid 0d2c7c3e-7a55-4c55-9b1a-1f2e3d4c5b6a sub " + ownURL +
		" hwid " + testHWID + "\nping Home Box at home-box.example.org:31999 password hunter2pass\n"
	result, err := e.s.SendLog(context.Background(), LogRequest{Reason: "button", Log: []byte(line), Wait: 10 * time.Second,
		Profiles: []string{profileConfig}})
	if err != nil || result.Outcome != LogSent || result.Number != "K7F2" || !uuidForm.MatchString(result.ID) {
		t.Fatal(result, err)
	}
	var bundle *got
	for _, r := range e.b.took() {
		if r.path == "/v1/logs" {
			bundle = &r
		}
	}
	if bundle == nil || bundle.header.Get("Crown-Log-Id") != result.ID {
		t.Fatal(e.b.paths())
	}
	files := unzip(t, bundle.body)
	log := files[logs.LogName]
	if log == "" || !strings.Contains(files[logs.MetaName], `"reason":"button"`) {
		t.Fatal(files)
	}
	for _, secret := range []string{"Secret Server", "secret-host.example.net", "28443", "0d2c7c3e-7a55", "AAAA1111", testHWID,
		"Home Box", "home-box.example.org", "31999", "hunter2pass"} {
		if strings.Contains(log, secret) {
			t.Errorf("the log keeps %q: %s", secret, log)
		}
	}
	if status := e.tm.Status(); status.LogPending {
		t.Fatalf("%+v", status)
	}
}

// The answers of /v1/logs give the outcomes: a refusal is rejected, a 507 waits (queued), telemetry off is unavailable.
func TestTheOutcomesOfALog(t *testing.T) {
	e := newEnv(t)
	e.runSchedule(t)
	e.b.answer("/v1/logs", reply{code: 413, body: fixture(t, "logs.413.json")})
	result, err := e.s.SendLog(context.Background(), LogRequest{Reason: "button", Log: []byte("log\n"), Wait: 10 * time.Second})
	if err != nil || result.Outcome != LogRejected || result.Number != "" {
		t.Fatal(result, err)
	}
	e.b.answer("/v1/logs", reply{code: 507, body: fixture(t, "logs.507.json")})
	result, err = e.s.SendLog(context.Background(), LogRequest{Reason: "crash", CrashID: "c0ffee00-0000-4000-8000-000000000001",
		Log: []byte("log\n"), Wait: 10 * time.Second})
	if err != nil || result.Outcome != LogQueued || !e.tm.Status().LogPending {
		t.Fatal(result, err)
	}
	// Retry-After holds: the next log is queued without an attempt.
	e.s.access.Lock()
	e.s.st.NotBefore = e.c.Now().Add(time.Hour).UnixMilli()
	e.s.access.Unlock()
	before := len(e.b.took())
	result, err = e.s.SendLog(context.Background(), LogRequest{Reason: "button", Log: []byte("log\n"), Wait: 10 * time.Second})
	if err != nil || result.Outcome != LogQueued || len(e.b.took()) != before {
		t.Fatal(result, err)
	}

	setDevice(e.tm, foreignURL)
	e.s.endFarewell()
	if result, err := e.s.SendLog(context.Background(), LogRequest{Reason: "button", Log: []byte("log\n")}); err != nil || result.Outcome != LogUnavailable {
		t.Fatal(result, err)
	}
	if _, err := e.s.SendLog(context.Background(), LogRequest{Reason: "whatever"}); !errors.Is(err, errLogReason) {
		t.Fatal(err)
	}
}

// «Починка»: the archive the client gives back becomes the bundle, cleaned again; a broken one is an error.
func TestARepairArchiveIsSent(t *testing.T) {
	e := newEnv(t)
	e.s.SetConfigs([]string{coreConfig})
	var archive bytes.Buffer
	w := zip.NewWriter(&archive)
	for name, text := range map[string]string{
		"report.json": `{"steps":[]}`, "report.txt": "report", "core.log": "dial Secret Server secret-host.example.net:28443\n", "config.json": coreConfig,
	} {
		f, _ := w.Create(name)
		io.WriteString(f, text)
	}
	w.Close()
	result, err := e.s.SendLog(context.Background(), LogRequest{Reason: "repair", RepairArchive: archive.Bytes()})
	if err != nil || result.Outcome != LogQueued {
		t.Fatal(result, err)
	}
	e.attempt(t)
	var files map[string]string
	for _, r := range e.b.took() {
		if r.path == "/v1/logs" {
			files = unzip(t, r.body)
		}
	}
	if files == nil || files["report.json"] == "" || files["report.txt"] != "" || strings.Contains(files[logs.LogName], "secret-host") ||
		strings.Contains(files[logs.LogName], "Secret Server") ||
		strings.Contains(files["config.json"], "secret-host") || !strings.Contains(files[logs.MetaName], `"reason":"repair"`) {
		t.Fatal(files)
	}
	if _, err := e.s.SendLog(context.Background(), LogRequest{Reason: "repair", RepairArchive: []byte("not a zip")}); !errors.Is(err, logs.ErrArchive) {
		t.Fatal(err)
	}
}

// What the cleaning remembers: every item of the current call, then as many older ones as fit.
func TestRememberKeepsTheCurrentCall(t *testing.T) {
	var many []int
	for i := 1; i <= 70; i++ {
		many = append(many, i)
	}
	if got := remember([]int{100, 101}, many, 64); len(got) != 70 || got[0] != 1 || got[69] != 70 {
		t.Fatal(got)
	}
	if got := remember([]int{1, 2, 3, 4}, []int{3, 0, 5, 5}, 4); !slices.Equal(got, []int{2, 4, 3, 5}) {
		t.Fatal(got)
	}
}
