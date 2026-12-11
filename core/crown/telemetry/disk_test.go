package telemetry

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The core writes no telemetry files, elevated or not (PR #63): the queue and the state live in memory, and the client
// stores the state (ExportState / RestoreState). The package has no elevated mode of its own, so the test covers both.

// A whole cycle writes nothing to the working directory, the home, the temporary or the data directories.
func TestTheCoreWritesNothingToDisk(t *testing.T) {
	root := t.TempDir()
	var dirs []string
	for _, name := range []string{"cwd", "home", "tmp", "appdata", "localappdata", "xdg_data", "xdg_config", "xdg_cache", "xdg_state"} {
		dir := filepath.Join(root, name)
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		dirs = append(dirs, dir)
	}
	t.Chdir(dirs[0])
	for i, env := range []string{"HOME", "TMP", "APPDATA", "LOCALAPPDATA", "XDG_DATA_HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME"} {
		t.Setenv(env, dirs[i+1])
	}
	t.Setenv("TEMP", dirs[2])
	t.Setenv("TMPDIR", dirs[2])
	t.Setenv("USERPROFILE", dirs[1])

	tm, c := testTelemetry(true)
	if err := tm.RestoreState(nil); err != nil {
		t.Fatal(err)
	}
	reconcile(tm, own1, foreign)
	tm.Emit("connect_attempt", map[string]any{"outcome": "connected"})
	tm.EmitAt("crash", map[string]any{"kind": "go_panic"}, c.now)
	tm.Record("settings_snapshot", []byte(`{"x":"`+bodyOf(MaxEventBytes)+`"}`))
	tm.Record("subscription_update", []byte(`{"outcome":"ok"}`))
	_, blob, err := tm.ExportState(context.Background(), 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	next, _ := testTelemetry(true)
	if err := next.RestoreState(blob); err != nil {
		t.Fatal(err)
	}
	next.Reject([]string{next.Pending(1, MaxBytes)[0].ID})
	next.Delete([]string{next.Pending(1, MaxBytes)[0].ID})
	next.Status()
	next.Header(1)
	reconcile(next, foreign)

	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) > 0 {
			t.Errorf("%s: %v", filepath.Base(dir), entries)
		}
	}
}

// No code of the package can write a file: no call that creates, opens for writing or removes one.
func TestThePackageHasNoFileWritingCalls(t *testing.T) {
	writing := regexp.MustCompile(`\b(os\.(Create|CreateTemp|WriteFile|OpenFile|Mkdir|MkdirAll|MkdirTemp|Rename|Remove|RemoveAll|Truncate|Symlink|Link)|ioutil\.(WriteFile|TempFile|TempDir))\b`)
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatal(err, files)
	}
	more, _ := filepath.Glob("cmd/*/*.go")
	for _, name := range append(files, more...) {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		source, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if found := writing.FindAll(source, -1); len(found) > 0 {
			t.Errorf("%s writes files: %q", name, found)
		}
	}
}
