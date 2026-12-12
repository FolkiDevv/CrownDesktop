package update

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// Installing an update on Linux and macOS (FolkiDevv/CrownDesktop#80). Windows has its installer; on Linux and macOS
// the release is a zip that Crown verified against the SHA-256 of its version file. Crown runs a copy of ThroneCore, unprivileged, with
// --crown-update-install (RunInstall); it puts the archive over the installation while Crown still runs, and Crown
// restarts into it. A running program keeps the files it opened: a rename replaces a name, not an open file.
//
//   - Linux: the Crown/ folder of the archive goes over the folder of the Crown executable, file by file. Only the
//     archive's names are touched: config/ and update/ (the data of a portable installation) and anything else in the
//     folder stay. Every file replaced is first moved aside, and put back if a later step fails.
//   - macOS: Crown.app is replaced whole, so its ad-hoc signature stays sealed: the new bundle is unpacked next to the
//     old one, and two renames swap them.
//
// Nothing is written when the installation is not writable for this user (ErrNotWritable): Crown then saves the
// archive to the downloads folder, as before #80. The step refuses to run with privileges (a setuid or setcap core):
// root would write wherever the arguments say.

// Exit codes of RunInstall.
const (
	InstallOK = 0
	// InstallFailed: nothing installed, the installation is as it was.
	InstallFailed = 2
	// InstallNotWritable: this user cannot write the installation; nothing changed.
	InstallNotWritable = 3
	// InstallDamaged: a step failed and putting the old files back failed too.
	InstallDamaged = 4
)

const (
	// MaxInstallFiles and MaxInstallBytes bound what an archive may unpack to: a release has a few hundred files and
	// a few hundred megabytes.
	MaxInstallFiles = 20000
	MaxInstallBytes = 2 << 30
	maxLinkTarget   = 1024
)

// rename is os.Rename; tests make it fail.
var rename = os.Rename

// ErrNotWritable: this user cannot write the installation, and it is as it was.
var ErrNotWritable = errors.New("the installation is not writable for this user")

// DamagedError is a failure after the installation was changed, when putting it back failed too. The old files stay
// in Kept.
type DamagedError struct {
	Err      error
	Rollback error
	Kept     string
}

func (e *DamagedError) Error() string {
	return fmt.Sprintf("%v; putting the old files back failed: %v; they are in %s", e.Err, e.Rollback, e.Kept)
}

// removeStage removes the folder a step unpacked into, unless the old files it holds could not be put back.
func removeStage(stage string, err error) {
	var damaged *DamagedError
	if errors.As(err, &damaged) {
		return
	}
	if removeErr := os.RemoveAll(stage); removeErr != nil {
		fmt.Fprintf(os.Stderr, "update: could not remove %s: %v\n", stage, removeErr)
	}
}

func (e *DamagedError) Unwrap() error { return e.Err }

// installLayout is how a platform's archive maps onto its installation.
type installLayout struct {
	// root is the archive's top folder.
	root string
	// required are files under root an archive and an installation of Crown both have.
	required []string
	// bundle replaces the installation whole (macOS); otherwise file by file.
	bundle bool
	// keep are top-level names of the installation an archive never replaces.
	keep []string
}

var installLayouts = map[string]installLayout{
	"linux-x64": {
		root:     "Crown",
		required: []string{"Crown", "ThroneCore"},
		keep:     []string{"config", "update"},
	},
	"macos-arm64": {
		root:     "Crown.app",
		required: []string{"Contents/Info.plist", "Contents/MacOS/Crown", "Contents/MacOS/ThroneCore"},
		bundle:   true,
	},
}

type entryKind int

const (
	kindDir entryKind = iota
	kindFile
	kindLink
)

// archiveEntry is one name the archive installs, relative to its root.
type archiveEntry struct {
	rel  string
	kind entryKind
	perm fs.FileMode
	link string
	file *zip.File
}

// Install puts the archive of platform over the installation at target: the folder of the Crown executable on Linux,
// the Crown.app bundle on macOS. The archive must have the SHA-256 sum (lowercase hex); it is read once, from the file
// that was hashed.
func Install(platform, archive, sum, target string) error {
	layout, ok := installLayouts[platform]
	if !ok {
		return fmt.Errorf("no installation in place for platform %q", platform)
	}
	if !filepath.IsAbs(archive) || !filepath.IsAbs(target) {
		return errors.New("the archive and the installation must be absolute paths")
	}
	target = filepath.Clean(target)
	if err := checkInstallation(layout, target); err != nil {
		return err
	}
	file, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer file.Close()
	size, err := checkSum(file, sum)
	if err != nil {
		return err
	}
	reader, err := zip.NewReader(file, size)
	if err != nil {
		return fmt.Errorf("the archive: %w", err)
	}
	entries, err := readArchive(reader, layout)
	if err != nil {
		return fmt.Errorf("the archive: %w", err)
	}
	if layout.bundle {
		return installBundle(entries, target)
	}
	return installMerge(entries, target)
}

// checkInstallation: target is an installation of Crown, not a folder an argument named by mistake.
func checkInstallation(layout installLayout, target string) error {
	info, err := os.Lstat(target)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a folder", target)
	}
	if layout.bundle && filepath.Ext(target) != ".app" {
		return fmt.Errorf("%s is not an application bundle", target)
	}
	for _, name := range layout.required {
		info, err := os.Lstat(filepath.Join(target, filepath.FromSlash(name)))
		if err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("%s is not an installation of Crown: no %s", target, name)
		}
	}
	return nil
}

func checkSum(file *os.File, sum string) (int64, error) {
	if len(sum) != 64 {
		return 0, errors.New("no SHA-256 to check the archive against")
	}
	hash := sha256.New()
	size, err := io.Copy(hash, file)
	if err != nil {
		return 0, fmt.Errorf("the archive: %w", err)
	}
	if got := hex.EncodeToString(hash.Sum(nil)); got != strings.ToLower(sum) {
		return 0, fmt.Errorf("the archive's SHA-256 is %s, not %s", got, sum)
	}
	return size, nil
}

// readArchive lists what the archive installs. Every name must lie under the layout's root folder, without "..", and
// every link must point inside it; a name under a file or link, a name twice, or another kind of file is an error.
// macOS metadata (__MACOSX/) and the names layout.keep are skipped.
func readArchive(reader *zip.Reader, layout installLayout) ([]archiveEntry, error) {
	byName := make(map[string]*archiveEntry)
	var entries []*archiveEntry
	var total uint64
	for _, file := range reader.File {
		name := file.Name
		if name == "__MACOSX" || strings.HasPrefix(name, "__MACOSX/") {
			continue
		}
		if strings.ContainsAny(name, "\\\x00") {
			return nil, fmt.Errorf("the name %q", name)
		}
		if name == layout.root || name == layout.root+"/" {
			continue
		}
		rel, ok := strings.CutPrefix(name, layout.root+"/")
		if !ok {
			return nil, fmt.Errorf("%q is outside %s/", name, layout.root)
		}
		mode := file.Mode()
		isDir := mode.IsDir() || strings.HasSuffix(rel, "/")
		rel = strings.TrimSuffix(rel, "/")
		if rel == "" || path.IsAbs(rel) || path.Clean(rel) != rel || rel == ".." || strings.HasPrefix(rel, "../") {
			return nil, fmt.Errorf("the name %q", name)
		}
		if top, _, _ := strings.Cut(rel, "/"); contains(layout.keep, top) {
			continue
		}
		if byName[rel] != nil {
			return nil, fmt.Errorf("%q is in the archive twice", name)
		}
		entry := &archiveEntry{rel: rel, perm: mode.Perm(), file: file}
		switch {
		case isDir:
			entry.kind = kindDir
		case mode&fs.ModeSymlink != 0:
			entry.kind = kindLink
			link, err := readLink(file)
			if err != nil {
				return nil, fmt.Errorf("%q: %w", name, err)
			}
			if link == "" || path.IsAbs(link) || strings.ContainsAny(link, "\\\x00") {
				return nil, fmt.Errorf("%q links to %q", name, link)
			}
			if resolved := path.Join(path.Dir(rel), link); resolved == ".." || strings.HasPrefix(resolved, "../") {
				return nil, fmt.Errorf("%q links outside %s/: %q", name, layout.root, link)
			}
			entry.link = link
		case mode.Type() == 0:
			entry.kind = kindFile
			if file.UncompressedSize64 > MaxInstallBytes {
				return nil, fmt.Errorf("%q is larger than %d bytes", name, MaxInstallBytes)
			}
			total += file.UncompressedSize64
		default:
			return nil, fmt.Errorf("%q is neither a file, a folder nor a link", name)
		}
		byName[rel] = entry
		entries = append(entries, entry)
		if len(entries) > MaxInstallFiles || total > MaxInstallBytes {
			return nil, fmt.Errorf("more than %d files or %d bytes", MaxInstallFiles, MaxInstallBytes)
		}
	}
	// Nothing may go under a file or a link: writing there would follow the link out of the installation. A folder
	// the archive leaves implicit becomes an entry of its own, so the installation's folder is checked before
	// anything goes in it.
	for _, entry := range entries {
		for dir := path.Dir(entry.rel); dir != "."; dir = path.Dir(dir) {
			parent := byName[dir]
			if parent == nil {
				parent = &archiveEntry{rel: dir, kind: kindDir, perm: 0o755}
				byName[dir] = parent
				entries = append(entries, parent)
			}
			if parent.kind != kindDir {
				return nil, fmt.Errorf("%q is under a file or a link", entry.rel)
			}
		}
	}
	for _, name := range layout.required {
		if entry := byName[name]; entry == nil || entry.kind != kindFile {
			return nil, fmt.Errorf("no %s/%s", layout.root, name)
		}
	}
	// Parents first: a name sorts after its folder.
	sort.Slice(entries, func(i, j int) bool { return entries[i].rel < entries[j].rel })
	result := make([]archiveEntry, len(entries))
	for i, entry := range entries {
		result[i] = *entry
	}
	return result, nil
}

func contains(names []string, name string) bool {
	for _, n := range names {
		if n == name {
			return true
		}
	}
	return false
}

func readLink(file *zip.File) (string, error) {
	if file.UncompressedSize64 > maxLinkTarget {
		return "", errors.New("a link target too long")
	}
	reader, err := file.Open()
	if err != nil {
		return "", err
	}
	defer reader.Close()
	data, err := io.ReadAll(io.LimitReader(reader, maxLinkTarget+1))
	if err != nil {
		return "", err
	}
	if len(data) > maxLinkTarget {
		return "", errors.New("a link target too long")
	}
	return string(data), nil
}

// unpack writes the entries under dir, which this process just created empty.
func unpack(entries []archiveEntry, dir string) error {
	for _, entry := range entries {
		name := filepath.Join(dir, filepath.FromSlash(entry.rel))
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			return err
		}
		switch entry.kind {
		case kindDir:
			if err := os.Mkdir(name, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
				return err
			}
		case kindLink:
			if err := os.Symlink(entry.link, name); err != nil {
				return err
			}
		case kindFile:
			if err := unpackFile(entry, name); err != nil {
				return fmt.Errorf("%s: %w", entry.rel, err)
			}
		}
	}
	return nil
}

func unpackFile(entry archiveEntry, name string) error {
	// No setuid, setgid or sticky bit and no write for the group or others from an archive; the owner can always read
	// and write what it unpacked.
	perm := entry.perm&0o755 | 0o600
	reader, err := entry.file.Open()
	if err != nil {
		return err
	}
	defer reader.Close()
	out, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	// archive/zip checks the size and the CRC-32 as the file is read.
	_, err = io.Copy(out, io.LimitReader(reader, int64(entry.file.UncompressedSize64)+1))
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	// The umask may have cut the mode.
	return os.Chmod(name, perm)
}

// notWritable maps a failure to write into target to ErrNotWritable.
func notWritable(err error) error {
	if errors.Is(err, fs.ErrPermission) || isReadOnlyFS(err) {
		return fmt.Errorf("%w: %v", ErrNotWritable, err)
	}
	return err
}

// probeWritable creates and removes a file in dir.
func probeWritable(dir string) error {
	probe, err := os.CreateTemp(dir, ".crown-update-probe-")
	if err != nil {
		return notWritable(err)
	}
	name := probe.Name()
	probe.Close()
	return os.Remove(name)
}

// installBundle swaps the bundle at target for the archive's: unpacked into a folder next to it, then two renames.
func installBundle(entries []archiveEntry, target string) (err error) {
	parent := filepath.Dir(target)
	stage, err := os.MkdirTemp(parent, ".Crown-update-")
	if err != nil {
		return notWritable(err)
	}
	defer func() { removeStage(stage, err) }()
	// Moving a folder to another parent rewrites its "..": the bundle itself must be writable too.
	if err := probeWritable(target); err != nil {
		return err
	}
	fresh := filepath.Join(stage, "new.app")
	if err := os.Mkdir(fresh, 0o755); err != nil {
		return err
	}
	if err := unpack(entries, fresh); err != nil {
		return err
	}
	old := filepath.Join(stage, "old.app")
	if err := rename(target, old); err != nil {
		return notWritable(err)
	}
	if err := rename(fresh, target); err != nil {
		if rollback := rename(old, target); rollback != nil {
			return &DamagedError{Err: err, Rollback: rollback, Kept: stage}
		}
		return err
	}
	return nil
}

// installMerge puts the archive's names over the folder at target, one at a time. A name already there moves aside
// first; if a step fails, every step done is undone in reverse.
func installMerge(entries []archiveEntry, target string) (err error) {
	stage, err := os.MkdirTemp(target, ".crown-update-")
	if err != nil {
		return notWritable(err)
	}
	defer func() { removeStage(stage, err) }()
	// Every folder that gets a name must be writable, before anything is written.
	probed := map[string]bool{".": true}
	for _, entry := range entries {
		for dir := path.Dir(entry.rel); !probed[dir]; dir = path.Dir(dir) {
			probed[dir] = true
			info, err := os.Lstat(filepath.Join(target, filepath.FromSlash(dir)))
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return err
			}
			if info.IsDir() {
				if err := probeWritable(filepath.Join(target, filepath.FromSlash(dir))); err != nil {
					return err
				}
			}
		}
	}
	fresh := filepath.Join(stage, "new")
	old := filepath.Join(stage, "old")
	if err := os.Mkdir(fresh, 0o755); err != nil {
		return err
	}
	if err := os.Mkdir(old, 0o700); err != nil {
		return err
	}
	if err := unpack(entries, fresh); err != nil {
		return err
	}
	merge := &merger{target: target, fresh: fresh, old: old}
	for _, entry := range entries {
		if err := merge.put(entry); err != nil {
			if rollback := merge.undo(); rollback != nil {
				return &DamagedError{Err: err, Rollback: rollback, Kept: stage}
			}
			return notWritable(err)
		}
	}
	return nil
}

type mergeStep struct {
	rel string
	// movedAside: what was at rel is in old/rel.
	movedAside bool
}

type merger struct {
	target, fresh, old string
	done               []mergeStep
}

func (m *merger) path(root, rel string) string {
	return filepath.Join(root, filepath.FromSlash(rel))
}

// moveAside moves what is at rel in the installation to old/rel.
func (m *merger) moveAside(rel string) error {
	if err := os.MkdirAll(filepath.Dir(m.path(m.old, rel)), 0o700); err != nil {
		return err
	}
	return rename(m.path(m.target, rel), m.path(m.old, rel))
}

func (m *merger) put(entry archiveEntry) error {
	dest := m.path(m.target, entry.rel)
	info, err := os.Lstat(dest)
	exists := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if entry.kind == kindDir {
		// A folder stays and gets the archive's names; a file or link in its place moves aside.
		if exists && info.IsDir() {
			return nil
		}
		if exists {
			if err := m.moveAside(entry.rel); err != nil {
				return err
			}
		}
		if err := os.Mkdir(dest, 0o755); err != nil {
			if exists {
				m.done = append(m.done, mergeStep{rel: entry.rel, movedAside: true})
			}
			return err
		}
		m.done = append(m.done, mergeStep{rel: entry.rel, movedAside: exists})
		return nil
	}
	if exists {
		if err := m.moveAside(entry.rel); err != nil {
			return err
		}
	}
	if err := rename(m.path(m.fresh, entry.rel), dest); err != nil {
		if exists {
			m.done = append(m.done, mergeStep{rel: entry.rel, movedAside: true})
		}
		return err
	}
	m.done = append(m.done, mergeStep{rel: entry.rel, movedAside: exists})
	return nil
}

// undo reverses the steps done, the last first: what was put in place goes, what moved aside comes back.
func (m *merger) undo() error {
	var errs []error
	for i := len(m.done) - 1; i >= 0; i-- {
		step := m.done[i]
		dest := m.path(m.target, step.rel)
		// What a later step put inside a new folder is gone by now, so the folder is empty.
		if err := os.Remove(dest); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
			continue
		}
		if step.movedAside {
			if err := rename(m.path(m.old, step.rel), dest); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

// RunInstall is ThroneCore --crown-update-install <platform> <archive> <sha256> <target>; it returns the exit code
// and writes why it failed to errOut.
func RunInstall(args []string, errOut io.Writer) int {
	if len(args) != 4 {
		fmt.Fprintln(errOut, "usage: --crown-update-install <platform> <archive> <sha256> <target>")
		return InstallFailed
	}
	if privileged() {
		fmt.Fprintln(errOut, "update: refusing to install with privileges; run an unprivileged copy of the core")
		return InstallFailed
	}
	err := Install(args[0], args[1], args[2], args[3])
	if err == nil {
		return InstallOK
	}
	fmt.Fprintln(errOut, "update:", err)
	var damaged *DamagedError
	switch {
	case errors.As(err, &damaged):
		return InstallDamaged
	case errors.Is(err, ErrNotWritable):
		return InstallNotWritable
	default:
		return InstallFailed
	}
}
