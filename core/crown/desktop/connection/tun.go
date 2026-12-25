package connection

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"

	"ThroneCore/internal/capcheck"
)

// GrantStatus is whether the core may open a TUN.
type GrantStatus string

const (
	GrantGranted GrantStatus = "granted"
	GrantMissing GrantStatus = "missing"
	// GrantStale: a grant exists but no longer matches the installed core (an update, a moved install, half a grant).
	GrantStale       GrantStatus = "stale"
	GrantUnsupported GrantStatus = "unsupported"
)

var ErrGrantDenied = errors.New("connection: the user refused the permission request")

// TunGrant checks the TUN permission and, only on the user's explicit action, asks the OS for it.
type TunGrant interface {
	Check(ctx context.Context) (GrantStatus, error)
	// Request shows the OS prompt (UAC, pkexec, the administrator dialog). The manager never calls it.
	Request(ctx context.Context) error
}

// RequestGrant is the one boundary that may show a permission prompt: an explicit user action. It re-checks
// afterwards, since a prompt that returned success may have granted nothing (a late or killed stub).
func RequestGrant(ctx context.Context, grant TunGrant) (GrantStatus, error) {
	if err := grant.Request(ctx); err != nil {
		return GrantMissing, err
	}
	status, err := grant.Check(ctx)
	if err != nil {
		return status, err
	}
	if status != GrantGranted {
		return status, ErrTunUnavailable
	}
	return status, nil
}

// WindowsInstall locates the grant the elevated helper (--elevated-helper grant) made for one user and install.
type WindowsInstall struct {
	GUI  string // the executable that registers the grant
	Core string // ThroneCore.exe of the install
	SID  string
	// Base is %ProgramFiles%\Throne Core.
	Base string
}

// key is the autorun task's naming scheme of Throne: the first 8 hex digits of md5(lower(clean GUI path)|SID).
func (w WindowsInstall) key() string {
	sum := md5.Sum([]byte(strings.ToLower(filepath.ToSlash(filepath.Clean(w.GUI))) + "|" + w.SID))
	return hex.EncodeToString(sum[:])[:8]
}

func (w WindowsInstall) TaskName() string { return "Throne Core " + w.key() }
func (w WindowsInstall) GrantDir() string {
	if w.Base == "" || w.SID == "" {
		return ""
	}
	return filepath.Join(w.Base, w.key())
}

// FileStamp is a file's size and modification time in milliseconds since the epoch, as Qt's QFileInfo gives them.
type FileStamp struct {
	Size, MTime int64
}

// WindowsSystem is what the Windows grant reads and runs. Tests inject it.
type WindowsSystem interface {
	TaskExists(name string) (bool, error)
	ReadFile(path string) ([]byte, error)
	Stamp(path string) (FileStamp, bool)
	// Elevate runs exe with args through UAC and waits; ErrGrantDenied when the user refuses.
	Elevate(ctx context.Context, exe string, args ...string) error
}

type WindowsGrant struct {
	Install WindowsInstall
	System  WindowsSystem
}

type grantRecord struct {
	Core        string `json:"core"`
	Size        *int64 `json:"size"`
	MTime       *int64 `json:"mtime"`
	CronetSize  *int64 `json:"cronet_size"`
	CronetMTime *int64 `json:"cronet_mtime"`
}

func value(p *int64) int64 {
	if p == nil {
		return -1
	}
	return *p
}

// Check repeats CoreElevation's evaluation: the task and grant.json both present, the protected copy in place, and the
// recorded size and time of the install's core (and libcronet.dll) unchanged.
func (g *WindowsGrant) Check(context.Context) (GrantStatus, error) {
	dir := g.Install.GrantDir()
	if dir == "" {
		return GrantMissing, nil
	}
	task, err := g.System.TaskExists(g.Install.TaskName())
	if err != nil {
		return GrantMissing, err
	}
	data, readErr := g.System.ReadFile(filepath.Join(dir, "grant.json"))
	recorded := readErr == nil
	if !task && !recorded {
		return GrantMissing, nil
	}
	if !task || !recorded {
		return GrantStale, nil
	}
	var record grantRecord
	if len(data) > 64*1024 || json.Unmarshal(data, &record) != nil {
		return GrantStale, nil
	}
	core, ok := g.System.Stamp(g.Install.Core)
	if !ok {
		return GrantStale, nil
	}
	if _, copied := g.System.Stamp(filepath.Join(dir, "ThroneCore.exe")); !copied {
		return GrantStale, nil
	}
	cronet := FileStamp{-1, -1}
	cronetPath := filepath.Join(filepath.Dir(g.Install.Core), "libcronet.dll")
	stamp, hasCronet := g.System.Stamp(cronetPath)
	if hasCronet {
		cronet = stamp
	}
	current := value(record.Size) == core.Size && value(record.MTime) == core.MTime &&
		strings.EqualFold(filepath.Clean(record.Core), filepath.Clean(g.Install.Core)) &&
		value(record.CronetSize) == cronet.Size && value(record.CronetMTime) == cronet.MTime
	if hasCronet {
		if _, ok := g.System.Stamp(filepath.Join(dir, "libcronet.dll")); !ok {
			current = false
		}
	}
	if !current {
		return GrantStale, nil
	}
	return GrantGranted, nil
}

func (g *WindowsGrant) Request(ctx context.Context) error {
	if g.Install.SID == "" || g.Install.GUI == "" {
		return ErrUnsupported
	}
	return g.System.Elevate(ctx, g.Install.GUI, "--elevated-helper", "grant", g.Install.SID)
}

// CoreCheck runs `ThroneCore --check` (capcheck) as the user, without elevation.
type CoreCheck func(ctx context.Context) (capcheck.Check, error)

// RunCoreCheck is CoreCheck over a Runner.
func RunCoreCheck(runner Runner, core string) CoreCheck {
	return func(ctx context.Context) (capcheck.Check, error) {
		var check capcheck.Check
		out, err := runner.Run(ctx, core, "--check")
		if err != nil {
			return check, err
		}
		line, _, _ := strings.Cut(strings.TrimSpace(out), "\n")
		if err := json.Unmarshal([]byte(line), &check); err != nil {
			return check, err
		}
		return check, nil
	}
}

// UnixGrant reads the installed core's own report: Linux needs /dev/net/tun and CAP_NET_ADMIN (file capabilities or
// root), macOS a root core (setuid root, as Throne installs it).
type UnixGrant struct {
	GOOS   string
	Core   string
	Report CoreCheck
	Runner Runner
}

func (u *UnixGrant) Check(ctx context.Context) (GrantStatus, error) {
	check, err := u.Report(ctx)
	if err != nil {
		return GrantMissing, err
	}
	switch u.GOOS {
	case "linux":
		if check.TunDevice != nil && *check.TunDevice && check.NetAdmin != nil && *check.NetAdmin {
			return GrantGranted, nil
		}
		// Privileged, yet still no device or capability: no grant can fix that.
		if check.Euid == 0 || check.Setuid {
			return GrantUnsupported, nil
		}
		return GrantMissing, nil
	case "darwin":
		if check.Euid == 0 {
			return GrantGranted, nil
		}
		if check.Setuid {
			// A setuid core not owned by root.
			return GrantStale, nil
		}
		return GrantMissing, nil
	}
	return GrantUnsupported, nil
}

func (u *UnixGrant) Request(ctx context.Context) error {
	if u.Runner == nil || u.Core == "" || !strings.HasPrefix(u.Core, "/") || strings.ContainsAny(u.Core, "'\"\\\n") {
		return ErrUnsupported
	}
	var err error
	switch u.GOOS {
	case "linux":
		_, err = u.Runner.Run(ctx, "pkexec", "setcap", "cap_net_admin,cap_net_raw,cap_net_bind_service=+ep", u.Core)
		var exit *ExitError
		// pkexec: 126 the dialog was dismissed, 127 not authorized.
		if errors.As(err, &exit) && (exit.Code == 126 || exit.Code == 127) {
			return ErrGrantDenied
		}
	case "darwin":
		script := "do shell script \"chown root:wheel '" + u.Core + "' && chmod u+s '" + u.Core + "'\" with administrator privileges"
		_, err = u.Runner.Run(ctx, "/usr/bin/osascript", "-e", script)
		var exit *ExitError
		// AppleScript error -128: the user cancelled.
		if errors.As(err, &exit) && strings.Contains(exit.Stderr, "-128") {
			return ErrGrantDenied
		}
	default:
		return ErrUnsupported
	}
	return err
}
