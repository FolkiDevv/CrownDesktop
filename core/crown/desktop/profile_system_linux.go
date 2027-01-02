package desktop

import (
	"io"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

func platformDeviceFacts() (deviceFacts, error) {
	return linuxDeviceFacts("/")
}

const linuxDeviceDirFlags = unix.O_PATH | unix.O_DIRECTORY | unix.O_CLOEXEC | unix.O_NOFOLLOW

// The caller supplies the trusted filesystem root. Only the two fixed system
// sources are considered here. The owner verifies the Qt fallback separately.
func linuxDeviceFacts(root string) (deviceFacts, error) {
	fd, err := unix.Open(root, linuxDeviceDirFlags, 0)
	if err != nil {
		return deviceFacts{}, errProfileData
	}
	defer unix.Close(fd)

	id, err := linuxMachineID(fd, "etc")
	if err != nil {
		return deviceFacts{}, err
	}
	if id != "" {
		return deviceFacts{platform: "linux", machineID: id}, nil
	}
	id, err = linuxMachineID(fd, "var", "lib", "dbus")
	if err != nil {
		return deviceFacts{}, err
	}
	return deviceFacts{platform: "linux", dbusID: id}, nil
}

func linuxMachineID(dir int, components ...string) (string, error) {
	// Pin each directory separately so O_NOFOLLOW applies to every component.
	for _, name := range components {
		next, err := unix.Openat(dir, name, linuxDeviceDirFlags, 0)
		if err == unix.ENOENT {
			return "", nil
		}
		if err != nil {
			return "", errProfileData
		}
		defer unix.Close(next)
		dir = next
	}

	const leaf = "machine-id"
	const limit = 256
	var before unix.Stat_t
	err := unix.Fstatat(dir, leaf, &before, unix.AT_SYMLINK_NOFOLLOW)
	if err == unix.ENOENT {
		return "", nil
	}
	if err != nil || before.Mode&unix.S_IFMT != unix.S_IFREG || before.Nlink != 1 || before.Size < 0 || before.Size > limit {
		return "", errProfileData
	}

	// Once observed, disappearance or substitution is an error. A FIFO
	// substituted between stat and open must never block the worker.
	fd, err := unix.Openat(dir, leaf, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NOCTTY, 0)
	if err != nil {
		return "", errProfileData
	}
	file := os.NewFile(uintptr(fd), leaf)
	defer file.Close()
	same := func(st unix.Stat_t) bool {
		return st.Dev == before.Dev && st.Ino == before.Ino && st.Mode == before.Mode &&
			st.Nlink == 1 && st.Size == before.Size && st.Mtim == before.Mtim && st.Ctim == before.Ctim
	}
	var opened, after unix.Stat_t
	if unix.Fstat(fd, &opened) != nil || !same(opened) {
		return "", errProfileData
	}
	raw, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || int64(len(raw)) != before.Size || unix.Fstatat(dir, leaf, &after, unix.AT_SYMLINK_NOFOLLOW) != nil || !same(after) {
		return "", errProfileData
	}
	id := strings.TrimSpace(string(raw))
	if !deviceMachineID(id) {
		return "", nil
	}
	return id, nil
}
