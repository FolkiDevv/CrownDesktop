//go:build crown_vm

package desktop

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Terminate the test process after both writes, before verification and
// commit. No shutdown hook, staged record or in-memory rollback can help.
func TestProfileRepairCrashVM(t *testing.T) {
	if os.Getenv("CROWN_LIBRARY_REPAIR_VM") != "1" || os.Getenv("CROWN_LIBRARY_TEST_VM") != "1" {
		t.Skip("requires isolated library VM")
	}
	if dir := os.Getenv("CROWN_REPAIR_TEST_CHILD"); dir != "" {
		if !filepath.IsAbs(dir) || filepath.Base(dir) != "repair-crash-fixture" {
			t.Fatal("unexpected child directory")
		}
		w := repairFixture(t, dir)
		_, _ = w.source.changeLibraryPort(t.Context(), w.list, 2081, func(step string) {
			if step == "verifying" {
				os.Exit(49)
			}
		})
		t.Fatal("missed interruption point")
	}
	dir := filepath.Join(t.TempDir(), "repair-crash-fixture")
	w := repairFixture(t, dir)
	importText(t, w, libA)
	w.source.DB.Close()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.CommandContext(t.Context(), exe, "-test.run=^TestProfileRepairCrashVM$", "-test.count=1")
	child.Env = append(os.Environ(), "CROWN_REPAIR_TEST_CHILD="+dir)
	var died *exec.ExitError
	if err = child.Run(); !errors.As(err, &died) || died.ExitCode() != 49 {
		t.Fatal("failed to interrupt before commit", err)
	}
	for range 2 {
		reopened := repairFixture(t, dir)
		if reopened.list.port != 2080 || reopened.list.generation != w.list.generation || reopened.list.label != w.list.label {
			t.Fatal("partial repair on reopening")
		}
		reopened.source.DB.Close()
	}
	t.Log("staged port and generation both discarded before first load and second reopen")
}
