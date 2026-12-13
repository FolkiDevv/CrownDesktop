package update

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// Recovering from an interrupted installation (FolkiDevv/CrownDesktop#121). The step of install.go can be killed
// halfway (power off, OOM) and leave its stage behind: on Linux <installation>/.crown-update-N/ with the archive
// unpacked in new/ and the replaced names in old/ (moved aside, or a second name of what is still in place), on macOS
// <folder>/.Crown-update-N/ next to the bundle, with new.app, and old.app when the step renamed instead of swapping.
// At its next start Crown runs Recover through a copy of ThroneCore, as it runs the step:
//
//   - When every name of the update is in place (the step was killed while removing its stage), the update is done and
//     only the stage goes.
//   - Otherwise the update is rolled back: what the step moved aside comes back with a rename, over the new name, and
//     the names it added go. Crown then restarts into the old version and offers the update again. The unpacked files
//     not yet in place are never used to finish the job.
//
// Every action is a rename or a removal whose result the next run recognises, so a recovery killed in turn goes on
// where it stopped. Recovery acts only on what a step creates: stages whose names it gives, and inside a stage on
// names it finds there, never through a link, never on config/ or update/. A stage whose lock another step holds is
// left alone. The step of Crown 1.0.0-pre.1 kept no list of added names: after its stage they stay.

// Exit codes of RunRecover.
const (
	// RecoverOK: nothing in the installation changed; whatever an interrupted update left is gone.
	RecoverOK = 0
	// RecoverFailed: the arguments, or a stage recovery could not read or did not recognise; it stays.
	RecoverFailed = 2
	// RecoverDamaged: putting the old files back failed; they stay in the stage named.
	RecoverDamaged = 4
	// RecoverRestored: the old files are back; the running Crown may be from the new ones and is to restart.
	RecoverRestored = 5
)

const (
	mergeStagePrefix  = ".crown-update-"
	bundleStagePrefix = ".Crown-update-"
	probePrefix       = ".crown-update-probe-"
	trashInfix        = "trash-"

	stageNew       = "new"
	stageOld       = "old"
	stageNewBundle = "new.app"
	stageOldBundle = "old.app"
	// stageAdded lists the names the step put where there was none.
	stageAdded = "added"
	// stageLock is held by the step, or by a recovery, that works on the stage.
	stageLock = "lock"
	// stageUndone receives a folder of the update that stood where the installation had a file or a link.
	stageUndone = "undone"
)

// crashPoint runs before each step that changes the installation or a stage. Tests stop the step there, as a kill
// would: what the step leaves is what Recover finds at the next start.
var crashPoint = func() {}

// errStageBusy: another step or recovery holds the stage's lock.
var errStageBusy = errors.New("another update step is using it")

// trashName is where a stage goes before it is removed.
func trashName(stage string) string {
	base := filepath.Base(stage)
	return filepath.Join(filepath.Dir(stage), strings.Replace(base, "-update-", "-update-"+trashInfix, 1))
}

// trashStage removes a stage the installation needs nothing from any more. It is renamed first, at once: a stage whose
// removal was cut short must never look like an interrupted step.
func trashStage(stage string) error {
	trash := trashName(stage)
	crashPoint()
	if err := os.Rename(stage, trash); err != nil {
		fmt.Fprintf(os.Stderr, "update: could not remove %s: %v\n", stage, err)
		return err
	}
	crashPoint()
	if err := os.RemoveAll(trash); err != nil {
		fmt.Fprintf(os.Stderr, "update: could not remove %s: %v\n", trash, err)
		return err
	}
	return nil
}

// stageSuffix is the random part MkdirTemp and CreateTemp give a name: digits.
func stageSuffix(name, prefix string) bool {
	rest, ok := strings.CutPrefix(name, prefix)
	if !ok || rest == "" {
		return false
	}
	for _, c := range rest {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// notThere: nothing is at the name, or a file stands where the name has a folder.
func notThere(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

// lstatDir: what is at name is a folder itself, not a link to one. A name that is not there is (false, nil).
func lstatDir(name string) (bool, error) {
	info, err := os.Lstat(name)
	if notThere(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.IsDir() {
		return false, fmt.Errorf("%s is not a folder", name)
	}
	return true, nil
}

// privateFolder: what is at name is a folder of this user that no one else may write, as the step makes its stage
// and old/. A stage another user made (an installation in a folder others may write) is never acted on.
func privateFolder(name string) (bool, error) {
	info, err := os.Lstat(name)
	if notThere(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.IsDir() || !private(info) {
		return false, fmt.Errorf("%s is not a folder of this user's own", name)
	}
	return true, nil
}

// exists: there is something at name, a link counted as itself.
func exists(name string) (bool, error) {
	_, err := os.Lstat(name)
	if notThere(err) {
		return false, nil
	}
	return err == nil, err
}

// realFolders: every folder on the way from root to rel is a folder itself, not a link, and this user's: no one else
// can swap it for a link between this check and the change.
func realFolders(root, rel string) bool {
	dir := path.Dir(rel)
	if dir == "." {
		return true
	}
	current := root
	for _, part := range strings.Split(dir, "/") {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if err != nil || !info.IsDir() || !ownedByUser(info) {
			return false
		}
	}
	return true
}

// validRel: rel is a clean relative name inside the installation, and not one of the names it keeps.
func validRel(rel string, layout installLayout) bool {
	if rel == "" || rel == "." || path.IsAbs(rel) || path.Clean(rel) != rel || rel == ".." || strings.HasPrefix(rel, "../") ||
		strings.ContainsAny(rel, "\\\x00") {
		return false
	}
	top, _, _ := strings.Cut(rel, "/")
	return !contains(layout.keep, top)
}

// mergeDone: the step put every name of the archive in place before it was killed. new/ keeps the archive's folders
// once their files have moved out: none of its files is left, and each of its folders is a folder of the installation.
// A stage being rolled back never looks done: the name whose step failed or was cut short is not in place, and a
// rollback puts no file into new/ and makes no folder.
func mergeDone(target, stage string) bool {
	fresh := filepath.Join(stage, stageNew)
	if ok, err := lstatDir(fresh); err != nil {
		return false
	} else if !ok {
		// The removal of the stage of a finished step was cut short (Crown 1.0.0-pre.1 removed it in place).
		return true
	}
	done := true
	err := filepath.WalkDir(fresh, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() {
			done = false
			return filepath.SkipAll
		}
		rel, err := filepath.Rel(fresh, name)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		if ok, err := lstatDir(filepath.Join(target, rel)); !ok || err != nil {
			done = false
			return filepath.SkipAll
		}
		return nil
	})
	return done && err == nil
}

// readAdded reads the stage's list of added names, the valid ones; a line cut short by a power off is skipped.
func readAdded(stage string, layout installLayout) ([]string, error) {
	name := filepath.Join(stage, stageAdded)
	info, err := os.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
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
	var names []string
	reader := bufio.NewReader(io.LimitReader(file, 64<<20))
	for {
		line, err := reader.ReadString('\n')
		if rel, unquoteErr := strconv.Unquote(strings.TrimSuffix(line, "\n")); unquoteErr == nil && validRel(rel, layout) {
			names = append(names, rel)
		}
		if err == io.EOF {
			return names, nil
		}
		if err != nil {
			return nil, err
		}
	}
}

// rollbackMerge puts the installation at target back as it was before the step of stage: the names the step added
// go, the last first, and what it moved aside comes back. Each action leaves a state the next run recognises, so it
// can be killed and run again. changed: something in the installation changed.
func rollbackMerge(target, stage string, layout installLayout) (changed bool, err error) {
	old := filepath.Join(stage, stageOld)
	if _, err := privateFolder(old); err != nil {
		return false, err
	}
	added, err := readAdded(stage, layout)
	if err != nil {
		return false, err
	}
	var errs []error
	for i := len(added) - 1; i >= 0; i-- {
		removed, err := removeAdded(target, old, added[i])
		changed = changed || removed
		if err != nil {
			errs = append(errs, err)
		}
	}
	if ok, err := lstatDir(old); err != nil {
		errs = append(errs, err)
	} else if ok {
		restorer := &restorer{target: target, stage: stage, layout: layout}
		if err := restorer.restore(""); err != nil {
			errs = append(errs, err)
		}
		changed = changed || restorer.changed
	}
	return changed, errors.Join(errs...)
}

// removeAdded removes rel from the installation: a name the step added. A folder goes only when it is empty: what a
// later step put in it went first.
func removeAdded(target, old, rel string) (bool, error) {
	// It was there before, after all: what is in old/ comes back over it.
	if there, err := exists(filepath.Join(old, filepath.FromSlash(rel))); there || err != nil {
		return false, err
	}
	if !realFolders(target, rel) {
		return false, nil
	}
	name := filepath.Join(target, filepath.FromSlash(rel))
	if there, err := exists(name); !there || err != nil {
		return false, err
	}
	crashPoint()
	if err := os.Remove(name); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		// A folder with something else in it stays.
		if info, statErr := os.Lstat(name); statErr == nil && info.IsDir() {
			fmt.Fprintf(os.Stderr, "update: %s is not empty, it stays\n", name)
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// restorer moves what the step moved aside, old/rel, back to rel in the installation.
type restorer struct {
	target, stage string
	layout        installLayout
	changed       bool
}

// restore puts back what is in old/rel, a folder of old/ that is a folder of the installation too (old/ itself for "").
func (r *restorer) restore(rel string) error {
	entries, err := os.ReadDir(filepath.Join(r.stage, stageOld, filepath.FromSlash(rel)))
	if err != nil {
		return err
	}
	var errs []error
	for _, entry := range entries {
		child := path.Join(rel, entry.Name())
		if rel == "" && contains(r.layout.keep, entry.Name()) {
			errs = append(errs, fmt.Errorf("%s is not something the update moves aside", child))
			continue
		}
		if err := r.restoreName(child); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (r *restorer) restoreName(rel string) error {
	from := filepath.Join(r.stage, stageOld, filepath.FromSlash(rel))
	to := filepath.Join(r.target, filepath.FromSlash(rel))
	fromInfo, err := os.Lstat(from)
	if err != nil {
		return err
	}
	toInfo, err := os.Lstat(to)
	toThere := err == nil
	if err != nil && !notThere(err) {
		return err
	}
	// The step gave rel a second name, old/rel, and was stopped before the rename over rel: what was there is there
	// still. old/rel goes with the stage.
	if toThere && !fromInfo.IsDir() && os.SameFile(fromInfo, toInfo) {
		return nil
	}
	// A folder of old/ that is a folder of the installation as well holds what moved aside from inside it; it must be
	// this user's, so that no one else can swap it for a link meanwhile.
	if fromInfo.IsDir() && toThere && toInfo.IsDir() {
		if !ownedByUser(toInfo) {
			return fmt.Errorf("%s is not this user's", to)
		}
		return r.restore(rel)
	}
	// What is at rel now is the update's: what was there before is in old/rel. A rename replaces a file or a link
	// with a file or a link. A folder of the update there, made where the installation had a file or a link, holds
	// only the update's names: it moves into the stage, which goes. A folder coming back needs the name free.
	switch {
	case toThere && toInfo.IsDir():
		aside := filepath.Join(r.stage, stageUndone, filepath.FromSlash(rel))
		crashPoint()
		if err := os.MkdirAll(filepath.Dir(aside), 0o700); err != nil {
			return err
		}
		crashPoint()
		if err := rename(to, aside); err != nil {
			return err
		}
		r.changed = true
	case toThere && fromInfo.IsDir():
		crashPoint()
		if err := os.Remove(to); err != nil {
			return err
		}
		r.changed = true
	}
	crashPoint()
	if err := rename(from, to); err != nil {
		return err
	}
	r.changed = true
	return nil
}

// Recover finishes or rolls back what an interrupted step left in the installation at target (as Install takes it)
// for platform: every stage there, and the probe files a step writes. It returns whether the installation changed.
// A stage it cannot resolve stays: a DamagedError when putting back failed, another error when it does not recognise
// the stage.
func Recover(platform, target string) (bool, error) {
	layout, ok := installLayouts[platform]
	if !ok {
		return false, fmt.Errorf("no installation in place for platform %q", platform)
	}
	if !filepath.IsAbs(target) {
		return false, errors.New("the installation must be an absolute path")
	}
	target = filepath.Clean(target)
	folder, prefix := target, mergeStagePrefix
	if layout.bundle {
		if filepath.Ext(target) != ".app" {
			return false, fmt.Errorf("%s is not an application bundle", target)
		}
		// The bundle itself is missing when the step was killed between its two renames (no swap).
		folder, prefix = filepath.Dir(target), bundleStagePrefix
	}
	if ok, err := lstatDir(folder); !ok {
		if err == nil {
			err = fmt.Errorf("no folder %s", folder)
		}
		return false, err
	}
	if ok, err := lstatDir(target); err != nil {
		return false, err
	} else if ok {
		removeProbes(target)
	}
	entries, err := os.ReadDir(folder)
	if err != nil {
		return false, err
	}
	var errs []error
	changed := false
	for _, entry := range entries {
		name := filepath.Join(folder, entry.Name())
		switch {
		case stageSuffix(entry.Name(), prefix+trashInfix):
			if ok, err := privateFolder(name); ok && err == nil {
				crashPoint()
				if err := os.RemoveAll(name); err != nil {
					errs = append(errs, err)
				}
			}
		case stageSuffix(entry.Name(), prefix):
			stageChanged, err := recoverStage(layout, target, name)
			changed = changed || stageChanged
			if err != nil {
				errs = append(errs, err)
			}
		}
	}
	return changed, errors.Join(errs...)
}

// removeProbes removes the files probeWritable leaves in the installation when it is killed: in a bundle's top
// folder one would break its signature.
func removeProbes(target string) {
	entries, err := os.ReadDir(target)
	if err != nil {
		return
	}
	for _, entry := range entries {
		info, err := entry.Info()
		if stageSuffix(entry.Name(), probePrefix) && err == nil && info.Mode().IsRegular() && ownedByUser(info) {
			crashPoint()
			os.Remove(filepath.Join(target, entry.Name()))
		}
	}
}

// recoverStage finishes or rolls back the step whose stage it is, under its lock.
func recoverStage(layout installLayout, target, stage string) (bool, error) {
	if ok, err := privateFolder(stage); !ok || err != nil {
		return false, fmt.Errorf("%s is left alone: %v", stage, err)
	}
	unlock, err := lockStage(stage)
	if err != nil {
		return false, fmt.Errorf("%s is left alone: %w", stage, err)
	}
	defer unlock()
	if layout.bundle {
		return recoverBundle(target, stage)
	}
	if mergeDone(target, stage) {
		return false, trashStage(stage)
	}
	changed, err := rollbackMerge(target, stage, layout)
	if err != nil {
		return changed, &DamagedError{Err: errors.New("an update was cut short"), Rollback: err, Kept: stage}
	}
	return changed, trashStage(stage)
}

// recoverBundle: the step swaps two bundles in one call, new.app and target, or, without the swap, with two renames,
// target to old.app and new.app to target.
func recoverBundle(target, stage string) (bool, error) {
	old := filepath.Join(stage, stageOldBundle)
	fresh := filepath.Join(stage, stageNewBundle)
	oldThere, err := lstatDir(old)
	if err != nil {
		return false, fmt.Errorf("%s is left alone: %w", stage, err)
	}
	if !oldThere {
		// Killed before the swap or the first rename, or after the swap: a whole bundle is at target, the old one or
		// the update, and new.app holds the other.
		return false, trashStage(stage)
	}
	targetThere, err := exists(target)
	if err != nil {
		return false, err
	}
	freshThere, err := exists(fresh)
	if err != nil {
		return false, err
	}
	switch {
	case targetThere && !freshThere:
		// Both renames were done: the update is in place.
		return false, trashStage(stage)
	case !targetThere:
		// Killed between the renames: the old bundle goes back.
		crashPoint()
		if err := rename(old, target); err != nil {
			return false, &DamagedError{Err: errors.New("an update was cut short"), Rollback: err, Kept: stage}
		}
		return true, trashStage(stage)
	default:
		// A bundle at target and both in the stage: not a state a step leaves, perhaps another bundle's stage.
		return false, fmt.Errorf("%s is left alone: it holds two bundles while %s is there", stage, target)
	}
}

// RunRecover is ThroneCore --crown-update-recover <platform> <target>; it returns the exit code and writes what it did
// and why it failed to out.
func RunRecover(args []string, out io.Writer) int {
	if len(args) != 2 {
		fmt.Fprintln(out, "usage: --crown-update-recover <platform> <target>")
		return RecoverFailed
	}
	if privileged() {
		fmt.Fprintln(out, "update: refusing to recover with privileges; run an unprivileged copy of the core")
		return RecoverFailed
	}
	changed, err := Recover(args[0], args[1])
	if err != nil {
		fmt.Fprintln(out, "update:", err)
	}
	var damaged *DamagedError
	switch {
	case errors.As(err, &damaged):
		return RecoverDamaged
	case changed:
		fmt.Fprintln(out, "update: an interrupted update was rolled back, the old files are back")
		return RecoverRestored
	case err != nil:
		return RecoverFailed
	default:
		return RecoverOK
	}
}
