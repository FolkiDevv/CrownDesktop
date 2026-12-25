package connection

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
)

// Runner runs one OS tool and returns its stdout. Tests inject a fake; nothing in the tests runs a real tool.
type Runner interface {
	Run(ctx context.Context, name string, args ...string) (string, error)
}

// ExitError is a tool's non-zero exit with its first stderr line.
type ExitError struct {
	Name   string
	Code   int
	Stderr string
}

func (e *ExitError) Error() string {
	return fmt.Sprintf("%s exited with %d: %s", e.Name, e.Code, e.Stderr)
}

// ExecRunner runs tools with an empty environment except PATH and HOME-like keys inherited by exec.
type ExecRunner struct{}

func (ExecRunner) Run(ctx context.Context, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if exitErr, ok := err.(*exec.ExitError); ok {
		line, _, _ := strings.Cut(strings.TrimSpace(stderr.String()), "\n")
		return stdout.String(), &ExitError{Name: name, Code: exitErr.ExitCode(), Stderr: line}
	}
	return stdout.String(), err
}
