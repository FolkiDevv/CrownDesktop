package update

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Rehearsing an update on a synthetic installation (FolkiDevv/CrownDesktop#309). A rehearsal puts a Simple test
// package (script/build_simple.sh, zipped) over an installation the caller made for the purpose, with the steps of the
// updater (install.go, recover.go), and keeps the old files until the result is confirmed healthy:
//
//   - The caller owns the folder: CreateRehearsal makes it new, private, with a marker that holds a random token, and
//     every later call (OpenRehearsal in another process too) needs that token. A folder inside a Crown installation,
//     or around or inside the folder of the running program, is refused; a privileged or elevated process is refused.
//   - One step at a time: Seed, Apply and Recover hold an exclusive lock of the folder, released by the kernel when
//     the process ends, killed or not. A second caller gets ErrRehearsalBusy.
//   - The package is copied into the folder while it is hashed and read only from that copy. Every name is checked
//     (checkNames, readArchive), and what a Simple build must be (rehearsal_package.go); then it is unpacked into a
//     stage and the staged files are checked against the package before any goes into place.
//   - Linux and Windows: the package goes over the folder name by name, as installMerge does; config/, update/ and any
//     name the package does not have stay (Qt's files of an earlier version are reported as Leftovers, not removed).
//     macOS: the bundle is swapped whole, as installBundle does; the user's data is not in it.
//   - Health: the installed names are checked against the package, the user's data (config/ and update/ of the
//     installation, and Data()) against what it was before, then the caller's HealthCheck. Only then is the stage
//     marked confirmed and removed. Nothing is ever run from the installation.
//   - A failure, a cancelled context or an unhealthy result puts the old installation back, and the rehearsal checks
//     it is the one it was, file by file. A step killed halfway leaves its stage: Apply refuses until Recover has
//     rolled it back, or, when it was confirmed, removed it.
//
// A rehearsal never writes outside its folder, never downloads, never asks for privileges and never touches the
// stages of the updater: its stages have names of their own, next to the installation, not in it.

const (
	rehearsalFormat        = 1
	rehearsalMarker        = ".crown-rehearsal"
	rehearsalStagePrefix   = ".crown-rehearsal-update-"
	rehearsalPackagePrefix = ".crown-rehearsal-package-"
	rehearsalInstall       = "install"
	rehearsalData          = "data"
	maxMarkerSize          = 4096

	// stageConfirmed marks a stage whose result was confirmed healthy: Recover keeps the update and removes it.
	stageConfirmed = "confirmed"
	confirmation   = "confirmed\n"
	// stageOrigin holds the identity of the bundle that was at its name before the swap.
	stageOrigin = "origin"
	// stageUndoneBundle receives the update's bundle when the old one comes back.
	stageUndoneBundle = "undone.app"
)

var (
	// ErrRehearsalRoot: the folder is not one this caller made for a rehearsal, or is in a place a rehearsal must not
	// write. Nothing was written.
	ErrRehearsalRoot = errors.New("not a rehearsal folder this caller owns")
	// ErrRehearsalBusy: another step holds the rehearsal's folder.
	ErrRehearsalBusy = errors.New("another rehearsal step holds the folder")
	// ErrRehearsalPrivileged: the process runs with privileges (root, setuid, capabilities, an elevated token).
	ErrRehearsalPrivileged = errors.New("refusing to rehearse with privileges")
)

// HealthError: the package went into place, but the result was not healthy; the old installation is back.
type HealthError struct{ Err error }

func (e *HealthError) Error() string { return "the installed package is not healthy: " + e.Err.Error() }
func (e *HealthError) Unwrap() error { return e.Err }

// HealthCheck confirms an installed package, before the old files go. It gets the installation; it is the caller's,
// and whatever it runs, the rehearsal does not.
type HealthCheck func(ctx context.Context, installation string) error

// RehearsalResult is a confirmed rehearsal.
type RehearsalResult struct {
	Installation string
	// Leftovers are names of the installation the package does not have, the top one of each (Linux and Windows):
	// files of the version it replaced, Qt's among them. They stay.
	Leftovers []string
}

// Rehearsal is a rehearsal folder of its caller.
type Rehearsal struct {
	root, platform, token string
	layout                rehearsalLayout
}

type rehearsalMarkerFile struct {
	Format   int    `json:"format"`
	Platform string `json:"platform"`
	Token    string `json:"token"`
}

// RehearsalPlatforms are the platforms a rehearsal takes.
func RehearsalPlatforms() []string {
	var names []string
	for name := range rehearsalLayouts {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// CreateRehearsal makes root, which must not exist, the rehearsal folder of platform for its caller: root/install
// gets the installation (Seed), root/data stands for the user's data outside it. Token says how to open it again.
func CreateRehearsal(root, platform string) (*Rehearsal, error) {
	layout, root, err := rehearsalPlace(root, platform)
	if err != nil {
		return nil, err
	}
	token := make([]byte, 16)
	if _, err := rand.Read(token); err != nil {
		return nil, err
	}
	r := &Rehearsal{root: root, platform: platform, token: hex.EncodeToString(token), layout: layout}
	// Mkdir fails on anything already there: the folder is this caller's from its first moment.
	if err := os.Mkdir(root, 0o700); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrRehearsalRoot, err)
	}
	data, err := json.Marshal(rehearsalMarkerFile{Format: rehearsalFormat, Platform: platform, Token: r.token})
	if err != nil {
		return nil, err
	}
	if err := writeNew(filepath.Join(root, rehearsalMarker), data); err != nil {
		return nil, err
	}
	for _, name := range []string{rehearsalInstall, rehearsalData} {
		if err := os.Mkdir(filepath.Join(root, name), 0o700); err != nil {
			return nil, err
		}
	}
	return r, nil
}

// OpenRehearsal opens a folder CreateRehearsal made for platform, with its token.
func OpenRehearsal(root, platform, token string) (*Rehearsal, error) {
	layout, root, err := rehearsalPlace(root, platform)
	if err != nil {
		return nil, err
	}
	r := &Rehearsal{root: root, platform: platform, token: token, layout: layout}
	if err := r.check(); err != nil {
		return nil, err
	}
	return r, nil
}

// Root, Token, Platform, Installation and Data: where the rehearsal is, and how to open it again.
func (r *Rehearsal) Root() string     { return r.root }
func (r *Rehearsal) Token() string    { return r.token }
func (r *Rehearsal) Platform() string { return r.platform }
func (r *Rehearsal) Installation() string {
	return filepath.Join(r.root, rehearsalInstall, r.layout.root)
}
func (r *Rehearsal) Data() string { return filepath.Join(r.root, rehearsalData) }

// rehearsalPlace checks the platform, the process and where root is; it returns root with its parent's links
// resolved.
func rehearsalPlace(root, platform string) (rehearsalLayout, string, error) {
	layout, ok := rehearsalLayouts[platform]
	if !ok {
		return layout, "", fmt.Errorf("no rehearsal for platform %q", platform)
	}
	if err := rehearsalSupported(); err != nil {
		return layout, "", err
	}
	if rehearsalPrivileged() {
		return layout, "", ErrRehearsalPrivileged
	}
	if !filepath.IsAbs(root) {
		return layout, "", fmt.Errorf("%w: %s is not an absolute path", ErrRehearsalRoot, root)
	}
	root = filepath.Clean(root)
	base := filepath.Base(root)
	if base == "." || base == ".." || filepath.Dir(root) == root {
		return layout, "", fmt.Errorf("%w: %s", ErrRehearsalRoot, root)
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(root))
	if err != nil {
		return layout, "", fmt.Errorf("%w: %v", ErrRehearsalRoot, err)
	}
	root = filepath.Join(parent, base)
	// Never in or around the running program's folder: in Crown, that is the installation.
	program, err := os.Executable()
	if err == nil {
		program, err = filepath.EvalSymlinks(program)
	}
	if err != nil {
		return layout, "", fmt.Errorf("%w: the running program's folder is unknown: %v", ErrRehearsalRoot, err)
	}
	if within(root, filepath.Dir(program)) || within(filepath.Dir(program), root) {
		return layout, "", fmt.Errorf("%w: %s and the running program's folder overlap", ErrRehearsalRoot, root)
	}
	// Never inside an installation of Crown, or a bundle.
	for dir := parent; ; dir = filepath.Dir(dir) {
		if looksInstalled(dir) {
			return layout, "", fmt.Errorf("%w: %s is inside an installation (%s)", ErrRehearsalRoot, root, dir)
		}
		if filepath.Dir(dir) == dir {
			break
		}
	}
	return layout, root, nil
}

// within: name is dir or inside it.
func within(name, dir string) bool {
	rel, err := filepath.Rel(dir, name)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// looksInstalled: dir is an application bundle or holds the programs of Crown, Qt's or the Simple build's.
func looksInstalled(dir string) bool {
	if strings.EqualFold(filepath.Ext(dir), ".app") {
		return true
	}
	regular := func(name string) bool {
		info, err := os.Lstat(filepath.Join(dir, name))
		return err == nil && info.Mode().IsRegular()
	}
	return (regular("Crown") && regular("ThroneCore")) || (regular("Crown.exe") && regular("ThroneCore.exe")) ||
		regular(filepath.Join("Contents", "MacOS", "Crown"))
}

// writeNew writes a file that must not exist, on disk before it returns.
func writeNew(name string, data []byte) error {
	file, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	if err == nil {
		err = syncFile(file)
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	return err
}

// readSmall reads a file of a folder of the rehearsal's, at most limit bytes, without following a link.
func readSmall(name string, limit int64) ([]byte, error) {
	info, err := os.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || !private(info) {
		return nil, fmt.Errorf("%s is not a file of this user's own", name)
	}
	file, err := openNoFollow(name, os.O_RDONLY, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s is larger than %d bytes", name, limit)
	}
	return data, nil
}

// realFolder: name is a folder itself, not a link or a junction, and this user's.
func realFolder(name string) error {
	info, err := os.Lstat(name)
	if err != nil {
		return err
	}
	if info.Mode().Type() != fs.ModeDir || !ownedByUser(info) {
		return fmt.Errorf("%w: %s is not a folder of this user's own", ErrRehearsalRoot, name)
	}
	return nil
}

// check: the folder is still the caller's: a private folder with the marker of this platform and token, install/ and
// data/ folders in it.
func (r *Rehearsal) check() error {
	info, err := os.Lstat(r.root)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrRehearsalRoot, err)
	}
	if info.Mode().Type() != fs.ModeDir || !private(info) {
		return fmt.Errorf("%w: %s is not a private folder of this user's own", ErrRehearsalRoot, r.root)
	}
	data, err := readSmall(filepath.Join(r.root, rehearsalMarker), maxMarkerSize)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrRehearsalRoot, err)
	}
	var marker rehearsalMarkerFile
	if err := json.Unmarshal(data, &marker); err != nil || marker.Format != rehearsalFormat ||
		marker.Platform != r.platform || len(marker.Token) != 32 ||
		subtle.ConstantTimeCompare([]byte(marker.Token), []byte(r.token)) != 1 {
		return fmt.Errorf("%w: the marker of %s is not this caller's for %s", ErrRehearsalRoot, r.root, r.platform)
	}
	for _, name := range []string{rehearsalInstall, rehearsalData} {
		if err := realFolder(filepath.Join(r.root, name)); err != nil {
			return err
		}
	}
	return nil
}

// begin takes the folder for one step: no privileges, the lock, the marker.
func (r *Rehearsal) begin() (unlock func(), err error) {
	if rehearsalPrivileged() {
		return nil, ErrRehearsalPrivileged
	}
	if err := r.check(); err != nil {
		return nil, err
	}
	unlock, err = lockRoot(r.root)
	if err != nil {
		return nil, err
	}
	if err := r.check(); err != nil {
		unlock()
		return nil, err
	}
	return unlock, nil
}

// noStage: no earlier step left a stage or a copy of a package.
func (r *Rehearsal) noStage() error {
	entries, err := os.ReadDir(r.root)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if stageSuffix(name, rehearsalStagePrefix) || stageSuffix(name, rehearsalStagePrefix+trashInfix) ||
			stageSuffix(name, rehearsalPackagePrefix) {
			return fmt.Errorf("%w: %s", ErrStageLeft, filepath.Join(r.root, name))
		}
	}
	return nil
}

// Seed puts the baseline archive (sum: its SHA-256) where the installation goes: the version a rehearsal updates
// from, Qt's or a Simple build. There must be no installation yet.
func (r *Rehearsal) Seed(archive, sum string) error {
	unlock, err := r.begin()
	if err != nil {
		return err
	}
	defer unlock()
	if err := r.noStage(); err != nil {
		return err
	}
	target := r.Installation()
	if there, err := exists(target); there || err != nil {
		if err == nil {
			err = fmt.Errorf("%s is there already", target)
		}
		return err
	}
	pkg, err := openPackage(r.root, r.platform, archive, sum, r.layout, false)
	if err != nil {
		return err
	}
	defer pkg.close()
	stage, err := os.MkdirTemp(r.root, rehearsalStagePrefix)
	if err != nil {
		return err
	}
	unlockStage, err := lockStage(stage)
	if err != nil {
		trashStage(stage)
		return err
	}
	defer unlockStage()
	fresh := filepath.Join(stage, stageNew)
	if r.layout.bundle {
		fresh = filepath.Join(stage, stageNewBundle)
	}
	crashPoint()
	if err := os.Mkdir(fresh, 0o755); err != nil {
		trashStage(stage)
		return err
	}
	if err := unpack(pkg.entries, fresh); err != nil {
		trashStage(stage)
		return err
	}
	crashPoint()
	if err := rename(fresh, target); err != nil {
		trashStage(stage)
		return err
	}
	return trashStage(stage)
}

// Apply rehearses the update to the Simple test package archive (sum: its SHA-256) over the installation, and keeps
// it only when it is healthy (health may be nil). On an error the installation is as it was: a *DamagedError says
// it could not be put back, and its stage is left for Recover.
func (r *Rehearsal) Apply(ctx context.Context, archive, sum string, health HealthCheck) (*RehearsalResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	unlock, err := r.begin()
	if err != nil {
		return nil, err
	}
	defer unlock()
	if err := r.noStage(); err != nil {
		return nil, err
	}
	target := r.Installation()
	if err := realFolder(filepath.Dir(target)); err != nil {
		return nil, err
	}
	if err := realFolder(target); err != nil {
		return nil, err
	}
	if err := checkInstallation(r.layout.baseline(), target); err != nil {
		return nil, err
	}
	pkg, err := openPackage(r.root, r.platform, archive, sum, r.layout, true)
	if err != nil {
		return nil, err
	}
	defer pkg.close()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !r.layout.bundle {
		if err := caseClashes(target, pkg.entries); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrSimplePackage, err)
		}
	}
	before, err := stableManifest(func() (map[string]treeItem, error) { return treeManifest(target, nil) })
	if err != nil {
		return nil, err
	}
	data, err := stableManifest(r.userData)
	if err != nil {
		return nil, err
	}
	a := &applying{r: r, ctx: ctx, pkg: pkg, target: target, before: before, data: data, health: health}
	if r.layout.bundle {
		err = a.bundle()
	} else {
		err = a.merge()
	}
	if err != nil {
		return nil, err
	}
	result := &RehearsalResult{Installation: target}
	if !r.layout.bundle {
		result.Leftovers = leftovers(target, pkg.entries, r.layout.installLayout)
	}
	return result, nil
}

// applying is one Apply.
type applying struct {
	r      *Rehearsal
	ctx    context.Context
	pkg    *rehearsalPackage
	target string
	// before is the installation, data the user's data, before the step.
	before, data map[string]treeItem
	health       HealthCheck
}

// unpack writes the package under dir, which this step made empty, checking the context between names.
func (a *applying) unpack(dir string) error {
	for i := range a.pkg.entries {
		if err := a.ctx.Err(); err != nil {
			return err
		}
		if err := unpack(a.pkg.entries[i:i+1], dir); err != nil {
			return err
		}
	}
	return a.pkg.verifyTree(dir, a.r.layout)
}

// confirm checks the installed package, the user's data and the caller's check before committing the update.
func (a *applying) confirm(stage string) error {
	if err := a.ctx.Err(); err != nil {
		return err
	}
	if err := settle(func() error { return a.pkg.verifyTree(a.target, a.r.layout) }); err != nil {
		return &HealthError{Err: err}
	}
	var err error
	if a.health != nil {
		err = a.health(a.ctx, a.target)
	}
	if ctxErr := a.ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if err != nil {
		return &HealthError{Err: err}
	}
	// After the caller's check: it must not have changed the user's data either.
	err = settle(func() error {
		data, err := a.r.userData()
		if err != nil {
			return err
		}
		if diff := diffManifest(data, a.data); diff != "" {
			return fmt.Errorf("the user's data changed: %s", diff)
		}
		return nil
	})
	if ctxErr := a.ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if err != nil {
		return &HealthError{Err: err}
	}
	return a.publishMarker(stage, stageConfirmed, confirmation)
}

// settleAttempts and settleDelay: how long a check of the files waits for them to settle. A scanner (an antivirus on
// Windows) may hold a file a moment after it changed, or put a copy of its own next to it; a difference that stays is
// reported. Tests shorten the wait.
var (
	settleAttempts = 8
	settleDelay    = 40 * time.Millisecond
)

// settle runs check until it passes, settleAttempts times at most, waiting longer each time.
func settle(check func() error) error {
	var err error
	for attempt := 1; attempt <= settleAttempts; attempt++ {
		if err = check(); err == nil {
			return nil
		}
		if attempt < settleAttempts {
			time.Sleep(settleDelay * time.Duration(attempt))
		}
	}
	return err
}

// stableManifest takes a manifest until two in a row agree: what the step compares with later must not be a moment
// of a scanner's.
func stableManifest(take func() (map[string]treeItem, error)) (map[string]treeItem, error) {
	var result map[string]treeItem
	err := settle(func() error {
		first, err := take()
		if err != nil {
			return err
		}
		second, err := take()
		if err != nil {
			return err
		}
		if diff := diffManifest(second, first); diff != "" {
			return fmt.Errorf("the files keep changing: %s", diff)
		}
		result = second
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// The health check can change paths while we hold the locks. Recheck the rehearsal
// (including install/), stage and target just as on restart before writing anything back.
func (a *applying) rollback(stage string) error {
	if err := a.r.check(); err != nil {
		return err
	}
	if ok, err := privateFolder(stage); err != nil {
		return err
	} else if !ok {
		return fmt.Errorf("%w: missing stage %s", ErrRehearsalRoot, stage)
	}
	if err := realFolder(a.target); err != nil {
		// A bundle can be absent between the two renames when a swap is unavailable.
		if !a.r.layout.bundle || !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	if a.r.layout.bundle {
		_, err := restoreBundle(a.target, stage)
		return err
	}
	_, err := rollbackMerge(a.target, stage, a.r.layout.installLayout)
	return err
}

// Keep the stage for Recover unless both the installation and the user's data are as they were.
func (a *applying) fail(stage string, cause error) error {
	rollback := a.rollback(stage)
	if rollback == nil {
		rollback = a.sameAsBefore()
	}
	if rollback != nil {
		return &DamagedError{Err: cause, Rollback: rollback, Kept: stage}
	}
	trashStage(stage)
	return cause
}

func (a *applying) sameAsBefore() error {
	return settle(a.sameAsBeforeOnce)
}

func (a *applying) sameAsBeforeOnce() error {
	after, err := treeManifest(a.target, nil)
	if err != nil {
		return err
	}
	if diff := diffManifest(after, a.before); diff != "" {
		return fmt.Errorf("the installation is not the one it was: %s", diff)
	}
	data, err := a.r.userData()
	if err != nil {
		return err
	}
	if diff := diffManifest(data, a.data); diff != "" {
		return fmt.Errorf("the user's data is not what it was: %s", diff)
	}
	return nil
}

// publishMarker leaves only a temporary file if killed during the write. The rename publishes the complete
// identity before a swap, or commits the update after the last cancellation check.
func (a *applying) publishMarker(stage, marker, value string) error {
	name := filepath.Join(stage, marker)
	tmp := name + ".tmp"
	crashPoint()
	if err := writeNew(tmp, []byte(value)); err != nil {
		return err
	}
	crashPoint()
	if err := a.ctx.Err(); err != nil {
		return err
	}
	return rename(tmp, name)
}

// merge puts the package over the folder name by name, as installMerge does, and keeps what it replaced in its stage
// until the result is healthy.
func (a *applying) merge() error {
	stage, err := os.MkdirTemp(a.r.root, rehearsalStagePrefix)
	if err != nil {
		return err
	}
	unlockStage, err := lockStage(stage)
	if err != nil {
		trashStage(stage)
		return err
	}
	defer unlockStage()
	fresh := filepath.Join(stage, stageNew)
	old := filepath.Join(stage, stageOld)
	var added *os.File
	// Closed however the step ends, as the system closes it when the process is killed.
	defer func() {
		if added != nil {
			added.Close()
		}
	}()
	fail := func(cause error) error {
		if added != nil {
			added.Close()
			added = nil
		}
		return a.fail(stage, cause)
	}
	crashPoint()
	if err := os.Mkdir(fresh, 0o755); err != nil {
		return fail(err)
	}
	crashPoint()
	if err := os.Mkdir(old, 0o700); err != nil {
		return fail(err)
	}
	if err := a.unpack(fresh); err != nil {
		return fail(err)
	}
	if err := a.ctx.Err(); err != nil {
		return fail(err)
	}
	crashPoint()
	added, err = os.OpenFile(filepath.Join(stage, stageAdded), os.O_WRONLY|os.O_CREATE|os.O_EXCL|os.O_APPEND, 0o600)
	if err != nil {
		added = nil
		return fail(err)
	}
	m := &merger{target: a.target, fresh: fresh, old: old, added: added}
	for _, entry := range a.pkg.entries {
		if err := a.ctx.Err(); err != nil {
			return fail(err)
		}
		if err := m.put(entry); err != nil {
			return fail(err)
		}
	}
	err = added.Close()
	added = nil
	if err != nil {
		return fail(err)
	}
	if err := a.confirm(stage); err != nil {
		return fail(err)
	}
	// Confirmed: a stage that cannot go now goes with the next Recover, which keeps the update.
	trashStage(stage)
	return nil
}

// bundle swaps the package's bundle for the installation, as installBundle does, and keeps the old one in its stage
// until the result is healthy. Before the swap the stage records which folder the old bundle is, so that a step killed
// at any point can tell which bundle is which.
func (a *applying) bundle() error {
	stage, err := os.MkdirTemp(a.r.root, rehearsalStagePrefix)
	if err != nil {
		return err
	}
	unlockStage, err := lockStage(stage)
	if err != nil {
		trashStage(stage)
		return err
	}
	defer unlockStage()
	fresh := filepath.Join(stage, stageNewBundle)
	old := filepath.Join(stage, stageOldBundle)
	fail := func(cause error) error {
		return a.fail(stage, cause)
	}
	crashPoint()
	if err := os.Mkdir(fresh, 0o755); err != nil {
		return fail(err)
	}
	if err := a.unpack(fresh); err != nil {
		return fail(err)
	}
	origin, err := fileIdentity(a.target)
	if err != nil {
		return fail(err)
	}
	if err := a.publishMarker(stage, stageOrigin, origin); err != nil {
		return fail(err)
	}
	if err := a.ctx.Err(); err != nil {
		return fail(err)
	}
	crashPoint()
	if err := exchange(fresh, a.target); err != nil {
		crashPoint()
		if err := rename(a.target, old); err != nil {
			return fail(err)
		}
		crashPoint()
		if err := rename(fresh, a.target); err != nil {
			return fail(err)
		}
	}
	if err := a.confirm(stage); err != nil {
		return fail(err)
	}
	trashStage(stage)
	return nil
}

// restoreBundle puts the bundle that was at target before the step of stage back, found by the identity the stage
// recorded: at target already, in new.app after a swap, or in old.app after the first of two renames. What is at
// target instead goes into the stage. Each action leaves a state the next run recognises.
func restoreBundle(target, stage string) (changed bool, err error) {
	data, err := readSmall(filepath.Join(stage, stageOrigin), maxMarkerSize)
	if errors.Is(err, fs.ErrNotExist) {
		// Killed before the identity was on disk: nothing was swapped yet.
		return false, nil
	}
	if err != nil {
		return false, err
	}
	origin := string(data)
	is := func(name string) (bool, error) {
		id, err := fileIdentity(name)
		if notThere(err) {
			return false, nil
		}
		return err == nil && id == origin, err
	}
	if at, err := is(target); at || err != nil {
		return false, err
	}
	fresh := filepath.Join(stage, stageNewBundle)
	source := ""
	for _, name := range []string{fresh, filepath.Join(stage, stageOldBundle)} {
		at, err := is(name)
		if err != nil {
			return false, err
		}
		if at {
			source = name
			break
		}
	}
	if source == "" {
		return false, fmt.Errorf("the bundle that was at %s is not in %s", target, stage)
	}
	targetThere, err := exists(target)
	if err != nil {
		return false, err
	}
	if targetThere {
		if source == fresh {
			crashPoint()
			if exchange(fresh, target) == nil {
				return true, nil
			}
		}
		undone := filepath.Join(stage, stageUndoneBundle)
		if there, err := exists(undone); there || err != nil {
			if err == nil {
				err = fmt.Errorf("%s is there already", undone)
			}
			return false, err
		}
		crashPoint()
		if err := rename(target, undone); err != nil {
			return false, err
		}
		changed = true
	}
	crashPoint()
	if err := rename(source, target); err != nil {
		return changed, err
	}
	return true, nil
}

// Recover finishes what a killed step left in the folder: a confirmed stage goes and the update stays; any other
// stage is rolled back. It returns whether the installation changed. A stage it cannot put back stays, with a
// *DamagedError.
func (r *Rehearsal) Recover() (bool, error) {
	unlock, err := r.begin()
	if err != nil {
		return false, err
	}
	defer unlock()
	entries, err := os.ReadDir(r.root)
	if err != nil {
		return false, err
	}
	var errs []error
	changed := false
	for _, entry := range entries {
		name := filepath.Join(r.root, entry.Name())
		switch {
		case stageSuffix(entry.Name(), rehearsalStagePrefix+trashInfix):
			if ok, err := privateFolder(name); ok && err == nil {
				crashPoint()
				if err := os.RemoveAll(name); err != nil {
					errs = append(errs, err)
				}
			}
		case stageSuffix(entry.Name(), rehearsalPackagePrefix):
			if info, err := os.Lstat(name); err == nil && info.Mode().IsRegular() && ownedByUser(info) {
				crashPoint()
				if err := os.Remove(name); err != nil {
					errs = append(errs, err)
				}
			}
		case stageSuffix(entry.Name(), rehearsalStagePrefix):
			stageChanged, err := r.recoverStage(name)
			changed = changed || stageChanged
			if err != nil {
				errs = append(errs, err)
			}
		}
	}
	return changed, errors.Join(errs...)
}

func (r *Rehearsal) recoverStage(stage string) (bool, error) {
	if ok, err := privateFolder(stage); !ok || err != nil {
		return false, fmt.Errorf("%s is left alone: %v", stage, err)
	}
	unlock, err := lockStage(stage)
	if err != nil {
		return false, fmt.Errorf("%s is left alone: %w", stage, err)
	}
	defer unlock()
	confirmed, err := readSmall(filepath.Join(stage, stageConfirmed), maxMarkerSize)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	if string(confirmed) == confirmation {
		return false, trashStage(stage)
	}
	var changed bool
	if r.layout.bundle {
		changed, err = restoreBundle(r.Installation(), stage)
	} else {
		if err := realFolder(r.Installation()); err != nil {
			// A killed Seed can leave a stage before it creates the installation. It never saves or adds names.
			if errors.Is(err, fs.ErrNotExist) {
				old, oldErr := exists(filepath.Join(stage, stageOld))
				added, addedErr := exists(filepath.Join(stage, stageAdded))
				if !old && !added && oldErr == nil && addedErr == nil {
					return false, trashStage(stage)
				}
			}
			return false, err
		}
		changed, err = rollbackMerge(r.Installation(), stage, r.layout.installLayout)
	}
	if err != nil {
		return changed, &DamagedError{Err: errors.New("a rehearsal was cut short"), Rollback: err, Kept: stage}
	}
	return changed, trashStage(stage)
}

// caseClashes: no name of the package is in the installation in another case. On a file system without case the
// update would replace that name, and putting it back would bring it back in the package's case.
func caseClashes(target string, entries []archiveEntry) error {
	listings := map[string]map[string]string{}
	for _, entry := range entries {
		dir, base := path.Dir(entry.rel), path.Base(entry.rel)
		names, ok := listings[dir]
		if !ok {
			names = map[string]string{}
			list, err := os.ReadDir(filepath.Join(target, filepath.FromSlash(dir)))
			if err != nil && !notThere(err) {
				return err
			}
			for _, item := range list {
				names[strings.ToLower(item.Name())] = item.Name()
			}
			listings[dir] = names
		}
		if have, ok := names[strings.ToLower(base)]; ok && have != base {
			return fmt.Errorf("%s is %s in the installation", entry.rel, path.Join(dir, have))
		}
	}
	return nil
}

// leftovers lists the names of the installation the package does not have, the top one of each, without the user's.
func leftovers(target string, entries []archiveEntry, layout installLayout) []string {
	kinds := map[string]entryKind{}
	for _, entry := range entries {
		kinds[entry.rel] = entry.kind
	}
	var result []string
	var walk func(rel string)
	walk = func(rel string) {
		list, err := os.ReadDir(filepath.Join(target, filepath.FromSlash(rel)))
		if err != nil {
			return
		}
		for _, item := range list {
			child := path.Join(rel, item.Name())
			if rel == "" && keepName(layout, item.Name()) {
				continue
			}
			kind, ok := kinds[child]
			if !ok {
				result = append(result, child)
				continue
			}
			if kind == kindDir && item.Type() == fs.ModeDir {
				walk(child)
			}
		}
	}
	walk("")
	sort.Strings(result)
	return result
}

func keepName(layout installLayout, name string) bool {
	for _, keep := range layout.keep {
		if strings.EqualFold(keep, name) {
			return true
		}
	}
	return false
}

// userData is the user's data the rehearsal must leave as it is: config/ and update/ of the installation and Data().
func (r *Rehearsal) userData() (map[string]treeItem, error) {
	result := map[string]treeItem{}
	data, err := treeManifest(r.Data(), nil)
	if err != nil {
		return nil, err
	}
	for name, item := range data {
		result["data/"+name] = item
	}
	if len(r.layout.keep) == 0 {
		return result, nil
	}
	install, err := treeManifest(r.Installation(), func(rel string) bool {
		top, _, _ := strings.Cut(rel, "/")
		return keepName(r.layout.installLayout, top)
	})
	if err != nil {
		return nil, err
	}
	for name, item := range install {
		result["install/"+name] = item
	}
	return result, nil
}

// treeItem is one name of a tree: its kind, mode, size and SHA-256 or link target.
type treeItem struct {
	kind string
	mode fs.FileMode
	size int64
	sum  string
	link string
}

// treeManifest lists everything under root, links not followed; include, when set, picks the names.
func treeManifest(root string, include func(rel string) bool) (map[string]treeItem, error) {
	result := map[string]treeItem{}
	// A name that is gone by the time it is read was a scanner's copy, or is missing: the comparison tells.
	gone := func(err error) bool { return errors.Is(err, fs.ErrNotExist) }
	err := filepath.WalkDir(root, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			if gone(err) && name != root {
				return nil
			}
			return err
		}
		rel, err := filepath.Rel(root, name)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if include != nil && !include(rel) {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := entry.Info()
		if gone(err) {
			return nil
		}
		if err != nil {
			return err
		}
		item := treeItem{mode: info.Mode()}
		switch info.Mode().Type() {
		case fs.ModeDir:
			item.kind = "folder"
		case fs.ModeSymlink:
			item.kind = "link"
			if item.link, err = os.Readlink(name); gone(err) {
				return nil
			} else if err != nil {
				return err
			}
		case 0:
			item.kind = "file"
			item.size = info.Size()
			if item.sum, err = fileSum(name); gone(err) {
				return nil
			} else if err != nil {
				return err
			}
		default:
			item.kind = "other"
		}
		result[rel] = item
		return nil
	})
	return result, err
}

// diffManifest says how got differs from want, a few names of it; "" when it does not.
func diffManifest(got, want map[string]treeItem) string {
	var problems []string
	for name, item := range want {
		if have, ok := got[name]; !ok {
			problems = append(problems, "missing "+name)
		} else if have != item {
			problems = append(problems, "changed "+name)
		}
	}
	for name := range got {
		if _, ok := want[name]; !ok {
			problems = append(problems, "new "+name)
		}
	}
	if len(problems) == 0 {
		return ""
	}
	sort.Strings(problems)
	if len(problems) > 5 {
		problems = append(problems[:5], fmt.Sprintf("and %d more", len(problems)-5))
	}
	return strings.Join(problems, ", ")
}
