package update

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
)

// What a rehearsal (rehearsal.go) takes as a package: a Simple test build of script/build_simple.sh, zipped, and
// nothing else. Every check here fails closed: a package that breaks one is refused before anything is written.

// ErrSimplePackage: the archive is not a Simple test package for the platform, or not one the rehearsal can install
// without risk. Nothing was written.
var ErrSimplePackage = errors.New("not a valid Simple test package")

const (
	// simpleTestNote is the build note of build_simple.sh; a rehearsal takes only a package whose note names its
	// platform, so a release archive of the updater (no note) is never rehearsed.
	simpleTestNote = "crown-simple-test.txt"
	// simpleTestBundleID is the bundle identifier of a Simple test build on macOS (script/simple/lib.sh), not the
	// app's dev.folki.crown.
	simpleTestBundleID = "dev.folki.crown.simple-test"
	// maxHeader is how much of a program is kept to check its header.
	maxHeader = 4096
	// maxSmallFile bounds the note and Info.plist, which are read whole.
	maxSmallFile = 64 << 10
)

type execFormat int

const (
	formatPE execFormat = iota
	formatELF
	formatMachO
)

// rehearsalLayout is how a Simple test package of a platform maps onto its installation.
type rehearsalLayout struct {
	installLayout
	// legacy are the files an installation the package goes over must have: Qt's Crown or a Simple build.
	legacy []string
	// bin is the folder of the programs, resources that of the build note; "" for the top folder.
	bin, resources string
	// suffix of the programs: ".exe" on Windows.
	suffix string
	// libraries are the other files that may carry code (Windows: libcronet.dll, which ThroneCore loads).
	libraries []string
	format    execFormat
	// windowsNames: the NTFS rules for names, and no links.
	windowsNames bool
}

var rehearsalLayouts = map[string]rehearsalLayout{
	"windows-x64": {
		installLayout: installLayout{
			root:     "Crown",
			required: []string{"Crown.exe", "CrownUI.exe", "ThroneCore.exe", "libcronet.dll", simpleTestNote},
			keep:     []string{"config", "update"},
		},
		legacy:       []string{"Crown.exe", "ThroneCore.exe"},
		suffix:       ".exe",
		libraries:    []string{"libcronet.dll"},
		format:       formatPE,
		windowsNames: true,
	},
	"linux-x64": {
		installLayout: installLayout{
			root:     "Crown",
			required: []string{"Crown", "CrownUI", "ThroneCore", simpleTestNote},
			keep:     []string{"config", "update"},
		},
		legacy: []string{"Crown", "ThroneCore"},
		format: formatELF,
	},
	"macos-arm64": {
		installLayout: installLayout{
			root: "Crown.app",
			required: []string{"Contents/Info.plist", "Contents/MacOS/Crown", "Contents/MacOS/CrownUI",
				"Contents/MacOS/ThroneCore", "Contents/Resources/" + simpleTestNote},
			bundle: true,
		},
		legacy:    []string{"Contents/Info.plist", "Contents/MacOS/Crown", "Contents/MacOS/ThroneCore"},
		bin:       "Contents/MacOS",
		resources: "Contents/Resources",
		format:    formatMachO,
	},
}

// programs are the three programs of a Simple build, relative to the package's root.
func (l rehearsalLayout) programs() []string {
	var names []string
	for _, name := range []string{"Crown", "CrownUI", "ThroneCore"} {
		names = append(names, path.Join(l.bin, name+l.suffix))
	}
	return names
}

// baseline is the layout of an installation to seed: the legacy files, no build note.
func (l rehearsalLayout) baseline() installLayout {
	layout := l.installLayout
	layout.required = l.legacy
	return layout
}

// rehearsalPackage is a checked package: the archive copied into the rehearsal folder, its entries and the SHA-256
// of each of its files.
type rehearsalPackage struct {
	entries []archiveEntry
	sums    map[string]string
	copy    *os.File
}

func (p *rehearsalPackage) close() {
	name := p.copy.Name()
	p.copy.Close()
	os.Remove(name)
}

// openPackage copies archive into dir (the rehearsal folder, which only its owner can write) while hashing it, so
// that what is checked and unpacked is the file whose SHA-256 is sum, then reads it with layout. simple adds the
// checks of a Simple test build; without it the archive is a baseline to seed.
func openPackage(dir, platform, archive, sum string, layout rehearsalLayout, simple bool) (*rehearsalPackage, error) {
	if !filepath.IsAbs(archive) {
		return nil, errors.New("the package must be an absolute path")
	}
	if !sha256Pattern.MatchString(sum) {
		return nil, errors.New("no SHA-256 to check the package against")
	}
	source, err := os.Open(archive)
	if err != nil {
		return nil, err
	}
	defer source.Close()
	info, err := source.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > MaxFileSize {
		return nil, fmt.Errorf("%w: %s is not a file of 1 to %d bytes", ErrSimplePackage, archive, int64(MaxFileSize))
	}
	copied, err := os.CreateTemp(dir, rehearsalPackagePrefix)
	if err != nil {
		return nil, err
	}
	pkg := &rehearsalPackage{copy: copied}
	ok := false
	defer func() {
		if !ok {
			pkg.close()
		}
	}()
	hash := sha256.New()
	size, err := io.Copy(io.MultiWriter(copied, hash), io.LimitReader(source, MaxFileSize+1))
	if err == nil {
		err = syncFile(copied)
	}
	if err != nil {
		return nil, err
	}
	if size > MaxFileSize {
		return nil, fmt.Errorf("%w: larger than %d bytes", ErrSimplePackage, int64(MaxFileSize))
	}
	if got := hex.EncodeToString(hash.Sum(nil)); got != sum {
		return nil, fmt.Errorf("%w: its SHA-256 is %s, not %s", ErrSimplePackage, got, sum)
	}
	reader, err := zip.NewReader(copied, size)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrSimplePackage, err)
	}
	if err := layout.checkNames(reader); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrSimplePackage, err)
	}
	installLayout := layout.baseline()
	if simple {
		installLayout = layout.installLayout
	}
	pkg.entries, err = readArchive(reader, installLayout)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrSimplePackage, err)
	}
	if err := pkg.hash(layout, platform, simple); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrSimplePackage, err)
	}
	ok = true
	return pkg, nil
}

// checkNames checks every name of the archive before readArchive reads it (which checks "..", links that leave the
// root, names under a file or a link and names twice): no name may be the user's (config/, update/) or look like what
// an updater leaves (a stage, a probe, a rehearsal's folder); no two names may differ only in case, which a file system
// without case would make one; on Windows a name must be one NTFS keeps as it is, and there are no links.
func (l rehearsalLayout) checkNames(reader *zip.Reader) error {
	seen := map[string]string{}
	for _, file := range reader.File {
		name := file.Name
		if name == "__MACOSX" || strings.HasPrefix(name, "__MACOSX/") {
			if l.windowsNames {
				return fmt.Errorf("%q in a Windows package", name)
			}
			continue
		}
		rel, ok := strings.CutPrefix(name, l.root+"/")
		if !ok {
			// readArchive refuses a name outside the root, and takes the root itself.
			continue
		}
		rel = strings.TrimSuffix(rel, "/")
		if rel == "" {
			continue
		}
		parts := strings.Split(rel, "/")
		top := strings.ToLower(parts[0])
		// On every platform: Crown keeps its data there in an installation, and validate.sh refuses them in a build.
		for _, keep := range []string{"config", "update"} {
			if top == keep {
				return fmt.Errorf("%q is the user's, a package never carries it", name)
			}
		}
		for _, prefix := range []string{mergeStagePrefix, bundleStagePrefix, probePrefix, ".crown-rehearsal"} {
			if strings.HasPrefix(top, strings.ToLower(prefix)) {
				return fmt.Errorf("%q has the name of what an update leaves", name)
			}
		}
		if l.windowsNames {
			if file.Mode()&fs.ModeSymlink != 0 {
				return fmt.Errorf("%q is a link", name)
			}
			for _, part := range parts {
				if !windowsName(part) {
					return fmt.Errorf("the name %q", name)
				}
			}
		}
		// Each folder on the way too: "A/x" and "a/y" make one folder.
		for i := range parts {
			prefix := strings.Join(parts[:i+1], "/")
			key := strings.ToLower(prefix)
			if other, twice := seen[key]; twice && other != prefix {
				return fmt.Errorf("%q and %q differ only in case", other, prefix)
			}
			seen[key] = prefix
		}
	}
	return nil
}

// windowsReserved are the device names Windows takes for a file name, with any extension.
var windowsReserved = map[string]bool{
	"CON": true, "PRN": true, "AUX": true, "NUL": true, "CONIN$": true, "CONOUT$": true,
	"COM1": true, "COM2": true, "COM3": true, "COM4": true, "COM5": true, "COM6": true, "COM7": true, "COM8": true,
	"COM9": true, "LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true, "LPT5": true, "LPT6": true, "LPT7": true,
	"LPT8": true, "LPT9": true, "COM¹": true, "COM²": true, "COM³": true, "LPT¹": true, "LPT²": true, "LPT³": true,
}

// windowsName: NTFS stores part as it is. No ":" (a data stream), no character Windows refuses, no trailing dot or
// space (Windows drops them), no device name and no "~" (a short name could name another file).
func windowsName(part string) bool {
	if part == "" || strings.ContainsAny(part, `<>:"|?*~`) || strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
		return false
	}
	base, _, _ := strings.Cut(strings.ToUpper(part), ".")
	return !windowsReserved[strings.TrimRight(base, " ")]
}

// windowsCode are extensions Windows runs or loads as code.
var windowsCode = map[string]bool{
	".exe": true, ".dll": true, ".com": true, ".bat": true, ".cmd": true, ".ps1": true, ".psm1": true, ".vbs": true,
	".vbe": true, ".js": true, ".jse": true, ".wsf": true, ".wsh": true, ".msi": true, ".msp": true, ".scr": true,
	".cpl": true, ".sys": true, ".ocx": true, ".lnk": true, ".url": true, ".hta": true, ".pif": true, ".reg": true,
	".jar": true, ".appx": true, ".msix": true, ".drv": true, ".efi": true,
}

// hash reads every file of the package once, keeps its SHA-256 and checks what a Simple build must be: its three
// programs (and on Windows libcronet.dll) are files, not links, built for the platform, executable on Linux and
// macOS; no other file is code (on Windows by its extension, elsewhere by an executable bit); the build note names
// the platform; on macOS Info.plist names Crown and the test identifier.
func (p *rehearsalPackage) hash(layout rehearsalLayout, platform string, simple bool) error {
	byName := map[string]*archiveEntry{}
	for i := range p.entries {
		byName[p.entries[i].rel] = &p.entries[i]
	}
	code := map[string]bool{}
	for _, name := range append(layout.programs(), layout.libraries...) {
		code[name] = true
	}
	note := path.Join(layout.resources, simpleTestNote)
	plist := "Contents/Info.plist"
	p.sums = map[string]string{}
	heads := map[string][]byte{}
	for _, entry := range p.entries {
		if entry.kind != kindFile {
			continue
		}
		keep := 0
		switch {
		case code[entry.rel]:
			keep = maxHeader
		case entry.rel == note || (layout.bundle && entry.rel == plist):
			if entry.file.UncompressedSize64 > maxSmallFile {
				return fmt.Errorf("%s is larger than %d bytes", entry.rel, maxSmallFile)
			}
			keep = maxSmallFile
		}
		sum, head, err := hashEntry(entry.file, keep)
		if err != nil {
			return fmt.Errorf("%s: %w", entry.rel, err)
		}
		p.sums[entry.rel] = sum
		if keep > 0 {
			heads[entry.rel] = head
		}
		if !simple || code[entry.rel] {
			continue
		}
		if layout.windowsNames && windowsCode[strings.ToLower(path.Ext(entry.rel))] {
			return fmt.Errorf("%s would be code next to the programs", entry.rel)
		}
		if !layout.windowsNames && entry.perm&0o111 != 0 {
			return fmt.Errorf("%s is executable, and only the three programs may be", entry.rel)
		}
	}
	if !simple {
		return nil
	}
	for _, name := range layout.programs() {
		entry := byName[name]
		if entry == nil || entry.kind != kindFile || entry.file.UncompressedSize64 == 0 {
			return fmt.Errorf("no program %s", name)
		}
		if !layout.windowsNames && entry.perm&0o100 == 0 {
			return fmt.Errorf("%s is not executable", name)
		}
	}
	for name := range code {
		if entry := byName[name]; entry != nil {
			if entry.kind != kindFile {
				return fmt.Errorf("%s is not a file", name)
			}
			if err := checkHeader(layout.format, heads[name]); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
		}
	}
	if !hasLine(heads[note], "target: "+platform) {
		return fmt.Errorf("%s is not the note of a Simple test build for %s", note, platform)
	}
	if layout.bundle {
		squeezed := strings.Map(func(r rune) rune {
			if r == ' ' || r == '\t' || r == '\n' || r == '\r' {
				return -1
			}
			return r
		}, string(heads[plist]))
		for _, pair := range [][2]string{{"CFBundleExecutable", "Crown"}, {"CFBundleIdentifier", simpleTestBundleID},
			{"CFBundlePackageType", "APPL"}} {
			if !strings.Contains(squeezed, "<key>"+pair[0]+"</key><string>"+pair[1]+"</string>") {
				return fmt.Errorf("Info.plist: %s is not %s", pair[0], pair[1])
			}
		}
	}
	return nil
}

func hasLine(data []byte, line string) bool {
	for _, have := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
		if have == line {
			return true
		}
	}
	return false
}

// headBuffer keeps the first bytes written to it, up to its limit, and takes the rest without keeping it.
type headBuffer struct {
	bytes.Buffer
	limit int
}

func (b *headBuffer) Write(data []byte) (int, error) {
	if room := b.limit - b.Len(); room > 0 {
		b.Buffer.Write(data[:min(room, len(data))])
	}
	return len(data), nil
}

// hashEntry reads a file of the archive whole (archive/zip checks its size and CRC-32), returns its SHA-256 and its
// first keep bytes.
func hashEntry(file *zip.File, keep int) (string, []byte, error) {
	reader, err := file.Open()
	if err != nil {
		return "", nil, err
	}
	defer reader.Close()
	hash := sha256.New()
	head := &headBuffer{limit: keep}
	size, err := io.Copy(io.MultiWriter(hash, head), io.LimitReader(reader, int64(file.UncompressedSize64)+1))
	if err != nil {
		return "", nil, err
	}
	if uint64(size) != file.UncompressedSize64 {
		return "", nil, errors.New("its size is not the one the archive states")
	}
	return hex.EncodeToString(hash.Sum(nil)), head.Bytes(), nil
}

// checkHeader: head starts a program or library of the platform: PE for x86-64, ELF 64-bit little-endian for x86-64,
// Mach-O 64-bit for arm64 (no universal binary: build_simple.sh builds for one architecture).
func checkHeader(format execFormat, head []byte) error {
	switch format {
	case formatPE:
		if len(head) < 0x40 || string(head[:2]) != "MZ" {
			return errors.New("not a PE file")
		}
		offset := int(binary.LittleEndian.Uint32(head[0x3c:]))
		if offset < 0x40 || offset+6 > len(head) || string(head[offset:offset+4]) != "PE\x00\x00" {
			return errors.New("no PE header")
		}
		if machine := binary.LittleEndian.Uint16(head[offset+4:]); machine != 0x8664 {
			return fmt.Errorf("built for machine %#x, not x86-64", machine)
		}
	case formatELF:
		if len(head) < 20 || string(head[:4]) != "\x7fELF" {
			return errors.New("not an ELF file")
		}
		if head[4] != 2 || head[5] != 1 {
			return errors.New("not 64-bit little-endian")
		}
		if machine := binary.LittleEndian.Uint16(head[18:]); machine != 0x3e {
			return fmt.Errorf("built for machine %#x, not x86-64", machine)
		}
	case formatMachO:
		if len(head) < 8 || binary.LittleEndian.Uint32(head) != 0xfeedfacf {
			return errors.New("not a 64-bit Mach-O file")
		}
		if cpu := binary.LittleEndian.Uint32(head[4:]); cpu != 0x0100000c {
			return fmt.Errorf("built for CPU %#x, not arm64", cpu)
		}
	default:
		return errors.New("no format")
	}
	return nil
}

// verifyTree checks that dir holds every name of the package as the package has it: each file with its SHA-256 (the
// programs too, so their header is the one checked), each link with its target, each folder a folder; on Linux and
// macOS each program executable. It reads only; it runs nothing.
func (p *rehearsalPackage) verifyTree(dir string, layout rehearsalLayout) error {
	programs := map[string]bool{}
	for _, name := range layout.programs() {
		programs[name] = true
	}
	for _, entry := range p.entries {
		name := filepath.Join(dir, filepath.FromSlash(entry.rel))
		info, err := os.Lstat(name)
		if err != nil {
			return err
		}
		switch entry.kind {
		case kindDir:
			if info.Mode().Type() != fs.ModeDir {
				return fmt.Errorf("%s is not a folder", entry.rel)
			}
		case kindLink:
			target, err := os.Readlink(name)
			if err != nil || info.Mode().Type() != fs.ModeSymlink || filepath.ToSlash(target) != entry.link {
				return fmt.Errorf("%s is not the link of the package", entry.rel)
			}
		case kindFile:
			if !info.Mode().IsRegular() || uint64(info.Size()) != entry.file.UncompressedSize64 {
				return fmt.Errorf("%s is not the file of the package", entry.rel)
			}
			sum, err := fileSum(name)
			if err != nil {
				return err
			}
			if sum != p.sums[entry.rel] {
				return fmt.Errorf("%s differs from the package", entry.rel)
			}
			if programs[entry.rel] && !layout.windowsNames && runtime.GOOS != "windows" && info.Mode().Perm()&0o100 == 0 {
				return fmt.Errorf("%s is not executable", entry.rel)
			}
		}
	}
	return nil
}

// fileSum is the SHA-256 of a file, opened without following a link.
func fileSum(name string) (string, error) {
	file, err := openNoFollow(name, os.O_RDONLY, 0)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}
