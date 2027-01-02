package startupclient

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// The per-user Inno installation in script/simple/windows is separate
// from Crown's Qt installation, scheduled tasks and legacy Run value.
const (
	appID        = "AFBDBDDE-602F-4E65-AED6-F66C93E10D00"
	uninstallKey = `Software\Microsoft\Windows\CurrentVersion\Uninstall\{` + appID + `}_is1`
	runKey       = `Software\Microsoft\Windows\CurrentVersion\Run`
	itemName     = "Crown Simple Test"
)

type loginItem string

func Installed() Item {
	exe, err := os.Executable()
	if err != nil || filepath.Base(exe) != "Crown.exe" || !filepath.IsAbs(exe) || len(filepath.VolumeName(exe)) != 2 ||
		strings.ContainsAny(exe, "\"\r\n%") || windows.GetCurrentProcessToken().IsElevated() {
		return nil
	}
	local, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
	if err != nil || !strings.EqualFold(local, os.Getenv("LOCALAPPDATA")) {
		return nil
	}
	dir := filepath.Dir(exe)
	programs := filepath.Join(local, "Programs")
	rel, err := filepath.Rel(programs, dir)
	if err != nil || !filepath.IsLocal(rel) || rel == "." {
		return nil
	}
	for path := dir; ; path = filepath.Dir(path) {
		st, err := os.Lstat(path)
		if err != nil || !st.IsDir() || st.Sys().(*syscall.Win32FileAttributeData).FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			return nil
		}
		if strings.EqualFold(path, local) {
			break
		}
		if path == filepath.Dir(path) {
			return nil
		}
	}
	marker := filepath.Join(dir, ".crown-simple-test-install")
	for _, path := range []string{exe, filepath.Join(dir, "CrownUI.exe"), filepath.Join(dir, "ThroneCore.exe"), marker} {
		st, err := os.Lstat(path)
		if err != nil || !st.Mode().IsRegular() || st.Size() == 0 || (path == marker && st.Size() > 256) {
			return nil
		}
	}
	body, err := os.ReadFile(marker)
	if err != nil || string(body) != appID+"\r\nCrown Simple test install, see crown-simple-test.txt\r\n" {
		return nil
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, uninstallKey, registry.QUERY_VALUE)
	if err != nil {
		return nil
	}
	defer k.Close()
	path, kind, err := k.GetStringValue("InstallLocation")
	if err != nil || kind != registry.SZ || !strings.EqualFold(filepath.Clean(path), dir) {
		return nil
	}
	cmd := loginItem(`"` + exe + `" -tray`)
	if len(cmd) > 260 {
		return nil
	}
	return cmd
}

func (item loginItem) read(k registry.Key) (bool, error) {
	value, kind, err := k.GetStringValue(itemName)
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	if err != nil || kind != registry.SZ || value != string(item) {
		return false, errConflict
	}
	return true, nil
}

func (item loginItem) Enabled() (bool, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer k.Close()
	return item.read(k)
}

func (item loginItem) Set(on bool) error {
	if Installed() != item {
		return errConflict
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE|registry.SET_VALUE)
	if errors.Is(err, registry.ErrNotExist) && on {
		k, _, err = registry.CreateKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE|registry.SET_VALUE)
	}
	if err != nil {
		return err
	}
	defer k.Close()
	if enabled, err := item.read(k); err != nil || enabled == on {
		return errConflict
	}
	if on {
		return k.SetStringValue(itemName, string(item))
	}
	return k.DeleteValue(itemName)
}
