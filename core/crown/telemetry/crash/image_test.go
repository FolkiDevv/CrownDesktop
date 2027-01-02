package crash

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"reflect"
	"runtime"
	"testing"
	"time"
)

// crashHelperEnv makes the test binary crash itself, as a core would: TestTheCoreReadsItsOwnCrash runs it.
const crashHelperEnv = "CROWN_CRASH_TEST_HELPER"

func TestMain(m *testing.M) {
	if os.Getenv(crashHelperEnv) == "nil" {
		done := make(chan int)
		go func() { done <- crashHelperDeref(nil) }()
		<-done
	}
	os.Exit(m.Run())
}

type crashHelperConn struct{ peer *string }

//go:noinline
func crashHelperDeref(c *crashHelperConn) int { return len(*c.peer) }

// The whole path on this system: this binary crashes with GOTRACEBACK=crash, and its own image turns the stderr into
// frames relative to its base — the frame of the crashing function at its entry's offset from the base.
func TestTheCoreReadsItsOwnCrash(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), crashHelperEnv+"=nil", "GOTRACEBACK=crash")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err == nil {
		t.Fatal("the helper did not crash")
	}
	c, ok := FromCoreStderr(stderr.Bytes(), cmd.ProcessState.ExitCode(), time.Second)
	if !ok {
		t.Fatalf("not a crash:\n%s", stderr.Bytes())
	}
	if c.Fields.Kind != KindGoPanic || c.Fields.Panic != "runtime error: invalid memory address or nil pointer dereference" {
		t.Fatalf("%+v", c.Fields)
	}
	if c.Fields.BuildID == "" {
		t.Fatal("no build id of the test binary")
	}
	checkContract(t, c.Fields)
	base, ok := moduleBase()
	if !ok {
		if runtime.GOOS == "windows" || runtime.GOOS == "linux" || runtime.GOOS == "darwin" {
			t.Fatal("no module base")
		}
		if c.Fields.Frames != nil {
			t.Fatalf("frames without a base: %+v", c.Fields.Frames)
		}
		return
	}
	entry := uint64(reflect.ValueOf(crashHelperDeref).Pointer() - base)
	frame, found := frameOf(c.Fields, "ThroneCore/crown/telemetry/crash.crashHelperDeref")
	if !found {
		t.Fatalf("no frame of the helper: %+v\n%s", c.Fields.Frames, stderr.Bytes())
	}
	if want := fmt.Sprintf("0x%x", entry+uint64(*frame.Offset)); frame.RelPC != want || c.Fields.FaultRelPC != want {
		t.Fatalf("rel_pc %s, fault_rel_pc %s, want %s", frame.RelPC, c.Fields.FaultRelPC, want)
	}
}

func TestTheBuildIDIsReadFromTheBinary(t *testing.T) {
	head := append([]byte("\x00MZ junk"), []byte("\xff Go build ID: \"abc_DEF-1/ghi=2\"\n \xff")...)
	if got := buildIDIn(head); got != "abc_DEF-1/ghi=2" {
		t.Fatal(got)
	}
	for _, head := range [][]byte{nil, []byte("\xff Go build ID: \"no-slash\"\n"), []byte("\xff Go build ID: \"a/b")} {
		if got := buildIDIn(head); got != "" {
			t.Fatalf("%q: %q", head, got)
		}
	}
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if id := readBuildID(path); !buildIDRe.MatchString(id) {
		t.Fatalf("the test binary's build id %q", id)
	}
	if readBuildID(path+".missing") != "" {
		t.Fatal("a build id of a missing file")
	}
}
