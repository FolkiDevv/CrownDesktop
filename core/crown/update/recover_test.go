package update

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// killed is what a crash point panics with: the step stops there, without the work a returning step does after it.
type killed struct{}

// killAt stops the step at its nth crash point from now, as a kill would; 0 never.
func killAt(t *testing.T, n int) {
	t.Helper()
	count := 0
	crashPoint = func() {
		count++
		if count == n {
			panic(killed{})
		}
	}
	t.Cleanup(func() { crashPoint = func() {} })
}

// survives runs f and reports whether it ran to its end, false when a crash point stopped it.
func survives(f func()) (finished bool) {
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(killed); !ok {
				panic(r)
			}
			finished = false
		}
	}()
	f()
	return true
}

// noSync skips flushing to disk in tests that run the step thousands of times: no test can see it.
func noSync(t *testing.T) {
	syncFile = func(*os.File) error { return nil }
	t.Cleanup(func() { syncFile = (*os.File).Sync })
}

// noHardLinks makes the step run as on a file system without hard links: it moves each old name aside.
func noHardLinks(t *testing.T) {
	hardLink = func(string, string) error { return errors.ErrUnsupported }
	t.Cleanup(func() { hardLink = linkName })
}

// noSwap makes the step run as on a file system that cannot swap two names: it renames twice.
func noSwap(t *testing.T) {
	exchange = func(string, string) error { return errors.ErrUnsupported }
	t.Cleanup(func() { exchange = swapNames })
}

// hardLinksWork and swapWorks: the platform the tests run on has them (Linux and macOS); without them the step falls
// back to moving aside and renaming twice.
func hardLinksWork(t *testing.T) bool {
	t.Helper()
	dir := t.TempDir()
	name := filepath.Join(dir, "a")
	if err := os.WriteFile(name, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return linkName(name, filepath.Join(dir, "b")) == nil
}

func swapWorks(t *testing.T) bool {
	t.Helper()
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{"a/x": "", "b/": ""})
	return swapNames(filepath.Join(dir, "a"), filepath.Join(dir, "b")) == nil
}

// linkModes runs f with hard links, where the platform has them, and without, as on a file system that has none.
// atomic is set when every file and link the update replaces with a file or a link must stay at its name throughout.
func linkModes(t *testing.T, f func(t *testing.T, atomic bool)) {
	t.Run("hard links", func(t *testing.T) { f(t, hardLinksWork(t)) })
	t.Run("no hard links", func(t *testing.T) {
		noHardLinks(t)
		f(t, false)
	})
	// Every second link fails: some names have a second name in old/, others moved there.
	t.Run("some hard links", func(t *testing.T) {
		calls := 0
		hardLink = func(name, second string) error {
			calls++
			if calls%2 == 0 {
				return errors.ErrUnsupported
			}
			return linkName(name, second)
		}
		t.Cleanup(func() { hardLink = linkName })
		f(t, false)
	})
}

// swapModes runs f with the swap of two bundles, where the platform has it, and with two renames. atomic is set when
// a whole bundle must be at its name throughout.
func swapModes(t *testing.T, f func(t *testing.T, atomic bool)) {
	t.Run("swap", func(t *testing.T) { f(t, swapWorks(t)) })
	t.Run("two renames", func(t *testing.T) {
		noSwap(t)
		f(t, false)
	})
}

// withoutStages is a snapshot of the installation without the stages and probes a step leaves at its top.
func withoutStages(tree map[string]string) map[string]string {
	result := map[string]string{}
	for name, content := range tree {
		if !strings.HasPrefix(name, ".crown-update-") {
			result[name] = content
		}
	}
	return result
}

// snapshotOrNone is snapshot, or nil when nothing is at root.
func snapshotOrNone(t *testing.T, root string) map[string]string {
	t.Helper()
	if _, err := os.Lstat(root); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return snapshot(t, root)
}

func equalTrees(a, b map[string]string) bool {
	return a != nil && b != nil && len(diffTree(a, b)) == 0
}

// killInstall is a Linux installation with a name of every kind an update replaces: files, links, a folder where the
// archive has a file and a file where it has a folder.
func killInstall(t *testing.T) string {
	t.Helper()
	target := linuxInstall(t)
	writeTree(t, target, map[string]string{
		"share/old.txt": "old share",
		"docs":          "old docs file",
		"crown.sh":      "old script",
	})
	if err := os.Symlink("Crown", filepath.Join(target, "run")); err != nil {
		t.Fatal(err)
	}
	return target
}

func killArchive(t *testing.T) (string, string) {
	t.Helper()
	return writeArchive(t,
		exe("Crown/Crown", "new crown"),
		exe("Crown/ThroneCore", "new core"),
		file("Crown/config/crown.db", "not installed"),
		link("Crown/crown.sh", "Crown"),
		file("Crown/docs/readme", "new docs"),
		link("Crown/run", "ThroneCore"),
		file("Crown/share", "share is a file now"),
		file("Crown/usr/lib/libnew.so", "new lib"),
		file("Crown/usr/new/deep/x", "new folder"),
		file("Crown/usr/plugins/platforms/a.so", "new plugin"),
		link("Crown/usr/lib/libalias.so", "libnew.so"),
		dir("Crown/usr/empty/"),
		// Last: every file is in place before this folder is made.
		dir("Crown/zz/"),
	)
}

// TestRecoverLinuxAfterAKillAtEveryStep kills the step at each of its steps, then kills the recovery at each of its own,
// again and again, and lets it finish: the installation is the old one, or the new one when every name of the update
// was in place. With hard links, no file or link that a file or a link replaces is ever missing (#182).
func TestRecoverLinuxAfterAKillAtEveryStep(t *testing.T) {
	needSymlinks(t)
	noSync(t)
	linkModes(t, func(t *testing.T, atomic bool) {
		archive, sum := killArchive(t)
		install := func(target string) func() {
			return func() { Install("linux-x64", archive, sum, target) }
		}
		target := killInstall(t)
		before := snapshot(t, target)
		if err := Install("linux-x64", archive, sum, target); err != nil {
			t.Fatal(err)
		}
		after := snapshot(t, target)
		// The files and links the update replaces with a file or a link: Crown, ThroneCore, crown.sh, run and a.so.
		var kept []string
		for name, content := range before {
			if updated, ok := after[name]; ok && updated != content && !strings.HasSuffix(name, "/") {
				kept = append(kept, name)
			}
		}
		if len(kept) != 5 {
			t.Fatalf("kept names %v", kept)
		}
		// A kill at step n of the step.
		killedAt := func(n int) string {
			target := killInstall(t)
			killAt(t, n)
			if survives(install(target)) {
				t.Fatalf("the step ran to its end with a kill at %d", n)
			}
			killAt(t, 0)
			return target
		}
		kills, missing := 0, 0
		for n := 1; ; n++ {
			target := killInstall(t)
			killAt(t, n)
			if survives(install(target)) {
				break
			}
			kills++
			killAt(t, 0)
			left := withoutStages(snapshot(t, target))
			for _, name := range kept {
				content, ok := left[name]
				switch {
				case !ok:
					missing++
					if atomic {
						t.Fatalf("kill %d: %s is missing", n, name)
					}
				case content != before[name] && content != after[name]:
					t.Fatalf("kill %d: %s is %q", n, name, content)
				}
			}
			want := before
			if equalTrees(left, after) {
				want = after
			}
			// Recovery run once, to its end.
			changed, err := Recover("linux-x64", target)
			if err != nil {
				t.Fatalf("kill %d: %v", n, err)
			}
			if problems := diffTree(snapshot(t, target), want); len(problems) > 0 {
				t.Fatalf("kill %d, then recovery:\n%s", n, strings.Join(problems, "\n"))
			}
			if changed != !equalTrees(left, want) {
				t.Fatalf("kill %d: recovery says changed=%v", n, changed)
			}
			// Recovery killed at its step m, five times over, then run to its end.
			for m := 1; ; m++ {
				target := killedAt(n)
				finished := false
				for i := 0; i < 5 && !finished; i++ {
					killAt(t, m)
					finished = survives(func() { Recover("linux-x64", target) })
				}
				killAt(t, 0)
				if _, err := Recover("linux-x64", target); err != nil {
					t.Fatalf("kill %d, recovery killed at %d: %v", n, m, err)
				}
				if problems := diffTree(snapshot(t, target), want); len(problems) > 0 {
					t.Fatalf("kill %d, recovery killed at %d:\n%s", n, m, strings.Join(problems, "\n"))
				}
				if finished {
					break
				}
			}
		}
		if kills < 30 {
			t.Fatalf("only %d points to kill the step at", kills)
		}
		// Without hard links the old name moves aside first: the test sees the moment it is missing.
		if !atomic && missing == 0 {
			t.Fatal("no kill left a name missing without hard links")
		}
	})
}

// TestRecoverLinuxStageOfPreview1 is the stage of the step of Crown 1.0.0-pre.1: new/ and old/ only. What moved aside
// comes back; the names the update added stay.
func TestRecoverLinuxStageOfPreview1(t *testing.T) {
	needSymlinks(t)
	noSync(t)
	archive, sum := killArchive(t)
	target := killInstall(t)
	before := snapshot(t, target)
	if err := Install("linux-x64", archive, sum, target); err != nil {
		t.Fatal(err)
	}
	after := snapshot(t, target)
	for n := 1; ; n++ {
		target := killInstall(t)
		killAt(t, n)
		if survives(func() { Install("linux-x64", archive, sum, target) }) {
			break
		}
		killAt(t, 0)
		stages, _ := filepath.Glob(filepath.Join(target, ".crown-update-[0-9]*"))
		for _, stage := range stages {
			for _, name := range []string{stageAdded, stageLock} {
				os.RemoveAll(filepath.Join(stage, name))
			}
		}
		left := withoutStages(snapshot(t, target))
		if _, err := Recover("linux-x64", target); err != nil {
			t.Fatalf("kill %d: %v", n, err)
		}
		got := snapshot(t, target)
		if equalTrees(left, after) {
			if problems := diffTree(got, after); len(problems) > 0 {
				t.Fatalf("kill %d:\n%s", n, strings.Join(problems, "\n"))
			}
			continue
		}
		for name, content := range got {
			if old, ok := before[name]; ok && old != content && !strings.HasSuffix(name, "/") {
				t.Fatalf("kill %d: %s is %q, not the old %q", n, name, content, old)
			}
			if _, ok := before[name]; !ok && after[name] != content {
				t.Fatalf("kill %d: %s is %q, neither old nor the update's", n, name, content)
			}
		}
		for name := range before {
			if _, ok := got[name]; !ok {
				t.Fatalf("kill %d: %s is gone", n, name)
			}
		}
	}
}

// TestRecoverMacAfterAKillAtEveryStep: the same for the swap of a bundle. With the swap there is a whole bundle at its
// name at every kill (#182); with two renames, between them the bundle is not there at all.
func TestRecoverMacAfterAKillAtEveryStep(t *testing.T) {
	noSync(t)
	swapModes(t, func(t *testing.T, atomic bool) {
		archive, sum := macArchive(t)
		target := macInstall(t)
		before := snapshot(t, target)
		if err := Install("macos-arm64", archive, sum, target); err != nil {
			t.Fatal(err)
		}
		after := snapshot(t, target)
		check := func(what, target string, want map[string]string) {
			t.Helper()
			if problems := diffTree(snapshotOrNone(t, target), want); len(problems) > 0 {
				t.Fatalf("%s:\n%s", what, strings.Join(problems, "\n"))
			}
			entries, err := os.ReadDir(filepath.Dir(target))
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 1 || entries[0].Name() != "Crown.app" {
				t.Fatalf("%s: the Applications folder has %v", what, entries)
			}
		}
		kills, missing := 0, 0
		for n := 1; ; n++ {
			target := macInstall(t)
			killAt(t, n)
			if survives(func() { Install("macos-arm64", archive, sum, target) }) {
				break
			}
			kills++
			killAt(t, 0)
			left := snapshotOrNone(t, target)
			switch {
			case left == nil:
				missing++
				if atomic {
					t.Fatalf("kill %d: no bundle", n)
				}
			case !equalTrees(left, before) && !equalTrees(left, after):
				t.Fatalf("kill %d: the bundle is neither the old one nor the update", n)
			}
			want := before
			if equalTrees(left, after) {
				want = after
			}
			changed, err := Recover("macos-arm64", target)
			if err != nil {
				t.Fatalf("kill %d: %v", n, err)
			}
			check(fmt.Sprintf("kill %d", n), target, want)
			if changed != !equalTrees(left, want) {
				t.Fatalf("kill %d: recovery says changed=%v", n, changed)
			}
			for m := 1; ; m++ {
				target := macInstall(t)
				killAt(t, n)
				survives(func() { Install("macos-arm64", archive, sum, target) })
				finished := false
				for i := 0; i < 5 && !finished; i++ {
					killAt(t, m)
					finished = survives(func() { Recover("macos-arm64", target) })
				}
				killAt(t, 0)
				if _, err := Recover("macos-arm64", target); err != nil {
					t.Fatalf("kill %d, recovery killed at %d: %v", n, m, err)
				}
				check(fmt.Sprintf("kill %d, recovery killed at %d", n, m), target, want)
				if finished {
					break
				}
			}
		}
		if kills < 6 {
			t.Fatalf("only %d points to kill the step at", kills)
		}
		if !atomic && missing == 0 {
			t.Fatal("no kill left the bundle missing with two renames")
		}
	})
}

// TestRecoverAfterDamage: a step whose putting back failed left its stage; the next start puts the old files back.
func TestRecoverAfterDamage(t *testing.T) {
	needSymlinks(t)
	linkModes(t, func(t *testing.T, _ bool) {
		archive, sum := killArchive(t)
		target := killInstall(t)
		before := snapshot(t, target)
		failRename(t, 4, true)
		err := Install("linux-x64", archive, sum, target)
		rename = os.Rename
		var damaged *DamagedError
		if !errors.As(err, &damaged) {
			t.Fatalf("got %v, want DamagedError", err)
		}
		var out bytes.Buffer
		if code := RunRecover([]string{"linux-x64", target}, &out); code != RecoverRestored {
			t.Fatalf("exit %d: %s", code, out.String())
		}
		sameTree(t, snapshot(t, target), before)
		if code := RunRecover([]string{"linux-x64", target}, &out); code != RecoverOK {
			t.Fatalf("second run: exit %d: %s", code, out.String())
		}
	})

	// The bundle as well, renamed twice: a swap only fails as a whole.
	noSwap(t)
	var damaged *DamagedError
	var out bytes.Buffer
	macArchivePath, macSum := macArchive(t)
	bundle := macInstall(t)
	before := snapshot(t, bundle)
	failRename(t, 2, true)
	if err := Install("macos-arm64", macArchivePath, macSum, bundle); !errors.As(err, &damaged) {
		t.Fatalf("got %v, want DamagedError", err)
	}
	rename = os.Rename
	if code := RunRecover([]string{"macos-arm64", bundle}, &out); code != RecoverRestored {
		t.Fatalf("exit %d: %s", code, out.String())
	}
	sameTree(t, snapshot(t, bundle), before)
}

// TestRecoverWhenPuttingBackFails: the stage stays, and a later run with the rename working finishes the job.
func TestRecoverWhenPuttingBackFails(t *testing.T) {
	needSymlinks(t)
	archive, sum := killArchive(t)
	target := killInstall(t)
	before := snapshot(t, target)
	killAt(t, 30)
	if survives(func() { Install("linux-x64", archive, sum, target) }) {
		t.Fatal("not killed")
	}
	killAt(t, 0)
	failRename(t, 1, true)
	var out bytes.Buffer
	if code := RunRecover([]string{"linux-x64", target}, &out); code != RecoverDamaged {
		t.Fatalf("exit %d: %s", code, out.String())
	}
	if !strings.Contains(out.String(), ".crown-update-") {
		t.Fatalf("does not say where the old files are: %s", out.String())
	}
	rename = os.Rename
	if _, err := Recover("linux-x64", target); err != nil {
		t.Fatal(err)
	}
	sameTree(t, snapshot(t, target), before)
}

// stageWith makes a stage by hand: new/ with a file, so the step looks unfinished, and old/.
func stageWith(t *testing.T, target string, added ...string) string {
	t.Helper()
	stage := filepath.Join(target, ".crown-update-41")
	writeTree(t, stage, map[string]string{"new/pending": "new", "old/": ""})
	var lines strings.Builder
	for _, name := range added {
		lines.WriteString(strconv.Quote(name) + "\n")
	}
	if err := os.WriteFile(filepath.Join(stage, stageAdded), []byte(lines.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	return stage
}

// TestRecoverStaysInside: recovery follows no link, touches no name it does not give, and never config/ or update/.
func TestRecoverStaysInside(t *testing.T) {
	needSymlinks(t)
	outside := filepath.Join(t.TempDir(), "outside")
	writeTree(t, outside, map[string]string{
		"x":            "precious",
		"old/Crown":    "planted",
		"new/pending":  "planted",
		"keep/old.txt": "precious",
	})
	untouched := snapshot(t, outside)

	// A stage, a trash folder and a probe that are links; names a step does not give.
	target := linuxInstall(t)
	for _, name := range []string{".crown-update-5", ".crown-update-trash-6"} {
		if err := os.Symlink(outside, filepath.Join(target, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(outside, "x"), filepath.Join(target, ".crown-update-probe-7")); err != nil {
		t.Fatal(err)
	}
	writeTree(t, target, map[string]string{".crown-update-abc/old/Crown": "not a stage", ".crown-update-1x/": ""})
	before := snapshot(t, target)
	if changed, err := Recover("linux-x64", target); changed || err == nil {
		t.Fatalf("changed=%v, err=%v", changed, err)
	}
	sameTree(t, snapshot(t, target), before)
	sameTree(t, snapshot(t, outside), untouched)

	// old/ is a link out of the installation.
	target = linuxInstall(t)
	stage := stageWith(t, target)
	os.Remove(filepath.Join(stage, "old"))
	if err := os.Symlink(filepath.Join(outside, "old"), filepath.Join(stage, "old")); err != nil {
		t.Fatal(err)
	}
	before = snapshot(t, target)
	var damaged *DamagedError
	if _, err := Recover("linux-x64", target); !errors.As(err, &damaged) {
		t.Fatalf("got %v, want DamagedError", err)
	}
	os.Remove(filepath.Join(stage, stageLock))
	sameTree(t, snapshot(t, target), before)
	sameTree(t, snapshot(t, outside), untouched)

	// Added names out of the installation, under a link, in config/ and update/, or garbled.
	target = linuxInstall(t)
	if err := os.Symlink(outside, filepath.Join(target, "data")); err != nil {
		t.Fatal(err)
	}
	stageWith(t, target, "config/crown.db", "update/Crown-linux-x64.zip", "../outside/x", "data/x", "/etc/passwd", "a/../notes.txt")
	f, _ := os.OpenFile(filepath.Join(target, ".crown-update-41", stageAdded), os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString("\"notes.txt\n\"Crown")
	f.Close()
	before = withoutStages(snapshot(t, target))
	if _, err := Recover("linux-x64", target); err != nil {
		t.Fatal(err)
	}
	sameTree(t, snapshot(t, target), before)
	sameTree(t, snapshot(t, outside), untouched)

	// A planted old/config does not come back over the user's data.
	target = linuxInstall(t)
	stage = stageWith(t, target)
	writeTree(t, stage, map[string]string{"old/config/crown.db": "planted"})
	before = snapshot(t, target)
	if _, err := Recover("linux-x64", target); !errors.As(err, &damaged) {
		t.Fatalf("got %v, want DamagedError", err)
	}
	if data, _ := os.ReadFile(filepath.Join(target, "config", "crown.db")); string(data) != "user data" {
		t.Fatalf("config/crown.db is %q", data)
	}
}

// TestRecoverLeavesAStageInUse: a stage whose lock another step holds is that step's.
func TestRecoverLeavesAStageInUse(t *testing.T) {
	needSymlinks(t)
	target := linuxInstall(t)
	stage := stageWith(t, target)
	writeTree(t, stage, map[string]string{"old/Crown": "moved aside"})
	if err := os.Remove(filepath.Join(target, "Crown")); err != nil {
		t.Fatal(err)
	}
	unlock, err := lockStage(stage)
	if err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, target)
	if _, err := Recover("linux-x64", target); !errors.Is(err, errStageBusy) {
		t.Fatalf("got %v, want errStageBusy", err)
	}
	sameTree(t, snapshot(t, target), before)
	unlock()
	if changed, err := Recover("linux-x64", target); !changed || err != nil {
		t.Fatalf("changed=%v, err=%v", changed, err)
	}
	if data, _ := os.ReadFile(filepath.Join(target, "Crown")); string(data) != "moved aside" {
		t.Fatalf("Crown is %q", data)
	}
}

// TestRecoverRemovesLeftovers: probes, trash and the stage of a step killed before it changed anything.
func TestRecoverRemovesLeftovers(t *testing.T) {
	target := linuxInstall(t)
	before := snapshot(t, target)
	writeTree(t, target, map[string]string{
		".crown-update-probe-12":            "",
		".crown-update-trash-13/old/Crown":  "old",
		".crown-update-14/new/Crown":        "half",
		".crown-update-14/new/usr/lib/a.so": "",
	})
	var out bytes.Buffer
	if code := RunRecover([]string{"linux-x64", target}, &out); code != RecoverOK {
		t.Fatalf("exit %d: %s", code, out.String())
	}
	sameTree(t, snapshot(t, target), before)

	// A probe in a bundle would break its seal.
	bundle := macInstall(t)
	before = snapshot(t, bundle)
	writeTree(t, bundle, map[string]string{".crown-update-probe-3": ""})
	writeTree(t, filepath.Dir(bundle), map[string]string{".Crown-update-trash-4/old.app/x": "", ".Crown-update-5/new.app/x": ""})
	if code := RunRecover([]string{"macos-arm64", bundle}, &out); code != RecoverOK {
		t.Fatalf("exit %d: %s", code, out.String())
	}
	sameTree(t, snapshot(t, bundle), before)
	if entries, _ := os.ReadDir(filepath.Dir(bundle)); len(entries) != 1 {
		t.Fatalf("the Applications folder has %v", entries)
	}
}

// TestRecoverLeavesAnotherBundlesStage: two bundles in one folder; a stage that holds both bundles stays.
func TestRecoverLeavesAnotherBundlesStage(t *testing.T) {
	bundle := macInstall(t)
	stage := filepath.Join(filepath.Dir(bundle), ".Crown-update-8")
	writeTree(t, stage, map[string]string{"old.app/Contents/Info.plist": "other old", "new.app/Contents/Info.plist": "other new"})
	before := snapshot(t, filepath.Dir(bundle))
	if changed, err := Recover("macos-arm64", bundle); changed || err == nil {
		t.Fatalf("changed=%v, err=%v", changed, err)
	}
	os.Remove(filepath.Join(stage, stageLock))
	sameTree(t, snapshot(t, filepath.Dir(bundle)), before)
}

func TestRunRecoverArguments(t *testing.T) {
	var out bytes.Buffer
	for _, args := range [][]string{{"linux-x64"}, {"windows-x64", "/x"}, {"linux-x64", "relative"}, {"macos-arm64", "/Applications/Crown"}} {
		out.Reset()
		if code := RunRecover(args, &out); code != RecoverFailed {
			t.Fatalf("%v: exit %d", args, code)
		}
	}
	if code := RunRecover([]string{"linux-x64", linuxInstall(t)}, &out); code != RecoverOK {
		t.Fatalf("exit %d: %s", code, out.String())
	}
}

func TestInstallRejectsControlCharacters(t *testing.T) {
	archive, sum := writeArchive(t,
		exe("Crown/Crown", "new crown"),
		exe("Crown/ThroneCore", "new core"),
		file("Crown/x\nconfig/crown.db", "a name that would read as two"),
	)
	target := linuxInstall(t)
	before := snapshot(t, target)
	if err := Install("linux-x64", archive, sum, target); err == nil {
		t.Fatal("installed a name with a line break")
	}
	sameTree(t, snapshot(t, target), before)
}

// TestRecoverAfterAKillWhileRollingBack: a rename fails, the step rolls back, and a kill stops the rollback at any of its
// steps; recovery finishes it.
func TestRecoverAfterAKillWhileRollingBack(t *testing.T) {
	needSymlinks(t)
	noSync(t)
	archive, sum := killArchive(t)
	target := killInstall(t)
	before := snapshot(t, target)
	linkModes(t, func(t *testing.T, _ bool) {
		// The renames of the step; the removal of its stage is not one of them.
		renames := 0
		rename = func(from, to string) error {
			renames++
			return os.Rename(from, to)
		}
		if err := Install("linux-x64", archive, sum, killInstall(t)); err != nil {
			t.Fatal(err)
		}
		rename = os.Rename
		runs := 0
		for k := 1; k <= renames; k++ {
			for n := 1; ; n++ {
				target := killInstall(t)
				failRename(t, k, false)
				killAt(t, n)
				var err error
				if survives(func() { err = Install("linux-x64", archive, sum, target) }) {
					if err == nil {
						t.Fatalf("rename %d failed, yet installed", k)
					}
					break
				}
				runs++
				rename = os.Rename
				killAt(t, 0)
				if _, err := Recover("linux-x64", target); err != nil {
					t.Fatalf("rename %d failed, kill %d: %v", k, n, err)
				}
				if problems := diffTree(snapshot(t, target), before); len(problems) > 0 {
					t.Fatalf("rename %d failed, kill %d:\n%s", k, n, strings.Join(problems, "\n"))
				}
			}
		}
		if renames < 10 || runs < 100 {
			t.Fatalf("only %d renames, %d runs", renames, runs)
		}
	})
}

// TestInstallWaitsForRecovery: while an earlier step's stage is there, no new step runs; Recover would roll that stage
// back over the new files.
func TestInstallWaitsForRecovery(t *testing.T) {
	needSymlinks(t)
	archive, sum := killArchive(t)
	target := killInstall(t)
	before := snapshot(t, target)
	failRename(t, 4, true)
	if err := Install("linux-x64", archive, sum, target); exitCode(err) != InstallDamaged {
		t.Fatalf("got %v, want DamagedError", err)
	}
	rename = os.Rename
	left := snapshot(t, target)
	// Crown says to restart, not to unpack the archive by hand.
	var out bytes.Buffer
	if code := RunInstall([]string{"linux-x64", archive, sum, target}, &out); code != InstallDamaged {
		t.Fatalf("installed over the stage of an earlier step: exit %d: %s", code, out.String())
	}
	sameTree(t, snapshot(t, target), left)
	if _, err := Recover("linux-x64", target); err != nil {
		t.Fatal(err)
	}
	sameTree(t, snapshot(t, target), before)
	if err := Install("linux-x64", archive, sum, target); err != nil {
		t.Fatal(err)
	}
}

// TestRecoverLeavesStagesOthersCanWrite: in an installation folder others may write, a stage someone else made, or
// may write into, neither comes back over the installation nor keeps updates out.
func TestRecoverLeavesStagesOthersCanWrite(t *testing.T) {
	needSymlinks(t)
	target := linuxInstall(t)
	stage := stageWith(t, target)
	writeTree(t, stage, map[string]string{"old/Crown": "planted"})
	for _, name := range []string{stage, filepath.Join(stage, "old")} {
		if err := os.Chmod(name, 0o777); err != nil {
			t.Fatal(err)
		}
	}
	before := snapshot(t, target)
	if changed, err := Recover("linux-x64", target); changed || err == nil {
		t.Fatalf("changed=%v, err=%v", changed, err)
	}
	sameTree(t, snapshot(t, target), before)

	// A planted old/ alone, in a stage of this user's.
	if err := os.Chmod(stage, 0o700); err != nil {
		t.Fatal(err)
	}
	var damaged *DamagedError
	if _, err := Recover("linux-x64", target); !errors.As(err, &damaged) {
		t.Fatalf("got %v, want DamagedError", err)
	}
	os.Remove(filepath.Join(stage, stageLock))
	sameTree(t, snapshot(t, target), before)

	// Nor does it keep the update out.
	if err := os.Chmod(stage, 0o777); err != nil {
		t.Fatal(err)
	}
	archive, sum := killArchive(t)
	if err := Install("linux-x64", archive, sum, target); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(target, "Crown")); string(data) != "new crown" {
		t.Fatalf("Crown is %q", data)
	}
}

// TestRecoverRestartsOnce: a rollback whose stage could not be removed (killed, or the removal failed) leaves nothing to
// put back; the next run says so, and Crown does not restart again.
func TestRecoverRestartsOnce(t *testing.T) {
	needSymlinks(t)
	noSync(t)
	archive, sum := killArchive(t)
	target := killInstall(t)
	before := snapshot(t, target)
	seen := false
	for m := 1; ; m++ {
		target := killInstall(t)
		killAt(t, 30)
		if survives(func() { Install("linux-x64", archive, sum, target) }) {
			t.Fatal("not killed")
		}
		killAt(t, m)
		if survives(func() { Recover("linux-x64", target) }) {
			break
		}
		killAt(t, 0)
		stages, _ := filepath.Glob(filepath.Join(target, ".crown-update-[0-9]*"))
		if len(stages) != 1 || !equalTrees(withoutStages(snapshot(t, target)), before) {
			continue
		}
		// Everything is back and the stage is still there.
		seen = true
		var out bytes.Buffer
		if code := RunRecover([]string{"linux-x64", target}, &out); code != RecoverOK {
			t.Fatalf("recovery killed at %d, run again: exit %d: %s", m, code, out.String())
		}
		sameTree(t, snapshot(t, target), before)
	}
	if !seen {
		t.Fatal("no kill left the old files back with the stage still there")
	}
}
