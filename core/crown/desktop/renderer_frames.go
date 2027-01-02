package desktop

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"time"

	"ThroneCore/crown/telemetry/crash"
)

const rendererFramePrefix = "CROWN_UI_FRAMES_V1 "

var rendererFrameID = regexp.MustCompile(`^[0-9a-f]{16,64}$`)

// A single stderr stream belongs to one cmd. Only the exec copier writes
// to it. Wait joins that copier before child.done publishes the result.
type rendererStderr struct {
	buildID  string
	contains func(uint64) bool
	buf      [len(rendererFramePrefix) + crash.MaxFrames*17]byte // 16 digits and comma or LF
	n        int
}

func captureRendererStderr(cmd *exec.Cmd) (*rendererStderr, os.FileInfo) {
	cmd.Stderr = io.Discard
	// A descendant may retain the write end after CrownUI exits.
	cmd.WaitDelay = 250 * time.Millisecond
	before, err := os.Lstat(cmd.Path)
	if err != nil || !before.Mode().IsRegular() {
		return nil, nil
	}
	image, ok := readRendererImage(cmd.Path)
	// Also compare before Start so Windows resolves the file ID now.
	if !ok || !rendererFrameID.MatchString(image.buildID) || !sameRendererImage(cmd.Path, before) {
		return nil, nil
	}
	s := &rendererStderr{buildID: image.buildID, contains: image.contains}
	cmd.Stderr = s
	return s, before
}

// Reject a replacement during launch. Never reopen the image for its ID
// when the renderer exits, since the installed file may have changed.
func sameRendererImage(path string, before os.FileInfo) bool {
	after, err := os.Lstat(path)
	return err == nil && after.Mode().IsRegular() && os.SameFile(before, after) && before.Size() == after.Size() &&
		before.ModTime().Equal(after.ModTime())
}

// Drain even after rejection. Never keep a suffix of an oversized stream.
func (s *rendererStderr) Write(p []byte) (int, error) {
	if s.n >= 0 {
		if len(p) > len(s.buf)-s.n {
			s.discard()
		} else {
			s.n += copy(s.buf[s.n:], p)
		}
	}
	return len(p), nil
}

// An interrupted pipe copy (including WaitDelay) cannot prove that the
// last byte was the only newline. Hide ReadFrom from the inner io.Copy.
func (s *rendererStderr) ReadFrom(r io.Reader) (int64, error) {
	n, err := io.Copy(struct{ io.Writer }{s}, r)
	if err != nil {
		s.discard()
	}
	return n, err
}

func (s *rendererStderr) discard() {
	clear(s.buf[:])
	s.n = -1
}

func (s *rendererStderr) frames() []crash.Frame {
	if s == nil || s.n <= 0 {
		return nil
	}
	defer s.discard()
	line, ok := bytes.CutPrefix(s.buf[:s.n], []byte(rendererFramePrefix))
	if !ok || s.contains == nil || len(line) == 0 || line[len(line)-1] != '\n' {
		return nil
	}
	module := "CrownUI"
	if runtime.GOOS == "windows" {
		module += ".exe"
	}
	var frames []crash.Frame
	for token := range bytes.SplitSeq(line[:len(line)-1], []byte(",")) {
		if len(token) == 0 || len(token) > 16 || len(frames) == crash.MaxFrames {
			return nil
		}
		offset, err := strconv.ParseUint(string(token), 16, 64)
		if err != nil || offset == 0 || strconv.FormatUint(offset, 16) != string(token) || !s.contains(offset) {
			return nil
		}
		frames = append(frames, crash.Frame{Module: module, RelPC: "0x" + string(token), BuildID: s.buildID})
	}
	return frames
}
