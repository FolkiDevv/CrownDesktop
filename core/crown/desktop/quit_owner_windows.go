package desktop

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"ThroneCore/internal/ipc"

	"golang.org/x/sys/windows"
)

var errQuitOwner = errors.New("library owner not confirmed")

// QuitLibraryOwner sends one installer request to the specified process.
// Never use claim or forward here: neither a new owner nor a new token is
// an acceptable substitute if the selected instance exits.
func QuitLibraryOwner(pidText string, vm bool) error {
	id, err := strconv.ParseUint(pidText, 10, 32)
	if err != nil || strconv.IntSize != 64 || id == 0 || strconv.FormatUint(id, 10) != pidText {
		return os.ErrInvalid
	}
	pid := int(id)
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	if !ownerAlive(h) {
		return errQuitOwner
	}
	self, err := ownerImagePath(windows.CurrentProcess())
	if err != nil || !strings.EqualFold(filepath.Base(self), "Crown.exe") {
		return errQuitOwner
	}
	target, err := ownerImagePath(h)
	if err != nil || target != self {
		return errQuitOwner
	}

	// Match privateDirFor without creating the directory or the owner file.
	cache, err := os.UserCacheDir()
	if err != nil || !filepath.IsAbs(cache) {
		return errQuitOwner
	}
	dir := filepath.Join(cache, libraryName(vm)+"-ipc")
	token, err := libraryOwnerToken(dir, pidText)
	if err != nil {
		return err
	}
	c, err := ipc.ConnectIPC(address(dir, token), pid)
	if err != nil {
		return err
	}
	defer c.Close()
	if err := c.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		return err
	}
	if !ownerAlive(h) {
		return errQuitOwner
	}
	const request = "QUIT\n"
	if n, err := io.WriteString(c, request); err != nil || n != len(request) {
		return errQuitOwner
	}
	// The owner closes this connection after its single acknowledgement.
	reply, err := io.ReadAll(io.LimitReader(c, 4))
	if err != nil || string(reply) != "OK\n" {
		return errQuitOwner
	}
	return nil
}

func ownerAlive(h windows.Handle) bool {
	state, err := windows.WaitForSingleObject(h, 0)
	return err == nil && state == uint32(windows.WAIT_TIMEOUT)
}

func ownerImagePath(h windows.Handle) (string, error) {
	var buf [32768]uint16
	size := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &size); err != nil {
		return "", err
	}
	return windows.UTF16ToString(buf[:size]), nil
}

func libraryOwnerToken(dir, pidText string) (string, error) {
	f, err := os.Open(filepath.Join(dir, "owner"))
	if err != nil {
		return "", err
	}
	defer f.Close()
	var buf [96]byte
	n, err := f.ReadAt(buf[:], 0)
	if err != io.EOF {
		return "", errQuitOwner
	}
	// claim writes exactly "<decimal PID> <rand.Text()>\n".
	token, ok := strings.CutPrefix(string(buf[:n]), pidText+" ")
	if !ok || len(token) != 27 || token[26] != '\n' {
		return "", errQuitOwner
	}
	token = token[:26]
	if strings.Trim(token, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") != "" {
		return "", errQuitOwner
	}
	return token, nil
}
