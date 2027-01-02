package desktop

import (
	"math"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var allowSetForegroundWindow = windows.NewLazySystemDLL("user32.dll").NewProc("AllowSetForegroundWindow")

// ConnectIPC already checked the pipe server PID. A foreground grant is
// optional and must never prevent the caller from forwarding SHOW.
func allowUIForeground(pid int) {
	if pid <= 0 || uint64(pid) >= math.MaxUint32 {
		return
	}
	ownerPID := uint32(pid)
	const access = windows.PROCESS_QUERY_LIMITED_INFORMATION | windows.SYNCHRONIZE
	ownerHandle, err := windows.OpenProcess(access, false, ownerPID)
	if err != nil {
		return
	}
	defer windows.CloseHandle(ownerHandle)
	if !ownerAlive(ownerHandle) {
		return
	}
	self, err := ownerImagePath(windows.CurrentProcess())
	if err != nil || !filepath.IsAbs(self) || !strings.EqualFold(filepath.Base(self), "Crown.exe") {
		return
	}
	target, err := ownerImagePath(ownerHandle)
	if err != nil || target != self {
		return
	}
	var session, ownerSession uint32
	if windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &session) != nil ||
		windows.ProcessIdToSessionId(ownerPID, &ownerSession) != nil || ownerSession != session {
		return
	}

	uiPID := showUICandidate(ownerPID)
	if uiPID == 0 || uiPID == math.MaxUint32 {
		return
	}
	uiHandle, err := windows.OpenProcess(access, false, uiPID)
	if err != nil {
		return
	}
	defer windows.CloseHandle(uiHandle)
	if !ownerAlive(uiHandle) || !showUIParent(uiHandle, uiPID, ownerPID) {
		return
	}
	ownerStart, err := showProcessStart(ownerHandle)
	if err != nil {
		return
	}
	uiStart, err := showProcessStart(uiHandle)
	if err != nil || uiStart < ownerStart {
		return
	}
	var uiSession uint32
	if windows.ProcessIdToSessionId(uiPID, &uiSession) != nil || uiSession != session {
		return
	}
	path, err := ownerImagePath(uiHandle)
	if err != nil || path != filepath.Join(filepath.Dir(self), "CrownUI.exe") {
		return
	}
	if allowSetForegroundWindow.Find() == nil && ownerAlive(ownerHandle) && ownerAlive(uiHandle) {
		allowSetForegroundWindow.Call(uintptr(uiPID))
	}
}

// A partial snapshot or a second matching child makes the target ambiguous.
func showUICandidate(ownerPID uint32) uint32 {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return 0
	}
	defer windows.CloseHandle(snapshot)
	var pid uint32
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		if entry.ParentProcessID != ownerPID || !strings.EqualFold(windows.UTF16ToString(entry.ExeFile[:]), "CrownUI.exe") {
			continue
		}
		if pid != 0 || entry.ProcessID == 0 {
			return 0
		}
		pid = entry.ProcessID
	}
	if err != windows.ERROR_NO_MORE_FILES {
		return 0
	}
	return pid
}

// The snapshot PID may have been reused before OpenProcess.
func showUIParent(h windows.Handle, uiPID, ownerPID uint32) bool {
	var info windows.PROCESS_BASIC_INFORMATION
	var returned uint32
	size := uint32(unsafe.Sizeof(info))
	err := windows.NtQueryInformationProcess(h, windows.ProcessBasicInformation, unsafe.Pointer(&info), size, &returned)
	return err == nil && returned == size && info.UniqueProcessId == uintptr(uiPID) &&
		info.InheritedFromUniqueProcessId == uintptr(ownerPID)
}

func showProcessStart(h windows.Handle) (uint64, error) {
	var created, exit, kernel, user windows.Filetime
	err := windows.GetProcessTimes(h, &created, &exit, &kernel, &user)
	return uint64(created.HighDateTime)<<32 | uint64(created.LowDateTime), err
}
