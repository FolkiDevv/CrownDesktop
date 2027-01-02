package connection

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"

	"golang.org/x/sys/windows"
)

func TestWindowsGrantKey(t *testing.T) {
	w := WindowsInstall{GUI: `C:\Apps\Crown\.\Crown.exe`, SID: "S-1-5-21-1", Base: `C:\Program Files\Throne Core`}
	// Qt seed: c:/apps/crown/crown.exe|S-1-5-21-1
	if w.TaskName() != "Throne Core efddc1da" || w.GrantDir() != `C:\Program Files\Throne Core\efddc1da` {
		t.Fatal("wrong task or grant directory")
	}
	w.GUI = `C:\Apps\Other\Crown.exe`
	if w.TaskName() == "Throne Core efddc1da" {
		t.Fatal("task reused for another installation")
	}
	w.GUI, w.SID = `C:\Apps\Crown\Crown.exe`, "S-1-5-21-2"
	if w.TaskName() == "Throne Core efddc1da" {
		t.Fatal("task reused for another user")
	}
}

// Use inert fixtures under a temporary directory, never the Scheduler or Program Files.
func TestWindowsGrantDisk(t *testing.T) {
	root := t.TempDir()
	w := WindowsInstall{
		GUI:  filepath.Join(root, "Crown.exe"),
		Core: filepath.Join(root, "ThroneCore.exe"),
		SID:  "S-1-5-21-1",
		Base: filepath.Join(root, "protected"),
	}
	sys := diskGrant{tasks: filepath.Join(root, "fixtures")}
	g := WindowsGrant{Install: w, System: sys}
	ctx := context.Background()
	check := func(want GrantStatus, wantErr error) {
		t.Helper()
		got, err := g.Check(ctx)
		if got != want || !errors.Is(err, wantErr) {
			t.Fatalf("got %s, %v, want %s, %v", got, err, want, wantErr)
		}
	}
	write := func(path string, b []byte) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	encode := func(value any) []byte {
		t.Helper()
		b, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	check(GrantMissing, nil)
	blob := base64.RawURLEncoding.EncodeToString(encode(map[string]string{"core": w.Core, "gui": w.GUI}))
	protected := filepath.Join(w.GrantDir(), "ThroneCore.exe")
	task := `<?xml version="1.0" encoding="UTF-16"?>` +
		`<Task xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">` +
		`<Principals><Principal id="Author"><UserId>` + w.SID + `</UserId><LogonType>InteractiveToken</LogonType>` +
		`<RunLevel>HighestAvailable</RunLevel></Principal></Principals><Settings><Enabled>true</Enabled></Settings>` +
		`<Actions Context="Author"><Exec><Command>"` + strings.ReplaceAll(protected, "&", "&amp;") + `"</Command>` +
		`<Arguments>--attach ` + blob + ` $(Arg0)</Arguments></Exec></Actions></Task>`
	for _, wrong := range []string{
		"not XML", strings.Replace(task, w.SID, "S-1-5-21-2", 1),
		strings.Replace(task, "HighestAvailable", "LeastPrivilege", 1),
		strings.Replace(task, "true", "false", 1),
		strings.Replace(task, "</Actions>", "<ComHandler/></Actions>", 1),
		strings.Replace(task, `Context="Author"`, `Context="Other"`, 1),
		strings.Replace(task, "ThroneCore.exe", "wrong.exe", 1),
		strings.Replace(task, blob, base64.RawURLEncoding.EncodeToString(encode(map[string]string{"core": w.Core, "gui": "other"})), 1),
		strings.Replace(task, "$(Arg0)", "$(Arg0) extra", 1),
	} {
		if matchesGrantTask([]byte(wrong), w) {
			t.Fatal("accepted mismatched task definition")
		}
	}
	body := []byte{0xff, 0xfe}
	for _, unit := range utf16.Encode([]rune(task)) {
		body = binary.LittleEndian.AppendUint16(body, unit)
	}
	write(filepath.Join(sys.tasks, w.TaskName()), body)
	check(GrantStale, nil)

	// A mock PE header and a second chunk exercise the only permitted change.
	image := make([]byte, 65537)
	copy(image, "MZ")
	image[60] = 128
	copy(image[128:], "PE\x00\x00")
	image[128+20] = 70
	binary.LittleEndian.PutUint16(image[128+24:], 0x20b)
	image[128+24+68] = 3
	write(w.Core, image)
	st, ok := sys.Stamp(w.Core)
	if !ok {
		t.Fatal("no source stamp")
	}
	rec := map[string]any{"gui": w.GUI, "core": w.Core, "sid": w.SID, "size": st.Size, "mtime": st.MTime}
	record := filepath.Join(w.GrantDir(), "grant.json")
	write(record, encode(rec))
	write(protected, image)
	check(GrantStale, nil)
	image[128+24+68] = 2
	write(protected, image)
	check(GrantUnsupported, ErrUnsupported)
	image[65536] = 1
	write(protected, image)
	check(GrantStale, nil)
	image[65536] = 0
	write(protected, image)

	sourceDLL := filepath.Join(root, "libcronet.dll")
	copyDLL := filepath.Join(w.GrantDir(), "libcronet.dll")
	write(sourceDLL, []byte("first"))
	dll, ok := sys.Stamp(sourceDLL)
	if !ok {
		t.Fatal("no DLL stamp")
	}
	rec["cronet_size"], rec["cronet_mtime"] = dll.Size, dll.MTime
	write(record, encode(rec))
	write(copyDLL, []byte("other"))
	check(GrantStale, nil)
	write(copyDLL, []byte("first"))
	check(GrantUnsupported, ErrUnsupported)
	write(record, []byte(strings.Repeat(" ", grantRecordLimit+100)))
	if b, err := sys.ReadFile(record); err != nil || len(b) != grantRecordLimit+1 {
		t.Fatal("record read was not bounded")
	}
	check(GrantStale, nil)
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if s, err := g.Check(cancelled); s != GrantUnsupported || !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled check did not stop")
	}
}

// Opt in only on a fresh disposable VM. Place the connection test binary as
// Crown.exe in a new directory so os.Executable identifies the actual probe.
func TestWindowsGrantMissingVM(t *testing.T) {
	if os.Getenv("CROWN_TEST_WINDOWS_GRANT_MISSING_VM") != "1" {
		t.Skip("requires an isolated Windows VM without a grant")
	}
	if windows.GetCurrentProcessToken().IsElevated() {
		t.Fatal("requires a non-elevated token")
	}
	if status, err := CheckWindowsGrant(context.Background()); status != GrantMissing || err != nil {
		t.Fatalf("clean VM: %s %v", status, err)
	}
}
