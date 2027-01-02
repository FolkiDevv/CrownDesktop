package connection

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf16"

	"golang.org/x/sys/windows"
)

// CheckWindowsGrant inspects this Crown installation only. It exposes no request
// or launch operation and is independent of the manager's TUN configuration.
func CheckWindowsGrant(ctx context.Context) (GrantStatus, error) {
	if err := ctx.Err(); err != nil {
		return GrantUnsupported, err
	}
	gui, err := os.Executable()
	if err != nil || !localGrantPath(gui) || !strings.EqualFold(filepath.Base(gui), "Crown.exe") {
		return GrantUnsupported, ErrUnsupported
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return GrantUnsupported, err
	}
	programs, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	if err != nil || !localGrantPath(programs) {
		return GrantUnsupported, ErrUnsupported
	}
	system, err := windows.GetSystemDirectory()
	if err != nil || !localGrantPath(system) {
		return GrantUnsupported, ErrUnsupported
	}
	install := WindowsInstall{
		GUI:  gui,
		Core: filepath.Join(filepath.Dir(gui), "ThroneCore.exe"),
		SID:  user.User.Sid.String(),
		Base: filepath.Join(programs, "Throne Core"),
	}
	g := WindowsGrant{Install: install, System: diskGrant{tasks: filepath.Join(system, "Tasks")}}
	return g.Check(ctx)
}

type diskGrant struct{ tasks string }

func (diskGrant) Elevate(context.Context, string, ...string) error { return ErrUnsupported }

func localGrantPath(path string) bool {
	volume := filepath.VolumeName(path)
	if !filepath.IsAbs(path) || len(volume) != 2 || filepath.Clean(path) != path ||
		strings.ContainsAny(path[2:], ":\x00") {
		return false
	}
	root, err := windows.UTF16PtrFromString(volume + `\`)
	return err == nil && windows.GetDriveType(root) == windows.DRIVE_FIXED
}

// Reject visible junctions from the volume down and inspect the leaf by
// handle. These checks are a snapshot, not proof of directory ownership.
func openGrantFile(path string, access uint32) (*os.File, error) {
	if !localGrantPath(path) {
		return nil, ErrUnsupported
	}
	for i := 3; i < len(path); i++ {
		if path[i] != '\\' {
			continue
		}
		p, err := windows.UTF16PtrFromString(path[:i])
		if err != nil {
			return nil, err
		}
		attrs, err := windows.GetFileAttributes(p)
		if err != nil {
			return nil, err
		}
		if attrs&(windows.FILE_ATTRIBUTE_DIRECTORY|windows.FILE_ATTRIBUTE_REPARSE_POINT) != windows.FILE_ATTRIBUTE_DIRECTORY {
			return nil, ErrUnsupported
		}
	}
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(p, access, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, err
	}
	var info windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(h, &info) != nil || info.NumberOfLinks != 1 ||
		info.FileAttributes&(windows.FILE_ATTRIBUTE_DIRECTORY|windows.FILE_ATTRIBUTE_REPARSE_POINT) != 0 {
		windows.CloseHandle(h)
		return nil, ErrUnsupported
	}
	return os.NewFile(uintptr(h), path), nil
}

func (d diskGrant) TaskExists(name string) (bool, error) {
	f, err := openGrantFile(filepath.Join(d.tasks, name), windows.FILE_READ_ATTRIBUTES)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, f.Close()
}

func (diskGrant) ReadFile(path string) ([]byte, error) {
	f, err := openGrantFile(path, windows.GENERIC_READ)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, grantRecordLimit+1))
}

func (diskGrant) Stamp(path string) (FileStamp, bool) {
	f, err := openGrantFile(path, windows.FILE_READ_ATTRIBUTES)
	if err != nil {
		return FileStamp{}, false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return FileStamp{}, false
	}
	return FileStamp{st.Size(), st.ModTime().UnixMilli()}, true
}

func (d diskGrant) verifyGrant(ctx context.Context, w WindowsInstall) (GrantStatus, error) {
	body, err := d.ReadFile(filepath.Join(d.tasks, w.TaskName()))
	if err != nil {
		return GrantUnsupported, err
	}
	if !matchesGrantTask(body, w) {
		return GrantStale, nil
	}
	for _, name := range []string{"ThroneCore.exe", "libcronet.dll"} {
		same, err := compareGrantFiles(ctx, filepath.Join(filepath.Dir(w.Core), name),
			filepath.Join(w.GrantDir(), name), name == "ThroneCore.exe")
		if err != nil {
			return GrantUnsupported, err
		}
		if !same {
			return GrantStale, nil
		}
	}
	// The file under System32\Tasks could be orphaned or differ from the
	// registered task. No live Scheduler or ACL attestation in this probe.
	return GrantUnsupported, ErrUnsupported
}

// Check the task definition written by CoreElevation.cpp. Treat it as data
// only, including the two trusted paths in the unpadded base64url argument.
func matchesGrantTask(body []byte, w WindowsInstall) bool {
	if len(body) > grantRecordLimit {
		return false
	}
	if bytes.HasPrefix(body, []byte{0xff, 0xfe}) {
		if len(body)%2 != 0 {
			return false
		}
		units := make([]uint16, len(body)/2-1)
		for i := range units {
			units[i] = binary.LittleEndian.Uint16(body[2+i*2:])
		}
		body = []byte(string(utf16.Decode(units)))
	}
	var task struct {
		XMLName    xml.Name `xml:"http://schemas.microsoft.com/windows/2004/02/mit/task Task"`
		Principals []struct {
			ID        string `xml:"id,attr"`
			UserID    string `xml:"UserId"`
			LogonType string
			RunLevel  string
		} `xml:"Principals>Principal"`
		Enabled  string `xml:"Settings>Enabled"`
		OnDemand string `xml:"Settings>AllowStartOnDemand"`
		Actions  []struct {
			Context string `xml:"Context,attr"`
			Items   []struct {
				XMLName   xml.Name
				Command   string
				Arguments string
			} `xml:",any"`
		} `xml:"Actions"`
	}
	decoder := xml.NewDecoder(bytes.NewReader(body))
	decoder.CharsetReader = func(label string, r io.Reader) (io.Reader, error) {
		if !strings.EqualFold(label, "utf-16") {
			return nil, ErrUnsupported
		}
		return r, nil
	}
	if decoder.Decode(&task) != nil || len(task.Principals) != 1 || len(task.Actions) != 1 ||
		len(task.Actions[0].Items) != 1 || (task.Enabled != "" && task.Enabled != "true") ||
		(task.OnDemand != "" && task.OnDemand != "true") {
		return false
	}
	p, a := task.Principals[0], task.Actions[0].Items[0]
	command := filepath.Join(w.GrantDir(), "ThroneCore.exe")
	if p.ID != "Author" || task.Actions[0].Context != p.ID || a.XMLName.Local != "Exec" ||
		p.UserID != w.SID || p.LogonType != "InteractiveToken" || p.RunLevel != "HighestAvailable" ||
		!strings.EqualFold(a.Command, `"`+command+`"`) {
		return false
	}
	args := strings.Split(a.Arguments, " ")
	if len(args) != 3 || args[0] != "--attach" || args[2] != "$(Arg0)" {
		return false
	}
	blob, err := base64.RawURLEncoding.DecodeString(args[1])
	var paths struct{ GUI, Core string }
	return err == nil && json.Unmarshal(blob, &paths) == nil &&
		strings.EqualFold(paths.GUI, w.GUI) && strings.EqualFold(paths.Core, w.Core)
}

// Qt changes just IMAGE_OPTIONAL_HEADER.Subsystem from console to GUI.
// Compare in bounded chunks and never load either binary as a module.
func compareGrantFiles(ctx context.Context, source, copyPath string, core bool) (bool, error) {
	src, srcErr := openGrantFile(source, windows.GENERIC_READ)
	if srcErr == nil {
		defer src.Close()
	}
	dst, dstErr := openGrantFile(copyPath, windows.GENERIC_READ)
	if dstErr == nil {
		defer dst.Close()
	}
	if !core && errors.Is(srcErr, fs.ErrNotExist) && errors.Is(dstErr, fs.ErrNotExist) {
		return true, nil
	}
	if srcErr != nil || dstErr != nil {
		return false, errors.Join(srcErr, dstErr)
	}
	var a, b [64 << 10]byte
	for first := true; ; first = false {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		n, err := io.ReadFull(src, a[:])
		if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
			return false, err
		}
		m, readErr := io.ReadFull(dst, b[:])
		if readErr != nil && readErr != io.EOF && readErr != io.ErrUnexpectedEOF {
			return false, readErr
		}
		if n != m || (first && core && !matchGrantSubsystem(a[:n], b[:m])) || !bytes.Equal(a[:n], b[:m]) {
			return false, nil
		}
		if err != nil {
			return true, nil
		}
	}
}

func matchGrantSubsystem(source, protected []byte) bool {
	if len(source) != len(protected) || len(source) < 64 || string(source[:2]) != "MZ" {
		return false
	}
	header := int64(binary.LittleEndian.Uint32(source[60:]))
	if header+94 > int64(len(source)) || string(source[header:header+4]) != "PE\x00\x00" ||
		binary.LittleEndian.Uint16(source[header+20:]) < 70 {
		return false
	}
	magic := binary.LittleEndian.Uint16(source[header+24:])
	offset := header + 24 + 68
	if (magic != 0x10b && magic != 0x20b) || binary.LittleEndian.Uint16(source[offset:]) != 3 ||
		binary.LittleEndian.Uint16(protected[offset:]) != 2 {
		return false
	}
	source[offset] = 2
	return true
}
