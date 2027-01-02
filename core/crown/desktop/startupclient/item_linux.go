package startupclient

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

type loginItem struct {
	path, entry string
}

// A portable archive, AppImage mount or build tree is not an installation.
// Only a system-installed Simple desktop launcher for this exact binary
// qualifies. The per-user entry has its own ID, distinct from Qt's.
func Installed() Item {
	exe, err := os.Executable()
	if err != nil || os.Geteuid() == 0 || os.Getuid() != os.Geteuid() || os.Getenv("APPIMAGE") != "" {
		return nil
	}
	if exe != "/opt/crown-simple/Crown" && exe != "/usr/lib/crown-simple/Crown" {
		return nil
	}
	dir := filepath.Dir(exe)
	launcher := "/usr/share/applications/dev.folki.crown.simple-test.desktop"
	for _, path := range []string{exe, filepath.Join(dir, "CrownUI"), filepath.Join(dir, "ThroneCore"), launcher} {
		if !ownedPath(path, 0, false) {
			return nil
		}
		st, err := os.Lstat(path)
		if err != nil || !st.Mode().IsRegular() || st.Size() == 0 ||
			(path == launcher && st.Size() > 64<<10) || (path != launcher && st.Mode().Perm()&0111 == 0) {
			return nil
		}
	}
	text, err := os.ReadFile(launcher)
	if err != nil || !strings.Contains(string(text), "\nExec="+exe+"\n") {
		return nil
	}
	config, err := os.UserConfigDir()
	if err != nil || !filepath.IsAbs(config) || !ownedPath(config, os.Geteuid(), true) {
		return nil
	}
	return loginItem{filepath.Join(config, "autostart", filepath.Base(launcher)),
		"[Desktop Entry]\nType=Application\nName=Crown Simple Test\nExec=" + exe + " -tray\nTerminal=false\n"}
}

// Refuse symlinks and writable shared parents. Root-owned ancestors of
// the private configuration directory are allowed.
func ownedPath(path string, uid int, dir bool) bool {
	for {
		st, err := os.Lstat(path)
		if err != nil || dir != st.IsDir() || st.Mode()&os.ModeSymlink != 0 || st.Mode().Perm()&0022 != 0 {
			return false
		}
		owner := int(st.Sys().(*syscall.Stat_t).Uid)
		if owner != uid && owner != 0 {
			return false
		}
		if path == "/" {
			return true
		}
		path = filepath.Dir(path)
		dir = true
	}
}

func (item loginItem) Enabled() (bool, error) {
	dir := filepath.Dir(item.path)
	if _, err := os.Lstat(dir); errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if !ownedPath(dir, os.Geteuid(), true) {
		return false, errConflict
	}
	st, err := os.Lstat(item.path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil || !st.Mode().IsRegular() || st.Size() != int64(len(item.entry)) ||
		int(st.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() || st.Sys().(*syscall.Stat_t).Nlink != 1 {
		return false, errConflict
	}
	body, err := os.ReadFile(item.path)
	if err != nil || string(body) != item.entry {
		return false, errConflict
	}
	return true, nil
}

func (item loginItem) Set(on bool) error {
	if Installed() != item {
		return errConflict
	}
	if enabled, err := item.Enabled(); err != nil || enabled == on {
		return errConflict
	}
	if !on {
		return os.Remove(item.path)
	}
	dir := filepath.Dir(item.path)
	if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	if !ownedPath(dir, os.Geteuid(), true) {
		return errConflict
	}
	// Publish a complete file exclusively, never truncate a different entry.
	f, err := os.CreateTemp(dir, ".crown-simple-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(item.entry)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Link(f.Name(), item.path)
}
