package update

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
)

// zipEntry is one name of a test archive: a folder when it ends with "/", a link with link set.
type zipEntry struct {
	name    string
	content string
	mode    fs.FileMode
	link    string
}

func file(name, content string) zipEntry { return zipEntry{name: name, content: content, mode: 0o644} }
func exe(name, content string) zipEntry  { return zipEntry{name: name, content: content, mode: 0o755} }
func link(name, target string) zipEntry  { return zipEntry{name: name, link: target} }
func dir(name string) zipEntry           { return zipEntry{name: name, mode: fs.ModeDir | 0o755} }

// writeArchive writes the entries as a zip with Unix modes and returns its path and SHA-256.
func writeArchive(t *testing.T, entries ...zipEntry) (string, string) {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for _, entry := range entries {
		header := &zip.FileHeader{Name: entry.name, Method: zip.Deflate}
		switch {
		case entry.link != "":
			header.SetMode(fs.ModeSymlink | 0o777)
		default:
			header.SetMode(entry.mode)
		}
		w, err := writer.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		body := entry.content
		if entry.link != "" {
			body = entry.link
		}
		if _, err := io.WriteString(w, body); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(t.TempDir(), "release.zip")
	if err := os.WriteFile(archive, buffer.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(buffer.Bytes())
	return archive, hex.EncodeToString(sum[:])
}

// writeTree creates files under root: "name" -> content; a name ending with "/" is a folder.
func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if strings.HasSuffix(name, "/") {
			if err := os.MkdirAll(path, 0o755); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// snapshot lists everything under root: files with their content, folders with "/", links with "-> target".
func snapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	result := map[string]string{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		if rel == "." {
			return nil
		}
		rel = filepath.ToSlash(rel)
		switch {
		case entry.Type()&fs.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			result[rel] = "-> " + filepath.ToSlash(target)
		case entry.IsDir():
			result[rel+"/"] = ""
		default:
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			result[rel] = string(data)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func sameTree(t *testing.T, got, want map[string]string) {
	t.Helper()
	if problems := diffTree(got, want); len(problems) > 0 {
		t.Fatalf("tree differs:\n%s", strings.Join(problems, "\n"))
	}
}

// diffTree lists how got differs from want, in order.
func diffTree(got, want map[string]string) []string {
	var problems []string
	for name, content := range want {
		if have, ok := got[name]; !ok {
			problems = append(problems, "missing "+name)
		} else if have != content {
			problems = append(problems, name+": "+have+", want "+content)
		}
	}
	for name := range got {
		if _, ok := want[name]; !ok {
			problems = append(problems, "unexpected "+name)
		}
	}
	sort.Strings(problems)
	return problems
}

func needSymlinks(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("links and Unix modes are for Linux and macOS")
	}
}

// linuxInstall is an unpacked Crown-linux-x64.zip with the data of a portable installation.
func linuxInstall(t *testing.T) string {
	t.Helper()
	target := filepath.Join(t.TempDir(), "Crown")
	writeTree(t, target, map[string]string{
		"Crown":                      "old crown",
		"ThroneCore":                 "old core",
		"usr/lib/libold.so":          "old lib",
		"usr/plugins/platforms/a.so": "old plugin",
		"config/crown.db":            "user data",
		"update/Crown-linux-x64.zip": "the download",
		"notes.txt":                  "the user's",
	})
	return target
}

func TestInstallLinuxMergesOverTheFolder(t *testing.T) {
	target := linuxInstall(t)
	archive, sum := writeArchive(t,
		dir("Crown/"),
		exe("Crown/Crown", "new crown"),
		exe("Crown/ThroneCore", "new core"),
		file("Crown/usr/lib/libnew.so", "new lib"),
		file("Crown/usr/plugins/platforms/a.so", "new plugin"),
		file("Crown/config/crown.db", "release data"),
		file("Crown/update/x", "release update"),
	)
	if err := Install("linux-x64", archive, sum, target); err != nil {
		t.Fatal(err)
	}
	sameTree(t, snapshot(t, target), map[string]string{
		"Crown":                      "new crown",
		"ThroneCore":                 "new core",
		"usr/":                       "",
		"usr/lib/":                   "",
		"usr/lib/libold.so":          "old lib",
		"usr/lib/libnew.so":          "new lib",
		"usr/plugins/":               "",
		"usr/plugins/platforms/":     "",
		"usr/plugins/platforms/a.so": "new plugin",
		"config/":                    "",
		"config/crown.db":            "user data",
		"update/":                    "",
		"update/Crown-linux-x64.zip": "the download",
		"notes.txt":                  "the user's",
	})
	if runtime.GOOS != "windows" {
		for _, name := range []string{"Crown", "ThroneCore"} {
			info, err := os.Stat(filepath.Join(target, name))
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm() != 0o755 {
				t.Fatalf("%s has mode %v, want 0755", name, info.Mode().Perm())
			}
		}
	}
}

func TestInstallLinuxLinksAndModes(t *testing.T) {
	needSymlinks(t)
	target := linuxInstall(t)
	outside := t.TempDir()
	writeTree(t, outside, map[string]string{"keep": "outside"})
	// A link where the archive has a folder: replaced by a real folder, nothing written through it.
	if err := os.Symlink(outside, filepath.Join(target, "share")); err != nil {
		t.Fatal(err)
	}
	// A file where the archive has a folder, a folder where it has a file.
	writeTree(t, target, map[string]string{"plugins": "a file", "lib.so/": ""})
	archive, sum := writeArchive(t,
		exe("Crown/Crown", "new crown"),
		exe("Crown/ThroneCore", "new core"),
		zipEntry{name: "Crown/suid", content: "x", mode: fs.ModeSetuid | 0o755},
		zipEntry{name: "Crown/open", content: "x", mode: 0o777},
		file("Crown/usr/lib/libQt6Core.so.6.12.1", "qt"),
		link("Crown/usr/lib/libQt6Core.so.6", "libQt6Core.so.6.12.1"),
		file("Crown/share/keep", "inside"),
		file("Crown/plugins/x.so", "plugin"),
		file("Crown/lib.so", "lib"),
	)
	if err := Install("linux-x64", archive, sum, target); err != nil {
		t.Fatal(err)
	}
	tree := snapshot(t, target)
	for name, want := range map[string]string{
		"usr/lib/libQt6Core.so.6": "-> libQt6Core.so.6.12.1",
		"share/":                  "",
		"share/keep":              "inside",
		"plugins/x.so":            "plugin",
		"lib.so":                  "lib",
	} {
		if tree[name] != want {
			t.Errorf("%s: %q, want %q", name, tree[name], want)
		}
	}
	if data, _ := os.ReadFile(filepath.Join(outside, "keep")); string(data) != "outside" {
		t.Fatalf("the install wrote through a link: %q", data)
	}
	info, err := os.Stat(filepath.Join(target, "suid"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&(fs.ModeSetuid|fs.ModeSetgid) != 0 {
		t.Fatalf("an archive set %v", info.Mode())
	}
	// Nobody but the owner may write what an update installs.
	if info, err := os.Stat(filepath.Join(target, "open")); err != nil || info.Mode().Perm() != 0o755 {
		t.Fatalf("an archive's 0777 became %v (%v), want 0755", info, err)
	}
	leftovers, _ := filepath.Glob(filepath.Join(target, ".crown-update-*"))
	if len(leftovers) > 0 {
		t.Fatalf("left %v", leftovers)
	}
}

func TestInstallRejectsBadArchives(t *testing.T) {
	required := []zipEntry{exe("Crown/Crown", "new crown"), exe("Crown/ThroneCore", "new core")}
	cases := map[string][]zipEntry{
		"dot-dot":            {file("Crown/../evil", "x")},
		"dot-dot inside":     {file("Crown/usr/../../evil", "x")},
		"other root":         {file("Other/Crown", "x")},
		"absolute":           {file("/etc/evil", "x")},
		"backslash":          {file("Crown/..\\evil", "x")},
		"link outside":       {link("Crown/l", "../../etc")},
		"absolute link":      {link("Crown/l", "/etc")},
		"under a link":       {link("Crown/l", "usr"), file("Crown/l/x", "x")},
		"under a file":       {file("Crown/f", "x"), file("Crown/f/x", "x")},
		"twice":              {file("Crown/a", "x"), file("Crown/a", "y")},
		"pipe":               {{name: "Crown/p", mode: fs.ModeNamedPipe | 0o644}},
		"unclean":            {file("Crown/./a", "x")},
		"no core":            nil,
		"required is a link": {link("Crown/ThroneCore", "Crown")},
	}
	for name, extra := range cases {
		t.Run(name, func(t *testing.T) {
			target := linuxInstall(t)
			before := snapshot(t, target)
			entries := append([]zipEntry{}, required...)
			switch name {
			case "no core":
				entries = entries[:1]
			case "required is a link":
				entries = entries[:1]
			}
			archive, sum := writeArchive(t, append(entries, extra...)...)
			if err := Install("linux-x64", archive, sum, target); err == nil {
				t.Fatal("installed")
			}
			sameTree(t, snapshot(t, target), before)
		})
	}
}

func TestInstallChecksTheSum(t *testing.T) {
	target := linuxInstall(t)
	before := snapshot(t, target)
	archive, sum := writeArchive(t, exe("Crown/Crown", "new crown"), exe("Crown/ThroneCore", "new core"))
	wrong := strings.Repeat("0", 64)
	for _, bad := range []string{wrong, "", sum[:63]} {
		if err := Install("linux-x64", archive, bad, target); err == nil {
			t.Fatalf("installed with the sum %q", bad)
		}
	}
	sameTree(t, snapshot(t, target), before)
	// Upper case is the same sum.
	if err := Install("linux-x64", archive, strings.ToUpper(sum), target); err != nil {
		t.Fatal(err)
	}
}

func TestInstallChecksTheTarget(t *testing.T) {
	archive, sum := writeArchive(t, exe("Crown/Crown", "new crown"), exe("Crown/ThroneCore", "new core"))
	empty := t.TempDir()
	if err := Install("linux-x64", archive, sum, empty); err == nil {
		t.Fatal("installed into a folder without Crown")
	}
	if entries, _ := os.ReadDir(empty); len(entries) != 0 {
		t.Fatalf("wrote %v", entries)
	}
	if err := Install("linux-x64", archive, sum, "Crown"); err == nil {
		t.Fatal("installed into a relative path")
	}
	if err := Install("windows-x64", archive, sum, linuxInstall(t)); err == nil {
		t.Fatal("installed for Windows")
	}
}

func TestInstallLinuxNotWritable(t *testing.T) {
	needSymlinks(t)
	if os.Geteuid() == 0 {
		t.Skip("root writes anyway")
	}
	archive, sum := writeArchive(t,
		exe("Crown/Crown", "new crown"),
		exe("Crown/ThroneCore", "new core"),
		file("Crown/usr/lib/libnew.so", "new lib"),
	)
	for _, locked := range []string{".", "usr/lib"} {
		t.Run(locked, func(t *testing.T) {
			target := linuxInstall(t)
			dir := filepath.Join(target, locked)
			if err := os.Chmod(dir, 0o555); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.Chmod(dir, 0o755) })
			before := snapshot(t, target)
			err := Install("linux-x64", archive, sum, target)
			if !errors.Is(err, ErrNotWritable) {
				t.Fatalf("got %v, want ErrNotWritable", err)
			}
			sameTree(t, snapshot(t, target), before)
			var out bytes.Buffer
			if code := RunInstall([]string{"linux-x64", archive, sum, target}, &out); code != InstallNotWritable {
				t.Fatalf("exit %d (%s), want %d", code, out.String(), InstallNotWritable)
			}
		})
	}
}

// failRename makes the nth rename from now fail, and every one after it while failAfter is set.
func failRename(t *testing.T, nth int, failAfter bool) {
	t.Helper()
	calls := 0
	rename = func(from, to string) error {
		calls++
		if calls == nth || (failAfter && calls > nth) {
			return &os.LinkError{Op: "rename", Old: from, New: to, Err: fs.ErrPermission}
		}
		return os.Rename(from, to)
	}
	t.Cleanup(func() { rename = os.Rename })
}

func TestInstallLinuxPutsBackOnFailure(t *testing.T) {
	archive, sum := writeArchive(t,
		exe("Crown/Crown", "new crown"),
		exe("Crown/ThroneCore", "new core"),
		file("Crown/usr/lib/libnew.so", "new lib"),
		file("Crown/usr/new/x", "new folder"),
		file("Crown/zz", "last"),
	)
	// Each name is a rename or two: every point of failure leaves the installation as it was. Once nth is past them
	// all, the step installs.
	linkModes(t, func(t *testing.T, _ bool) {
		for nth := 1; ; nth++ {
			target := linuxInstall(t)
			before := snapshot(t, target)
			failRename(t, nth, false)
			err := Install("linux-x64", archive, sum, target)
			rename = os.Rename
			if err == nil {
				if nth < 6 {
					t.Fatalf("rename %d failed, yet installed", nth)
				}
				break
			}
			var damaged *DamagedError
			if errors.As(err, &damaged) {
				t.Fatalf("rename %d: %v", nth, err)
			}
			sameTree(t, snapshot(t, target), before)
		}
	})
}

// TestInstallLinuxKeepsTheNameInPlace: with hard links, a file that a file replaces stays at its name until the rename
// of the new one over it (#182). Every rename failing, the first into place included, changes nothing and needs no
// rename to put back.
func TestInstallLinuxKeepsTheNameInPlace(t *testing.T) {
	needSymlinks(t)
	if !hardLinksWork(t) {
		t.Skip("no hard links")
	}
	archive, sum := writeArchive(t,
		exe("Crown/Crown", "new crown"),
		exe("Crown/ThroneCore", "new core"),
	)
	target := linuxInstall(t)
	before := snapshot(t, target)
	linked := 0
	hardLink = func(name, second string) error {
		err := linkName(name, second)
		if err == nil {
			linked++
		}
		return err
	}
	t.Cleanup(func() { hardLink = linkName })
	failRename(t, 1, true)
	err := Install("linux-x64", archive, sum, target)
	if err == nil || exitCode(err) == InstallDamaged {
		t.Fatalf("got %v", err)
	}
	if linked != 1 {
		t.Fatalf("%d hard links, want Crown's", linked)
	}
	rename = os.Rename
	sameTree(t, snapshot(t, target), before)

	// Installed, with no stage left.
	if err := Install("linux-x64", archive, sum, target); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(target, "Crown")); string(data) != "new crown" {
		t.Fatalf("Crown is %q", data)
	}
}

func TestInstallLinuxDamagedWhenPuttingBackFails(t *testing.T) {
	archive, sum := writeArchive(t,
		exe("Crown/Crown", "new crown"),
		exe("Crown/ThroneCore", "new core"),
	)
	// Crown gets a second name and goes into place, then nothing renames: ThroneCore fails, and Crown cannot come
	// back. Without hard links Crown moves aside, then fails to go into place, and cannot come back either.
	linkModes(t, func(t *testing.T, _ bool) {
		target := linuxInstall(t)
		failRename(t, 2, true)
		err := Install("linux-x64", archive, sum, target)
		var damaged *DamagedError
		if !errors.As(err, &damaged) {
			t.Fatalf("got %v, want DamagedError", err)
		}
		rename = os.Rename
		if code := exitCode(err); code != InstallDamaged {
			t.Fatalf("exit %d", code)
		}
	})
}

func exitCode(err error) int {
	var damaged *DamagedError
	switch {
	case err == nil:
		return InstallOK
	case errors.As(err, &damaged), errors.Is(err, ErrStageLeft):
		return InstallDamaged
	case errors.Is(err, ErrNotWritable):
		return InstallNotWritable
	}
	return InstallFailed
}

// macInstall is Crown.app in an Applications folder.
func macInstall(t *testing.T) string {
	t.Helper()
	target := filepath.Join(t.TempDir(), "Crown.app")
	writeTree(t, target, map[string]string{
		"Contents/Info.plist":                   "old plist",
		"Contents/MacOS/Crown":                  "old crown",
		"Contents/MacOS/ThroneCore":             "old core",
		"Contents/Resources/gone.icns":          "old icon",
		"Contents/_CodeSignature/CodeResources": "old seal",
	})
	return target
}

func macArchive(t *testing.T) (string, string) {
	t.Helper()
	return writeArchive(t,
		dir("Crown.app/"),
		file("Crown.app/Contents/Info.plist", "new plist"),
		exe("Crown.app/Contents/MacOS/Crown", "new crown"),
		exe("Crown.app/Contents/MacOS/ThroneCore", "new core"),
		file("Crown.app/Contents/_CodeSignature/CodeResources", "new seal"),
		file("__MACOSX/Crown.app/._Info.plist", "metadata"),
	)
}

func TestInstallMacReplacesTheBundle(t *testing.T) {
	target := macInstall(t)
	archive, sum := macArchive(t)
	if err := Install("macos-arm64", archive, sum, target); err != nil {
		t.Fatal(err)
	}
	sameTree(t, snapshot(t, target), map[string]string{
		"Contents/":                             "",
		"Contents/Info.plist":                   "new plist",
		"Contents/MacOS/":                       "",
		"Contents/MacOS/Crown":                  "new crown",
		"Contents/MacOS/ThroneCore":             "new core",
		"Contents/_CodeSignature/":              "",
		"Contents/_CodeSignature/CodeResources": "new seal",
	})
	entries, err := os.ReadDir(filepath.Dir(target))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "Crown.app" {
		t.Fatalf("the Applications folder has %v", entries)
	}
}

func TestInstallMacKeepsTheBundleName(t *testing.T) {
	old := macInstall(t)
	target := filepath.Join(filepath.Dir(old), "Crown Beta.app")
	if err := os.Rename(old, target); err != nil {
		t.Fatal(err)
	}
	archive, sum := macArchive(t)
	if err := Install("macos-arm64", archive, sum, target); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(target, "Contents/MacOS/Crown")); string(data) != "new crown" {
		t.Fatalf("Crown is %q", data)
	}
}

// TestInstallMacSwapsTheBundles: one call swaps the bundles, with no rename (#182); a swap that fails falls back to the
// two renames.
func TestInstallMacSwapsTheBundles(t *testing.T) {
	if !swapWorks(t) {
		t.Skip("no swap of two names here")
	}
	archive, sum := macArchive(t)
	target := macInstall(t)
	failRename(t, 1, true)
	if err := Install("macos-arm64", archive, sum, target); err != nil {
		t.Fatal(err)
	}
	rename = os.Rename
	if data, _ := os.ReadFile(filepath.Join(target, "Contents/MacOS/Crown")); string(data) != "new crown" {
		t.Fatalf("Crown is %q", data)
	}
	if entries, _ := os.ReadDir(filepath.Dir(target)); len(entries) != 1 {
		t.Fatalf("the Applications folder has %v", entries)
	}

	target = macInstall(t)
	exchange = func(a, b string) error { return &os.LinkError{Op: "renamex_np", Old: a, New: b, Err: fs.ErrPermission} }
	t.Cleanup(func() { exchange = swapNames })
	if err := Install("macos-arm64", archive, sum, target); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(target, "Contents/MacOS/Crown")); string(data) != "new crown" {
		t.Fatalf("Crown is %q", data)
	}
}

func TestInstallMacPutsBackOnFailure(t *testing.T) {
	noSwap(t)
	archive, sum := macArchive(t)
	target := macInstall(t)
	before := snapshot(t, target)
	// The bundle moves aside, the new one fails to move in: the old one comes back.
	failRename(t, 2, false)
	err := Install("macos-arm64", archive, sum, target)
	if err == nil || exitCode(err) != InstallFailed {
		t.Fatalf("got %v", err)
	}
	sameTree(t, snapshot(t, target), before)

	failRename(t, 2, true)
	err = Install("macos-arm64", archive, sum, target)
	if exitCode(err) != InstallDamaged {
		t.Fatalf("got %v, want DamagedError", err)
	}
	// The old bundle stays where the error says.
	var damaged *DamagedError
	errors.As(err, &damaged)
	if data, _ := os.ReadFile(filepath.Join(damaged.Kept, "old.app", "Contents", "MacOS", "Crown")); string(data) != "old crown" {
		t.Fatalf("the old bundle is not in %s", damaged.Kept)
	}
}

func TestInstallMacChecksTheBundle(t *testing.T) {
	archive, sum := macArchive(t)
	target := macInstall(t)
	plain := filepath.Join(filepath.Dir(target), "Crown")
	if err := os.Rename(target, plain); err != nil {
		t.Fatal(err)
	}
	if err := Install("macos-arm64", archive, sum, plain); err == nil {
		t.Fatal("installed over a folder that is not a bundle")
	}
	// A Linux archive is not a bundle.
	linuxArchive, linuxSum := writeArchive(t, exe("Crown/Crown", "x"), exe("Crown/ThroneCore", "y"))
	target = macInstall(t)
	if err := Install("macos-arm64", linuxArchive, linuxSum, target); err == nil {
		t.Fatal("installed a Linux archive on macOS")
	}
}

func TestInstallMacNotWritable(t *testing.T) {
	needSymlinks(t)
	if os.Geteuid() == 0 {
		t.Skip("root writes anyway")
	}
	archive, sum := macArchive(t)
	target := macInstall(t)
	parent := filepath.Dir(target)
	if err := os.Chmod(parent, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(parent, 0o755) })
	before := snapshot(t, target)
	if err := Install("macos-arm64", archive, sum, target); !errors.Is(err, ErrNotWritable) {
		t.Fatalf("got %v, want ErrNotWritable", err)
	}
	sameTree(t, snapshot(t, target), before)
}

func TestRunInstallArguments(t *testing.T) {
	var out bytes.Buffer
	if code := RunInstall([]string{"linux-x64"}, &out); code != InstallFailed {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(out.String(), "usage") {
		t.Fatalf("said %q", out.String())
	}
}

// TestAtomicStepsWork: on Linux and macOS the tests above run the step with hard links and the swap, not with what
// it falls back to.
func TestAtomicStepsWork(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("the installation step runs on Linux and macOS")
	}
	if !hardLinksWork(t) {
		t.Error("no hard links")
	}
	if !swapWorks(t) {
		t.Error("no swap of two names")
	}
	// A link gets a second name itself, not its target.
	dir := t.TempDir()
	if err := os.Symlink("target", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if err := linkName(filepath.Join(dir, "link"), filepath.Join(dir, "second")); err != nil {
		t.Fatal(err)
	}
	if target, err := os.Readlink(filepath.Join(dir, "second")); err != nil || target != "target" {
		t.Fatalf("second name: %q, %v", target, err)
	}
}
