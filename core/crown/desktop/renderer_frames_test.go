package desktop

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"ThroneCore/crown/telemetry/crash"
)

const frameTestID = "0123456789abcdef0123456789abcdef"

func frameTestStream(t *testing.T, parts ...string) *rendererStderr {
	t.Helper()
	s := &rendererStderr{buildID: frameTestID, contains: func(pc uint64) bool { return pc >= 1 && pc < 0x1000 }}
	for _, part := range parts {
		if n, err := s.Write([]byte(part)); err != nil || n != len(part) {
			t.Fatal("stderr not drained")
		}
	}
	return s
}

func TestRendererFrameStream(t *testing.T) {
	const prefix = "CROWN_UI_FRAMES_V1 "
	const good = prefix + "1,abc,1\n"
	module := "CrownUI"
	if runtime.GOOS == "windows" {
		module += ".exe"
	}
	for i := 0; i <= len(good); i++ {
		s := frameTestStream(t, good[:i], good[i:])
		f := s.frames()
		if len(f) != 3 || f[0].Module != module || f[0].BuildID != frameTestID ||
			f[0].RelPC != "0x1" || f[1].RelPC != "0xabc" || f[2] != f[0] || s.frames() != nil {
			t.Fatal("fragmented or repeated frames")
		}
	}
	for i, bad := range []string{
		"", "1\n", prefix, prefix + "\n", prefix + "1", prefix + "1\r\n",
		" " + good, good + "\n", good + good, "CANARY\n" + good, good + "CANARY",
		"CROWN_UI_FRAMES_V2 1\n", prefix + "1\x00\n", prefix + "\xff\n",
		prefix + " 1\n", prefix + "1, 2\n", prefix + ",1\n", prefix + "1,,2\n", prefix + "1,\n",
		prefix + "0\n", prefix + "01\n", prefix + "0x1\n", prefix + "+1\n", prefix + "A\n",
		prefix + "1,1000\n", prefix + "1,7fff12345678,2\n", prefix + "fffffffffffffffff\n",
		prefix + strings.Repeat("1,", 30) + "1\n",
	} {
		if frameTestStream(t, bad).frames() != nil {
			t.Fatalf("accepted malformed stream %d", i)
		}
	}
	longest := prefix + strings.Repeat("ffffffffffffffff,", 29) + "ffffffffffffffff\n"
	s := frameTestStream(t, longest)
	s.contains = func(pc uint64) bool { return pc == ^uint64(0) }
	if len(longest) != len(s.buf) || len(s.frames()) != 30 {
		t.Fatal("maximum frame line")
	}
	s = frameTestStream(t, longest, "x", strings.Repeat("x", 1<<16), good)
	if s.frames() != nil || s.n >= 0 || s.buf != [len(s.buf)]byte{} {
		t.Fatal("overflow retained data or accepted a suffix")
	}
	s = frameTestStream(t)
	broken := io.MultiReader(strings.NewReader(good), iotest.ErrReader(io.ErrClosedPipe))
	if _, err := s.ReadFrom(broken); err == nil || s.frames() != nil {
		t.Fatal("accepted interrupted stream")
	}
}

func TestRendererFrameImage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "CrownUI")
	var stdout bytes.Buffer
	cmd := &exec.Cmd{Path: path, Stdout: &stdout, Stderr: os.Stderr}
	if s, _ := captureRendererStderr(cmd); s != nil || cmd.Stderr != io.Discard ||
		cmd.Stdout != &stdout || cmd.WaitDelay <= 0 || cmd.WaitDelay >= time.Second {
		t.Fatal("unreadable image must still isolate stderr with bounded wait")
	}
	if err := os.WriteFile(path, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	before, err := os.Lstat(path)
	if err != nil || !sameRendererImage(path, before) {
		t.Fatal("missing initial identity")
	}
	if err := os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if sameRendererImage(path, before) {
		t.Fatal("replacement accepted")
	}
}

func TestRendererFrameReport(t *testing.T) {
	w, p, q := watchSessionFixture(t)
	defer closeStandOwner(t, w, p)
	w.offerStandCrashes()
	<-q.done
	ctx, started := t.Context(), time.Now().Add(-time.Second)
	u := &ui{child: &child{done: make(chan struct{}), exitCode: 86}, closed: make(chan struct{}), exitReport: true}
	u.stderr = frameTestStream(t, rendererFramePrefix, "abc\n")
	close(u.closed)
	if _, r := w.clientReport(ctx, started, u); r != nil {
		t.Fatal("report before Wait")
	}
	close(u.done)
	folder, r := w.clientReport(ctx, started, u)
	if folder != q || r == nil || r.Source != "native_record" || r.ExitCode != 0 {
		t.Fatal("missing renderer report")
	}
	safe, err := crash.SafeNativeRecord(r.Payload)
	if err != nil || !bytes.Equal(safe, r.Payload) || bytes.Contains(safe, []byte(rendererFramePrefix)) {
		t.Fatal("noncanonical or raw evidence")
	}
	event, err := crash.FromNativeRecord(safe)
	f := event.Fields.Frames
	if err != nil || event.Fields.Abort != "abort" || len(f) != 1 || f[0].BuildID != frameTestID || f[0].RelPC != "0xabc" {
		t.Fatal("missing validated frame")
	}
	u.stderr = frameTestStream(t, rendererFramePrefix, "abc,1000\n")
	_, r = w.clientReport(ctx, started, u)
	checkClientExitRecord(t, r, "abort")
	u.stderr = frameTestStream(t, rendererFramePrefix, "abc\n")
	_, r = w.clientReport(ctx, started, nil)
	checkClientExitRecord(t, r, "coordinator_panic")
	consent := q.consent
	q.consent = context.Background()
	w.finishRenderer(ctx, u, started, true, true)
	q.consent = consent
	w.telemetry.SubscriptionsChanged(nil)
	w.finishRenderer(ctx, u, started, true, true)
	if q.clientDone != nil || consent.Err() == nil {
		t.Fatal("foreign or withdrawn consent")
	}
}
