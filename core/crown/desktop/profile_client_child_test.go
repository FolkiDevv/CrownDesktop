package desktop

import (
	"os"
	"os/exec"
	"slices"
	"testing"
)

// Commands, environment and optional guard are values only. Neither a
// renderer nor a pipe is opened by these tests.
func TestStandClientChildEnvironment(t *testing.T) {
	const stream = "--catalog-stream"
	const flag = "CROWN_UI_EXIT_REPORT=1"
	for _, tc := range []struct {
		name                string
		args                []string
		report, guard, want bool
	}{
		{"ordinary", []string{stream}, false, false, false},
		{"ordinary guarded", []string{stream}, false, true, false},
		{"catalog", []string{stream}, true, false, true},
		{"catalog guarded", []string{stream}, true, true, true},
		{"default", nil, true, false, false},
		{"wizard", []string{"--qt-wizard"}, true, false, false},
		{"duplicate", []string{stream, stream}, true, false, false},
		{"extra", []string{stream, "--welcome-guard"}, true, false, false},
		{"suffix", []string{stream + "=1"}, true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := &exec.Cmd{Args: []string{"CrownUI"}, Env: []string{flag, "LANG=C", "crown_ui_exit_report=0", "CROWN_UI_LANG=ru"}}
			args := append([]string{"CrownUI"}, tc.args...)
			var guard *os.File
			var extra []*os.File
			if tc.guard {
				guard = new(os.File)
				extra = []*os.File{guard}
				args = append(args, "--welcome-guard")
			}
			env := []string{"LANG=C", "CROWN_UI_LANG=ru"}
			if tc.want {
				env = append(env, flag)
			}
			enabled := configureRenderer(cmd, guard, tc.report, tc.args)
			if enabled != tc.want || !slices.Equal(cmd.Args, args) || !slices.Equal(cmd.Env, env) || !slices.Equal(cmd.ExtraFiles, extra) || cmd.Stderr != nil {
				t.Fatal("incorrect renderer options")
			}
		})
	}
	var empty exec.Cmd
	if configureRenderer(&empty, nil, false, nil) || empty.Env == nil {
		t.Fatal("empty environment would inherit parent options")
	}
}

func TestStandClientChildExitDelivery(t *testing.T) {
	if (*ui)(nil).rendererPanicked() || (&ui{exitReport: true}).rendererPanicked() {
		t.Fatal("missing renderer")
	}
	for _, report := range []bool{false, true} {
		for _, code := range []int{-1, 0, 1, 2, 3, 86, 101, 342} {
			for _, earlyExit := range []bool{false, true} {
				u := &ui{child: &child{done: make(chan struct{})}, closed: make(chan struct{}), exitReport: report}
				if earlyExit {
					u.exitCode = code
					close(u.done)
					if u.rendererPanicked() {
						t.Fatal("still open")
					}
					close(u.closed)
				} else {
					close(u.closed)
					// Only closing done publishes the sole waiter's result.
					u.exitCode = code
					if u.rendererPanicked() {
						t.Fatal("exit not confirmed")
					}
					close(u.done)
				}
				if u.rendererPanicked() != (report && code == 86) {
					t.Fatalf("opt-in %v code %d early %v", report, code, earlyExit)
				}
			}
		}
	}
}
