package storage

import (
	"os"
	"path/filepath"
	"strings"
)

// fallbackMarker pins Qt's fallback from an unwritable install directory (Bootstrap.cpp, FALLBACK_MARKER).
const fallbackMarker = "config/.install-dir-unwritable"

// DataDirOptions are the inputs of Qt's ResolveDataDir.
type DataDirOptions struct {
	Args []string // the command line, without the program name
	// RelativeBase resolves a relative "-appdata <dir>" (Qt: the directory of the executable).
	RelativeBase string
	// InstallDir is the portable data root: the directory of Crown.exe.
	InstallDir string
	// UserDir is QStandardPaths::AppConfigLocation for Crown.
	UserDir string
	// ForceAppdata is NKR_CPP_USE_APPDATA (Linux packages); a portable Linux build leaves it false.
	ForceAppdata bool
	// Usable reports whether Qt could write into a config directory; nil uses a probe that writes nothing.
	Usable func(configDir string) bool
}

// DataDir is where Qt keeps its data.
type DataDir struct {
	Root       string // Qt's wd
	ConfigDir  string // Root/config
	UseAppdata bool
	AppdataDir string // the "-appdata" argument, if any
	// NeedsAdoption means Qt would copy the install config into the user directory on its next start. Go never
	// does that copy itself: the Qt client keeps its own first-start behaviour.
	NeedsAdoption bool
}

// ResolveDataDir repeats Bootstrap::ResolveDataDir without creating or writing anything.
func ResolveDataDir(o DataDirOptions) DataDir {
	var res DataDir
	for i, a := range o.Args {
		if a == "-appdata" {
			res.UseAppdata = true
			if i+1 < len(o.Args) && !strings.HasPrefix(o.Args[i+1], "-") {
				res.AppdataDir = o.Args[i+1]
			}
			break
		}
	}
	if o.ForceAppdata {
		res.UseAppdata = true
	}
	usable := o.Usable
	if usable == nil {
		usable = configDirLooksUsable
	}
	switch {
	case res.UseAppdata && res.AppdataDir != "":
		if filepath.IsAbs(res.AppdataDir) {
			res.Root = filepath.Clean(res.AppdataDir)
		} else {
			res.Root = filepath.Join(o.RelativeBase, res.AppdataDir)
		}
	case res.UseAppdata:
		res.Root = filepath.Clean(o.UserDir)
	default:
		res.Root = filepath.Clean(o.InstallDir)
		if adopted, needsCopy := adoptsUserDir(res.Root, o.UserDir, usable); adopted {
			res.Root = filepath.Clean(o.UserDir)
			res.UseAppdata = true
			res.NeedsAdoption = needsCopy
		}
	}
	res.ConfigDir = filepath.Join(res.Root, "config")
	return res
}

// adoptsUserDir mirrors AdoptUserConfigDir; needsCopy is whether Qt would still copy the install config.
func adoptsUserDir(installWd, userWd string, usable func(string) bool) (adopted, needsCopy bool) {
	if data, err := os.ReadFile(filepath.Join(userWd, filepath.FromSlash(fallbackMarker))); err == nil {
		if samePath(strings.TrimSpace(string(data)), filepath.ToSlash(installWd)) ||
			samePath(strings.TrimSpace(string(data)), installWd) {
			return true, false
		}
	}
	installConfig := filepath.Join(installWd, "config")
	if usable(installConfig) {
		return false, false
	}
	_, userErr := os.Stat(filepath.Join(userWd, "config", "crown.db"))
	_, installErr := os.Stat(filepath.Join(installConfig, "crown.db"))
	return true, userErr != nil && installErr == nil
}

// configDirLooksUsable is a read-only approximation of ConfigDirIsUsable: a missing directory counts as usable when
// its parent is a writable directory, and crown.db must open for writing.
func configDirLooksUsable(configDir string) bool {
	dir := configDir
	if _, err := os.Stat(dir); err != nil {
		dir = filepath.Dir(dir)
	}
	if !dirWritable(dir) {
		return false
	}
	db := filepath.Join(configDir, "crown.db")
	if _, err := os.Stat(db); err != nil {
		return true
	}
	f, err := os.OpenFile(db, os.O_RDWR, 0)
	if err != nil {
		return false
	}
	f.Close()
	return true
}
