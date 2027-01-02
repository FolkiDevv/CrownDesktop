package update

import (
	"context"
	"encoding/binary"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"
)

// rehearsalHost skips a test the process may not run: a rehearsal refuses privileges.
func rehearsalHost(t *testing.T) {
	t.Helper()
	if rehearsalPrivileged() {
		t.Skip("a rehearsal refuses to run with privileges")
	}
}

func peProgram(tag string) string {
	head := make([]byte, 0x80)
	copy(head, "MZ")
	binary.LittleEndian.PutUint32(head[0x3c:], 0x40)
	copy(head[0x40:], "PE\x00\x00")
	binary.LittleEndian.PutUint16(head[0x44:], 0x8664)
	return string(head) + tag
}

func elfProgram(tag string) string {
	head := make([]byte, 64)
	copy(head, "\x7fELF")
	head[4], head[5], head[6] = 2, 1, 1
	binary.LittleEndian.PutUint16(head[18:], 0x3e)
	return string(head) + tag
}

func machoProgram(tag string) string {
	head := make([]byte, 32)
	binary.LittleEndian.PutUint32(head, 0xfeedfacf)
	binary.LittleEndian.PutUint32(head[4:], 0x0100000c)
	return string(head) + tag
}

// rehearsalFixture builds packages of a platform.
type rehearsalFixture struct {
	platform, root, bin, res, suffix string
	program                          func(string) string
}

func fixtureOf(platform string) rehearsalFixture {
	switch platform {
	case "windows-x64":
		return rehearsalFixture{platform, "Crown", "Crown/", "Crown/", ".exe", peProgram}
	case "linux-x64":
		return rehearsalFixture{platform, "Crown", "Crown/", "Crown/", "", elfProgram}
	default:
		return rehearsalFixture{platform, "Crown.app", "Crown.app/Contents/MacOS/", "Crown.app/Contents/Resources/", "",
			machoProgram}
	}
}

func plistOf(id string) string {
	return "<?xml version=\"1.0\"?>\n<plist version=\"1.0\">\n<dict>\n\t<key>CFBundleExecutable</key>\n\t<string>Crown</string>\n" +
		"\t<key>CFBundleIdentifier</key>\n\t<string>" + id + "</string>\n\t<key>CFBundlePackageType</key>\n\t<string>APPL</string>\n" +
		"</dict>\n</plist>\n"
}

// simple is a Simple test package; without lists names of it to leave out.
func (f rehearsalFixture) simple(tag string, without ...string) []zipEntry {
	entries := []zipEntry{
		exe(f.bin+"Crown"+f.suffix, f.program("crown "+tag)),
		exe(f.bin+"CrownUI"+f.suffix, f.program("ui "+tag)),
		exe(f.bin+"ThroneCore"+f.suffix, f.program("core "+tag)),
		file(f.res+"crown-simple-test.txt", "Crown simple test build: for test machines only, not a release.\ntarget: "+
			f.platform+"\ncommit: "+tag+"\n"),
		file(f.res+"LICENSE", "license "+tag),
		file(f.res+"licenses/go-modules.txt", "modules "+tag),
	}
	switch f.platform {
	case "windows-x64":
		entries = append(entries, file(f.bin+"libcronet.dll", peProgram("cronet "+tag)))
	case "macos-arm64":
		entries = append(entries, file("Crown.app/Contents/Info.plist", plistOf(simpleTestBundleID)),
			file(f.res+"Crown.icns", "icon "+tag))
	}
	var result []zipEntry
	for _, entry := range entries {
		skip := false
		for _, name := range without {
			skip = skip || entry.name == name
		}
		if !skip {
			result = append(result, entry)
		}
	}
	return result
}

// qt is the archive of a Qt version of Crown, the version a rehearsal updates from.
func (f rehearsalFixture) qt() []zipEntry {
	switch f.platform {
	case "windows-x64":
		return []zipEntry{
			exe("Crown/Crown.exe", peProgram("qt crown")),
			exe("Crown/ThroneCore.exe", peProgram("qt core")),
			file("Crown/Qt6Core.dll", peProgram("qt")),
			file("Crown/platforms/qwindows.dll", peProgram("qt platform")),
			file("Crown/LICENSE", "qt license"),
		}
	case "linux-x64":
		return []zipEntry{
			exe("Crown/Crown", elfProgram("qt crown")),
			exe("Crown/ThroneCore", elfProgram("qt core")),
			file("Crown/usr/lib/libQt6Core.so.6", elfProgram("qt")),
			file("Crown/LICENSE", "qt license"),
		}
	default:
		return []zipEntry{
			file("Crown.app/Contents/Info.plist", plistOf("dev.folki.crown")),
			exe("Crown.app/Contents/MacOS/Crown", machoProgram("qt crown")),
			exe("Crown.app/Contents/MacOS/ThroneCore", machoProgram("qt core")),
			file("Crown.app/Contents/Frameworks/QtCore.framework/QtCore", machoProgram("qt")),
		}
	}
}

// seeded is a rehearsal of platform with the Qt version installed and the user's data in place.
func seeded(t *testing.T, platform string, baseline ...zipEntry) *Rehearsal {
	t.Helper()
	r, err := CreateRehearsal(filepath.Join(t.TempDir(), "rehearsal"), platform)
	if err != nil {
		t.Fatal(err)
	}
	if baseline == nil {
		baseline = fixtureOf(platform).qt()
	}
	archive, sum := writeArchive(t, baseline...)
	if err := r.Seed(archive, sum); err != nil {
		t.Fatal(err)
	}
	writeTree(t, r.Data(), map[string]string{"crown.json": "settings", "logs/today.log": "log"})
	if platform != "macos-arm64" {
		writeTree(t, r.Installation(), map[string]string{
			"config/crown.db":      "profiles",
			"config/groups/a.json": "group",
			"update/old.zip":       "a download",
		})
	}
	return r
}

// rehearsalState is the installation and the user's data outside it, as snapshot lists a tree, once two looks in a
// row agree: on Windows a scanner may hold or copy a file that was just renamed, for a moment.
func rehearsalState(t *testing.T, r *Rehearsal) map[string]string {
	t.Helper()
	look := func() (map[string]string, error) {
		result := map[string]string{}
		for prefix, root := range map[string]string{"install/": r.Installation(), "data/": r.Data()} {
			tree, err := lookAt(root)
			if err != nil {
				return nil, err
			}
			for name, content := range tree {
				result[prefix+name] = content
			}
		}
		return result, nil
	}
	var last error
	for attempt := 0; attempt < 40; attempt++ {
		first, err := look()
		if err == nil {
			var second map[string]string
			if second, err = look(); err == nil && len(diffTree(first, second)) == 0 {
				return second
			}
		}
		last = err
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("the tree does not settle: %v", last)
	return nil
}

// lookAt is snapshot of root without a test to fail: files with their content, folders with "/", links with
// "-> target"; a name gone while it is read is left out.
func lookAt(root string) (map[string]string, error) {
	result := map[string]string{}
	err := filepath.WalkDir(root, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) && name != root {
				return nil
			}
			return err
		}
		rel, _ := filepath.Rel(root, name)
		if rel == "." {
			return nil
		}
		rel = filepath.ToSlash(rel)
		switch {
		case entry.Type()&fs.ModeSymlink != 0:
			target, err := os.Readlink(name)
			if err != nil {
				return err
			}
			result[rel] = "-> " + filepath.ToSlash(target)
		case entry.IsDir():
			result[rel+"/"] = ""
		default:
			data, err := os.ReadFile(name)
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			result[rel] = string(data)
		}
		return nil
	})
	return result, err
}

// rootLeft lists what a rehearsal left in its folder besides its own names: stages, copies of packages.
func rootLeft(t *testing.T, r *Rehearsal) []string {
	t.Helper()
	entries, err := os.ReadDir(r.Root())
	if err != nil {
		t.Fatal(err)
	}
	var left []string
	for _, entry := range entries {
		switch entry.Name() {
		case rehearsalMarker, stageLock, rehearsalInstall, rehearsalData:
		default:
			left = append(left, entry.Name())
		}
	}
	return left
}

func sameState(t *testing.T, r *Rehearsal, want map[string]string, what string) {
	t.Helper()
	if problems := diffTree(rehearsalState(t, r), want); len(problems) > 0 {
		t.Fatalf("%s:\n%s", what, strings.Join(problems, "\n"))
	}
	if left := rootLeft(t, r); len(left) > 0 {
		t.Fatalf("%s: left %v", what, left)
	}
}

func userDataOf(state map[string]string) map[string]string {
	result := map[string]string{}
	for name, content := range state {
		if strings.HasPrefix(name, "data/") || strings.HasPrefix(name, "install/config") ||
			strings.HasPrefix(name, "install/update") {
			result[name] = content
		}
	}
	return result
}

func TestRehearsalAppliesTheSimplePackage(t *testing.T) {
	rehearsalHost(t)
	for _, platform := range RehearsalPlatforms() {
		t.Run(platform, func(t *testing.T) {
			f := fixtureOf(platform)
			r := seeded(t, platform)
			before := rehearsalState(t, r)
			archive, sum := writeArchive(t, f.simple("v1")...)
			healthy := false
			result, err := r.Apply(context.Background(), archive, sum, func(ctx context.Context, installation string) error {
				if installation != r.Installation() {
					t.Errorf("health of %s", installation)
				}
				data, err := os.ReadFile(filepath.Join(installation, filepath.FromSlash(strings.TrimPrefix(f.bin, f.root+"/")), "CrownUI"+f.suffix))
				healthy = err == nil && strings.HasSuffix(string(data), "ui v1")
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if !healthy {
				t.Fatal("the health check did not see the package in place")
			}
			after := rehearsalState(t, r)
			if problems := diffTree(userDataOf(after), userDataOf(before)); len(problems) > 0 {
				t.Fatalf("the user's data changed: %v", problems)
			}
			for _, entry := range f.simple("v1") {
				rel := strings.TrimPrefix(entry.name, f.root+"/")
				if after["install/"+rel] != entry.content {
					t.Fatalf("%s is %q", rel, after["install/"+rel])
				}
			}
			want := map[string][]string{
				"windows-x64": {"Qt6Core.dll", "platforms"},
				"linux-x64":   {"usr"},
				"macos-arm64": nil,
			}[platform]
			if strings.Join(result.Leftovers, ",") != strings.Join(want, ",") {
				t.Fatalf("leftovers %v, want %v", result.Leftovers, want)
			}
			if platform == "macos-arm64" {
				if _, ok := after["install/Contents/Frameworks/"]; ok {
					t.Fatal("the Qt bundle's frameworks stayed in the new bundle")
				}
			}
			if left := rootLeft(t, r); len(left) > 0 {
				t.Fatalf("left %v", left)
			}

			// Simple to Simple, in another process: the folder opens with its token.
			again, err := OpenRehearsal(r.Root(), platform, r.Token())
			if err != nil {
				t.Fatal(err)
			}
			archive, sum = writeArchive(t, f.simple("v2")...)
			if _, err := again.Apply(context.Background(), archive, sum, nil); err != nil {
				t.Fatal(err)
			}
			state := rehearsalState(t, again)
			if problems := diffTree(userDataOf(state), userDataOf(before)); len(problems) > 0 {
				t.Fatalf("the user's data changed: %v", problems)
			}
			rel := strings.TrimPrefix(f.bin, f.root+"/") + "Crown" + f.suffix
			if state["install/"+rel] != f.program("crown v2") {
				t.Fatalf("%s is %q", rel, state["install/"+rel])
			}
		})
	}
}

func TestRehearsalUnixModesAndLinks(t *testing.T) {
	rehearsalHost(t)
	needSymlinks(t)
	f := fixtureOf("linux-x64")
	r := seeded(t, "linux-x64")
	archive, sum := writeArchive(t, append(f.simple("v1"), link("Crown/run", "Crown"))...)
	if _, err := r.Apply(context.Background(), archive, sum, nil); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Crown", "CrownUI", "ThroneCore"} {
		info, err := os.Stat(filepath.Join(r.Installation(), name))
		if err != nil || info.Mode().Perm()&0o100 == 0 {
			t.Fatalf("%s: %v %v", name, info, err)
		}
	}
	if target, err := os.Readlink(filepath.Join(r.Installation(), "run")); err != nil || target != "Crown" {
		t.Fatalf("run -> %q, %v", target, err)
	}
	// A root others may write is no longer the caller's alone.
	if err := os.Chmod(r.Root(), 0o775); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Apply(context.Background(), archive, sum, nil); !errors.Is(err, ErrRehearsalRoot) {
		t.Fatalf("a folder others can write: %v", err)
	}
}

func TestRehearsalRejectsPackages(t *testing.T) {
	rehearsalHost(t)
	for _, platform := range RehearsalPlatforms() {
		t.Run(platform, func(t *testing.T) {
			f := fixtureOf(platform)
			ui := f.bin + "CrownUI" + f.suffix
			note := f.res + "crown-simple-test.txt"
			wrongProgram := elfProgram
			if platform == "linux-x64" {
				wrongProgram = peProgram
			}
			cases := map[string][]zipEntry{
				"no CrownUI":            f.simple("x", ui),
				"no note":               f.simple("x", note),
				"another note":          append(f.simple("x", note), file(note, "target: other-x64\n")),
				"another architecture":  append(f.simple("x", ui), exe(ui, wrongProgram("ui"))),
				"an empty program":      append(f.simple("x", ui), exe(ui, "")),
				"a program as a link":   append(f.simple("x", ui), link(ui, "Crown"+f.suffix)),
				"a program as a folder": append(f.simple("x", ui), dir(ui+"/")),
				"up and out":            append(f.simple("x"), file(f.root+"/../evil", "x")),
				"outside the root":      append(f.simple("x"), file("Other/evil", "x")),
				"absolute":              append(f.simple("x"), file("/etc/evil", "x")),
				"a backslash":           append(f.simple("x"), file(f.root+"/a\\..\\..\\evil", "x")),
				"the user's config":     append(f.simple("x"), file(f.root+"/config/crown.db", "x")),
				"the user's Config":     append(f.simple("x"), file(f.root+"/Config/crown.db", "x")),
				"the user's update":     append(f.simple("x"), dir(f.root+"/update/")),
				"an updater's stage":    append(f.simple("x"), file(f.root+"/.crown-update-1/old/Crown", "x")),
				"a rehearsal's name":    append(f.simple("x"), file(f.root+"/.crown-rehearsal-update-1/x", "x")),
				"names only in case":    append(f.simple("x"), file(f.root+"/lib/a", "x"), file(f.root+"/LIB/b", "x")),
				"a control character":   append(f.simple("x"), file(f.root+"/a\x01", "x")),
				"a link out":            append(f.simple("x"), link(f.root+"/out", "../../x")),
				"under a link":          append(f.simple("x"), link(f.root+"/lnk", "."), file(f.root+"/lnk/x", "x")),
				"twice":                 append(f.simple("x"), file(note, "target: "+platform+"\n")),
			}
			if platform == "macos-arm64" {
				cases["another root"] = fixtureOf("linux-x64").simple("x")
				cases["the app's identifier"] = append(f.simple("x", "Crown.app/Contents/Info.plist"),
					file("Crown.app/Contents/Info.plist", plistOf("dev.folki.crown")))
				cases["a universal binary"] = append(f.simple("x", ui), exe(ui, "\xca\xfe\xba\xbe"+machoProgram("ui")))
			} else {
				cases["another root"] = fixtureOf("macos-arm64").simple("x")
			}
			if platform == "windows-x64" {
				cases["a data stream"] = append(f.simple("x"), file("Crown/LICENSE:hidden", "x"))
				cases["a device name"] = append(f.simple("x"), file("Crown/con.txt", "x"))
				cases["a trailing dot"] = append(f.simple("x"), file("Crown/LICENSE.", "x"))
				cases["a short name"] = append(f.simple("x"), file("Crown/THRONE~1.EXE", "x"))
				cases["a library next to the programs"] = append(f.simple("x"), file("Crown/version.dll", peProgram("x")))
				cases["a script"] = append(f.simple("x"), file("Crown/run.cmd", "x"))
				cases["a link"] = append(f.simple("x"), link("Crown/run", "Crown.exe"))
				cases["no libcronet"] = f.simple("x", "Crown/libcronet.dll")
			} else {
				cases["not executable"] = append(f.simple("x", ui), file(ui, f.program("ui")))
				cases["another executable"] = append(f.simple("x"), exe(f.bin+"helper", f.program("helper")))
				cases["an executable script"] = append(f.simple("x"), exe(f.root+"/run.sh", "#!/bin/sh"))
			}
			r := seeded(t, platform)
			before := rehearsalState(t, r)
			names := make([]string, 0, len(cases))
			for name := range cases {
				names = append(names, name)
			}
			sort.Strings(names)
			for _, name := range names {
				archive, sum := writeArchive(t, cases[name]...)
				_, err := r.Apply(context.Background(), archive, sum, nil)
				if !errors.Is(err, ErrSimplePackage) {
					t.Errorf("%s: %v", name, err)
				}
				sameState(t, r, before, name)
			}
			archive, sum := writeArchive(t, f.simple("x")...)
			if _, err := r.Apply(context.Background(), archive, strings.Repeat("0", 64), nil); !errors.Is(err, ErrSimplePackage) {
				t.Errorf("a wrong sum: %v", err)
			}
			if _, err := r.Apply(context.Background(), archive, "", nil); err == nil {
				t.Error("no sum")
			}
			if _, err := r.Apply(context.Background(), "release.zip", sum, nil); err == nil {
				t.Error("a relative package")
			}
			sameState(t, r, before, "the sums")
		})
	}
}

// TestRehearsalRefusesCaseClashes: a name of the package that the installation has in another case.
func TestRehearsalRefusesCaseClashes(t *testing.T) {
	rehearsalHost(t)
	for _, platform := range []string{"windows-x64", "linux-x64"} {
		t.Run(platform, func(t *testing.T) {
			f := fixtureOf(platform)
			baseline := append(f.qt()[:2], file("Crown/license", "lower case"))
			r := seeded(t, platform, baseline...)
			before := rehearsalState(t, r)
			archive, sum := writeArchive(t, f.simple("x")...)
			if _, err := r.Apply(context.Background(), archive, sum, nil); !errors.Is(err, ErrSimplePackage) {
				t.Fatalf("a case clash: %v", err)
			}
			sameState(t, r, before, "a case clash")
		})
	}
}

func TestRehearsalHealthFailurePutsBack(t *testing.T) {
	rehearsalHost(t)
	for _, platform := range RehearsalPlatforms() {
		t.Run(platform, func(t *testing.T) {
			f := fixtureOf(platform)
			r := seeded(t, platform)
			before := rehearsalState(t, r)
			archive, sum := writeArchive(t, f.simple("v1")...)
			sick := errors.New("the UI did not answer")
			_, err := r.Apply(context.Background(), archive, sum, func(context.Context, string) error { return sick })
			var health *HealthError
			if !errors.As(err, &health) || !errors.Is(err, sick) {
				t.Fatalf("unhealthy: %v", err)
			}
			sameState(t, r, before, "after an unhealthy result")

			// The user's data changed while the package was in place: not healthy either.
			_, err = r.Apply(context.Background(), archive, sum, func(context.Context, string) error {
				return os.WriteFile(filepath.Join(r.Data(), "crown.json"), []byte("changed"), 0o600)
			})
			if !errors.As(err, &health) {
				t.Fatalf("changed data: %v", err)
			}
			// Putting back cannot bring the data back: the stage stays, Recover rolls back the rest.
			var damaged *DamagedError
			if !errors.As(err, &damaged) {
				t.Fatalf("changed data, want damaged: %v", err)
			}
			if _, err := r.Recover(); err != nil {
				t.Fatal(err)
			}
			want := map[string]string{}
			for name, content := range before {
				want[name] = content
			}
			want["data/crown.json"] = "changed"
			sameState(t, r, want, "after recovery")
		})
	}
}

// rehearsalModes are the ways of the platform's step: with and without hard links, with a swap and two renames.
func rehearsalModes(platform string) map[string]func(t *testing.T) {
	if platform == "macos-arm64" {
		return map[string]func(t *testing.T){
			"swap": func(t *testing.T) {
				if swapWorks(t) {
					return
				}
				// A swap of three renames where the platform has none: the kills are between the steps, not in it.
				exchange = func(a, b string) error {
					aside := a + ".swapping"
					if err := os.Rename(a, aside); err != nil {
						return err
					}
					if err := os.Rename(b, a); err != nil {
						os.Rename(aside, a)
						return err
					}
					return os.Rename(aside, b)
				}
				t.Cleanup(func() { exchange = swapNames })
			},
			"two renames": noSwap,
		}
	}
	return map[string]func(t *testing.T){
		"hard links":    func(*testing.T) {},
		"no hard links": noHardLinks,
	}
}

func confirmedStage(t *testing.T, r *Rehearsal) bool {
	t.Helper()
	for _, name := range rootLeft(t, r) {
		if _, err := os.Lstat(filepath.Join(r.Root(), name, stageConfirmed)); err == nil {
			return true
		}
	}
	return false
}

func interruptAtHealthCheck(t *testing.T, r *Rehearsal) string {
	t.Helper()
	archive, sum := writeArchive(t, fixtureOf(r.Platform()).simple("new")...)
	if survives(func() {
		r.Apply(context.Background(), archive, sum, func(context.Context, string) error { panic(killed{}) })
	}) {
		t.Fatal("did not reach the health check")
	}
	left := rootLeft(t, r)
	if len(left) != 1 || !stageSuffix(left[0], rehearsalStagePrefix) {
		t.Fatalf("expected one interrupted stage, got %v", left)
	}
	return filepath.Join(r.Root(), left[0])
}

func TestRehearsalRollbackRefusesLinkedInstallation(t *testing.T) {
	rehearsalHost(t)
	needSymlinks(t)
	for _, platform := range RehearsalPlatforms() {
		for _, link := range []string{"target", "parent"} {
			for _, failure := range []string{"cancel", "health"} {
				t.Run(platform+"/"+link+"/"+failure, func(t *testing.T) {
					checkLinkedRollback(t, platform, link, failure)
				})
			}
		}
	}
}

func checkLinkedRollback(t *testing.T, platform, link, failure string) {
	t.Helper()
	r := seeded(t, platform)
	before := rehearsalState(t, r)
	f := fixtureOf(platform)
	archive, sum := writeArchive(t, f.simple("new")...)
	path := r.Installation()
	outside := t.TempDir()
	bin := strings.TrimPrefix(f.bin, f.root+"/")
	if link == "parent" {
		path = filepath.Dir(path)
		bin = f.bin
	}
	writeTree(t, outside, map[string]string{
		bin + "Crown" + f.suffix:   "keep replaced name",
		bin + "CrownUI" + f.suffix: "keep added name",
		"unrelated":                "keep too",
	})
	want := snapshot(t, outside)
	saved := filepath.Join(filepath.Dir(r.Root()), "saved")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cause := errors.New("unhealthy")
	_, err := r.Apply(ctx, archive, sum, func(context.Context, string) error {
		if err := os.Rename(path, saved); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, path); err != nil {
			t.Fatal(err)
		}
		if failure == "cancel" {
			cause = context.Canceled
			cancel()
			return nil
		}
		return cause
	})
	sameTree(t, snapshot(t, outside), want)
	var damaged *DamagedError
	if !errors.As(err, &damaged) || !errors.Is(err, cause) || !errors.Is(damaged.Rollback, ErrRehearsalRoot) {
		t.Fatalf("want the original failure and a refused rollback, got %v", err)
	}
	left := rootLeft(t, r)
	if len(left) != 1 || !stageSuffix(left[0], rehearsalStagePrefix) || damaged.Kept != filepath.Join(r.Root(), left[0]) {
		t.Fatalf("kept %q, found %v", damaged.Kept, left)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(saved, path); err != nil {
		t.Fatal(err)
	}
	if changed, err := r.Recover(); !changed || err != nil {
		t.Fatalf("recovery after restoring the folder: changed=%v, err=%v", changed, err)
	}
	sameState(t, r, before, "after recovering the retained stage")
	sameTree(t, snapshot(t, outside), want)
}

func TestRehearsalRecoverRefusesLinkedInstallation(t *testing.T) {
	rehearsalHost(t)
	needSymlinks(t)
	r := seeded(t, "linux-x64")
	before := rehearsalState(t, r)
	interruptAtHealthCheck(t, r)
	target := r.Installation()
	saved := target + ".saved"
	if err := os.Rename(target, saved); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	want := map[string]string{"Crown": "keep original", "CrownUI": "keep added"}
	writeTree(t, outside, want)
	if err := os.Symlink(outside, target); err != nil {
		t.Fatal(err)
	}
	if changed, err := r.Recover(); changed || !errors.Is(err, ErrRehearsalRoot) {
		t.Errorf("recovery through a link: changed=%v, err=%v", changed, err)
	}
	sameTree(t, snapshot(t, outside), want)
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(saved, target); err != nil {
		t.Fatal(err)
	}
	if changed, err := r.Recover(); !changed || err != nil {
		t.Fatalf("recovery after restoring the folder: changed=%v, err=%v", changed, err)
	}
	sameState(t, r, before, "after restoring the folder")
}

func TestRehearsalRecoverBeforeSeedCreatesInstallation(t *testing.T) {
	rehearsalHost(t)
	r, err := CreateRehearsal(filepath.Join(t.TempDir(), "rehearsal"), "linux-x64")
	if err != nil {
		t.Fatal(err)
	}
	archive, sum := writeArchive(t, fixtureOf(r.Platform()).qt()...)
	killAt(t, 1)
	if survives(func() { r.Seed(archive, sum) }) {
		t.Fatal("did not interrupt Seed")
	}
	killAt(t, 0)
	if changed, err := r.Recover(); changed || err != nil {
		t.Fatalf("interrupted Seed: changed=%v, err=%v", changed, err)
	}
	if err := r.Seed(archive, sum); err != nil {
		t.Fatal(err)
	}
}

func TestRehearsalKilledWritingStageMarker(t *testing.T) {
	rehearsalHost(t)
	for _, marker := range []string{stageOrigin, stageConfirmed} {
		t.Run(marker, func(t *testing.T) {
			r := seeded(t, "macos-arm64")
			before := rehearsalState(t, r)
			archive, sum := writeArchive(t, fixtureOf(r.Platform()).simple("new")...)
			// Leave an empty file, as if killed just after creation and before writing.
			syncFile = func(f *os.File) error {
				if strings.HasPrefix(filepath.Base(f.Name()), marker) {
					if _, err := os.Lstat(filepath.Join(filepath.Dir(f.Name()), marker)); !errors.Is(err, fs.ErrNotExist) {
						t.Errorf("%s visible before sync: %v", marker, err)
					}
					if err := f.Truncate(0); err != nil {
						t.Fatal(err)
					}
					f.Close()
					panic(killed{})
				}
				return nil
			}
			t.Cleanup(func() { syncFile = (*os.File).Sync })
			if survives(func() { r.Apply(context.Background(), archive, sum, nil) }) {
				t.Fatal("did not reach the marker write")
			}
			if _, err := r.Recover(); err != nil {
				t.Fatal(err)
			}
			sameState(t, r, before, "interrupted marker write")
		})
	}
}

func TestRehearsalRecoverIncompleteMarkers(t *testing.T) {
	rehearsalHost(t)
	rehearsalModes("macos-arm64")["swap"](t)
	r := seeded(t, "macos-arm64")
	before := rehearsalState(t, r)
	stage := interruptAtHealthCheck(t, r)
	// A partial confirmation from an older writer cannot commit the update. Without a readable
	// origin, target and new.app alone cannot tell us whether the swap happened.
	if err := writeNew(filepath.Join(stage, stageConfirmed), []byte("conf")); err != nil {
		t.Fatal(err)
	}
	origin := filepath.Join(stage, stageOrigin)
	id, err := os.ReadFile(origin)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(origin, 0); err != nil {
		t.Fatal(err)
	}
	var damaged *DamagedError
	if changed, err := r.Recover(); changed || !errors.As(err, &damaged) {
		t.Fatalf("ambiguous swap: changed=%v, err=%v", changed, err)
	}
	if err := os.WriteFile(origin, id, 0o600); err != nil {
		t.Fatal(err)
	}
	if changed, err := r.Recover(); !changed || err != nil {
		t.Fatalf("recovery with the identity: changed=%v, err=%v", changed, err)
	}
	sameState(t, r, before, "partial confirmation")
}

// TestRehearsalKilledAtEveryStep kills Apply at each of its steps, then Recover at each of its own, again and again,
// and lets it finish: the installation and the user's data are as before, or the update's once it was confirmed.
func TestRehearsalKilledAtEveryStep(t *testing.T) {
	rehearsalHost(t)
	noSync(t)
	ctx := context.Background()
	for _, platform := range RehearsalPlatforms() {
		for mode, setup := range rehearsalModes(platform) {
			t.Run(platform+"/"+mode, func(t *testing.T) {
				setup(t)
				f := fixtureOf(platform)
				archive, sum := writeArchive(t, f.simple("new")...)
				r := seeded(t, platform)
				before := rehearsalState(t, r)
				if _, err := r.Apply(ctx, archive, sum, nil); err != nil {
					t.Fatal(err)
				}
				after := rehearsalState(t, r)
				killedAt := func(n int) *Rehearsal {
					r := seeded(t, platform)
					killAt(t, n)
					if survives(func() { r.Apply(ctx, archive, sum, nil) }) {
						killAt(t, 0)
						return nil
					}
					killAt(t, 0)
					return r
				}
				kills, confirmed := 0, 0
				for n := 1; ; n++ {
					r := killedAt(n)
					if r == nil {
						break
					}
					kills++
					want := before
					if confirmedStage(t, r) {
						want = after
						confirmed++
					}
					if _, err := r.Apply(ctx, archive, sum, nil); !errors.Is(err, ErrStageLeft) {
						t.Fatalf("kill %d: Apply over a stage: %v", n, err)
					}
					// The next process opens the folder and recovers.
					next, err := OpenRehearsal(r.Root(), platform, r.Token())
					if err != nil {
						t.Fatal(err)
					}
					if _, err := next.Recover(); err != nil {
						t.Fatalf("kill %d: %v", n, err)
					}
					sameState(t, next, want, "kill, then recovery")
					// Recovery killed at its step m, five times over, then run to its end.
					for m := 1; ; m++ {
						r := killedAt(n)
						finished := false
						for i := 0; i < 5 && !finished; i++ {
							killAt(t, m)
							finished = survives(func() { r.Recover() })
						}
						killAt(t, 0)
						if _, err := r.Recover(); err != nil {
							t.Fatalf("kill %d, recovery killed at %d: %v", n, m, err)
						}
						sameState(t, r, want, "kill, recovery killed, recovery")
						if finished {
							break
						}
					}
				}
				if kills < 8 || confirmed == 0 || confirmed == kills {
					t.Fatalf("%d kills, %d after the confirmation", kills, confirmed)
				}
			})
		}
	}
}

// TestRehearsalCancelledAtEveryStep cancels the context at each step: the old installation is back and Apply says
// so, or the update was confirmed before the cancel and stays.
func TestRehearsalCancelledAtEveryStep(t *testing.T) {
	rehearsalHost(t)
	noSync(t)
	for _, platform := range RehearsalPlatforms() {
		for mode, setup := range rehearsalModes(platform) {
			t.Run(platform+"/"+mode, func(t *testing.T) {
				setup(t)
				f := fixtureOf(platform)
				archive, sum := writeArchive(t, f.simple("new")...)
				r := seeded(t, platform)
				before := rehearsalState(t, r)
				if _, err := r.Apply(context.Background(), archive, sum, nil); err != nil {
					t.Fatal(err)
				}
				after := rehearsalState(t, r)
				cancelled := 0
				for n := 1; ; n++ {
					r := seeded(t, platform)
					ctx, cancel := context.WithCancel(context.Background())
					count := 0
					confirmed := false
					crashPoint = func() {
						count++
						if count == n {
							confirmed = confirmedStage(t, r)
							cancel()
						}
					}
					_, err := r.Apply(ctx, archive, sum, nil)
					crashPoint = func() {}
					cancel()
					if count < n {
						break
					}
					switch {
					case err == nil:
						if !confirmed {
							t.Fatalf("cancel %d: kept an unconfirmed update", n)
						}
						sameState(t, r, after, "cancelled after the confirmation")
					case errors.Is(err, context.Canceled):
						cancelled++
						var damaged *DamagedError
						if errors.As(err, &damaged) {
							t.Fatalf("cancel %d: %v", n, err)
						}
						sameState(t, r, before, "cancelled")
					default:
						t.Fatalf("cancel %d: %v", n, err)
					}
				}
				if cancelled < 5 {
					t.Fatalf("only %d cancels", cancelled)
				}
			})
		}
	}
	// Cancelled before it starts: nothing is read or written.
	r := seeded(t, "linux-x64")
	before := rehearsalState(t, r)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	archive, sum := writeArchive(t, fixtureOf("linux-x64").simple("x")...)
	if _, err := r.Apply(ctx, archive, sum, nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	sameState(t, r, before, "cancelled before")
}

func TestRehearsalFailureWhilePuttingInPlacePutsBack(t *testing.T) {
	rehearsalHost(t)
	for _, platform := range RehearsalPlatforms() {
		t.Run(platform, func(t *testing.T) {
			noHardLinks(t)
			noSwap(t)
			archive, sum := writeArchive(t, fixtureOf(platform).simple("v1")...)
			for nth := 1; ; nth++ {
				r := seeded(t, platform)
				before := rehearsalState(t, r)
				failRename(t, nth, false)
				_, err := r.Apply(context.Background(), archive, sum, nil)
				rename = os.Rename
				if err == nil {
					if nth < 2 {
						t.Fatalf("rename %d failed, yet applied", nth)
					}
					break
				}
				var damaged *DamagedError
				if errors.As(err, &damaged) {
					t.Fatalf("rename %d: %v", nth, err)
				}
				sameState(t, r, before, "a failed rename")
			}
		})
	}
}

func TestRehearsalOwnsItsFolder(t *testing.T) {
	rehearsalHost(t)
	parent := t.TempDir()
	if _, err := CreateRehearsal("rehearsal", "linux-x64"); !errors.Is(err, ErrRehearsalRoot) {
		t.Errorf("a relative folder: %v", err)
	}
	if _, err := CreateRehearsal(filepath.Join(parent, "r"), "plan9-x64"); err == nil {
		t.Error("an unknown platform")
	}
	// A folder that is there already, empty or not, is not taken.
	existing := filepath.Join(parent, "existing")
	writeTree(t, existing, map[string]string{"keep.txt": "mine"})
	if _, err := CreateRehearsal(existing, "linux-x64"); !errors.Is(err, ErrRehearsalRoot) {
		t.Errorf("an existing folder: %v", err)
	}
	sameTree(t, snapshot(t, existing), map[string]string{"keep.txt": "mine"})
	// Inside an installation of Crown, or a bundle.
	for _, installed := range []map[string]string{
		{"Crown": "x", "ThroneCore": "x"},
		{"Crown.exe": "x", "ThroneCore.exe": "x"},
	} {
		dir := filepath.Join(t.TempDir(), "Crown")
		writeTree(t, dir, installed)
		if _, err := CreateRehearsal(filepath.Join(dir, "sub", "r"), "linux-x64"); !errors.Is(err, ErrRehearsalRoot) {
			t.Errorf("inside %v: %v", installed, err)
		}
		os.MkdirAll(filepath.Join(dir, "sub"), 0o700)
		if _, err := CreateRehearsal(filepath.Join(dir, "sub", "r"), "linux-x64"); !errors.Is(err, ErrRehearsalRoot) {
			t.Errorf("inside %v: %v", installed, err)
		}
		if _, err := os.Lstat(filepath.Join(dir, "sub", "r")); err == nil {
			t.Error("made a folder inside an installation")
		}
	}
	bundle := filepath.Join(t.TempDir(), "Other.app")
	os.MkdirAll(bundle, 0o700)
	if _, err := CreateRehearsal(filepath.Join(bundle, "r"), "macos-arm64"); !errors.Is(err, ErrRehearsalRoot) {
		t.Errorf("inside a bundle: %v", err)
	}
	// Never in the running program's folder.
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	inProgram := filepath.Join(filepath.Dir(program), "rehearsal-here")
	if _, err := CreateRehearsal(inProgram, "linux-x64"); !errors.Is(err, ErrRehearsalRoot) {
		t.Errorf("in the program's folder: %v", err)
	}
	if _, err := os.Lstat(inProgram); err == nil {
		os.RemoveAll(inProgram)
		t.Error("made a folder in the program's folder")
	}

	r := seeded(t, "linux-x64")
	if _, err := OpenRehearsal(r.Root(), "linux-x64", strings.Repeat("0", 32)); !errors.Is(err, ErrRehearsalRoot) {
		t.Errorf("another token: %v", err)
	}
	if _, err := OpenRehearsal(r.Root(), "windows-x64", r.Token()); !errors.Is(err, ErrRehearsalRoot) {
		t.Errorf("another platform: %v", err)
	}
	if _, err := OpenRehearsal(parent, "linux-x64", r.Token()); !errors.Is(err, ErrRehearsalRoot) {
		t.Errorf("a folder without a marker: %v", err)
	}
	// Seed takes no second installation.
	archive, sum := writeArchive(t, fixtureOf("linux-x64").qt()...)
	if err := r.Seed(archive, sum); err == nil {
		t.Error("seeded over an installation")
	}
	// Apply needs an installation.
	empty, err := CreateRehearsal(filepath.Join(t.TempDir(), "empty"), "linux-x64")
	if err != nil {
		t.Fatal(err)
	}
	archive, sum = writeArchive(t, fixtureOf("linux-x64").simple("x")...)
	if _, err := empty.Apply(context.Background(), archive, sum, nil); err == nil {
		t.Error("applied without an installation")
	}
	// A marker someone replaced.
	before := rehearsalState(t, r)
	marker := filepath.Join(r.Root(), rehearsalMarker)
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(marker, []byte(`{"format":1,"platform":"linux-x64","token":"`+strings.Repeat("1", 32)+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Apply(context.Background(), archive, sum, nil); !errors.Is(err, ErrRehearsalRoot) {
		t.Errorf("a replaced marker: %v", err)
	}
	if _, err := r.Recover(); !errors.Is(err, ErrRehearsalRoot) {
		t.Errorf("a replaced marker: %v", err)
	}
	if problems := diffTree(rehearsalState(t, r), before); len(problems) > 0 {
		t.Fatal(problems)
	}
	// The installation replaced by a link or a junction.
	if runtime.GOOS != "windows" {
		other := seeded(t, "linux-x64")
		elsewhere := filepath.Join(t.TempDir(), "elsewhere")
		if err := os.Rename(other.Installation(), elsewhere); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(elsewhere, other.Installation()); err != nil {
			t.Fatal(err)
		}
		if _, err := other.Apply(context.Background(), archive, sum, nil); !errors.Is(err, ErrRehearsalRoot) {
			t.Errorf("an installation through a link: %v", err)
		}
	}
}

func TestRehearsalIsExclusive(t *testing.T) {
	rehearsalHost(t)
	r := seeded(t, "windows-x64")
	unlock, err := lockRoot(r.Root())
	if err != nil {
		t.Fatal(err)
	}
	archive, sum := writeArchive(t, fixtureOf("windows-x64").simple("x")...)
	if _, err := r.Apply(context.Background(), archive, sum, nil); !errors.Is(err, ErrRehearsalBusy) {
		t.Errorf("Apply: %v", err)
	}
	if _, err := r.Recover(); !errors.Is(err, ErrRehearsalBusy) {
		t.Errorf("Recover: %v", err)
	}
	unlock()
	if _, err := r.Apply(context.Background(), archive, sum, nil); err != nil {
		t.Fatal(err)
	}
}

func TestRehearsalRefusesPrivileges(t *testing.T) {
	rehearsalHost(t)
	r := seeded(t, "linux-x64")
	saved := rehearsalPrivileged
	rehearsalPrivileged = func() bool { return true }
	defer func() { rehearsalPrivileged = saved }()
	archive, sum := writeArchive(t, fixtureOf("linux-x64").simple("x")...)
	if _, err := r.Apply(context.Background(), archive, sum, nil); !errors.Is(err, ErrRehearsalPrivileged) {
		t.Errorf("Apply: %v", err)
	}
	if _, err := r.Recover(); !errors.Is(err, ErrRehearsalPrivileged) {
		t.Errorf("Recover: %v", err)
	}
	if _, err := CreateRehearsal(filepath.Join(t.TempDir(), "r"), "linux-x64"); !errors.Is(err, ErrRehearsalPrivileged) {
		t.Errorf("Create: %v", err)
	}
}

// TestRehearsalRecoverRemovesLeftovers: a copy of a package and a stage in the trash, as a kill leaves them.
func TestRehearsalRecoverRemovesLeftovers(t *testing.T) {
	rehearsalHost(t)
	r := seeded(t, "linux-x64")
	before := rehearsalState(t, r)
	writeTree(t, r.Root(), map[string]string{
		rehearsalPackagePrefix + "123":                  "a copy",
		rehearsalStagePrefix + trashInfix + "456/new/x": "trash",
	})
	archive, sum := writeArchive(t, fixtureOf("linux-x64").simple("x")...)
	if _, err := r.Apply(context.Background(), archive, sum, nil); !errors.Is(err, ErrStageLeft) {
		t.Fatalf("Apply over leftovers: %v", err)
	}
	if _, err := r.Recover(); err != nil {
		t.Fatal(err)
	}
	sameState(t, r, before, "after recovery")
}
