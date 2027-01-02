package desktop

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"syscall"

	"ThroneCore/crown/desktop/connection"
	"ThroneCore/crown/desktop/protectionrecovery"
	"ThroneCore/gen"
	"ThroneCore/internal/capcheck"
)

// Linux needs a system installation. Never grant capabilities to a core
// sitting in a writable bundle, even if --check happens to return success.
// Preview builds have no qualified service or platform binding.
func newLinuxProtection(root string, recovery protectionRecovery) (*protectionPlatform, error) {
	provider, ok := recovery.(*linuxRecovery)
	if !ok || provider == nil || !protectionrecovery.Qualified() {
		return nil, connection.ErrUnsupported
	}
	core := installedLinuxCore(root)
	if core == "" {
		return nil, connection.ErrUnsupported
	}
	h := &linuxProtection{recovery: provider, core: core}
	path := filepath.Join(root, protectionRecord)
	grant := &connection.UnixGrant{GOOS: "linux", Core: h.core, Runner: h, Report: h.report}
	return &protectionPlatform{grant: grant, guard: h, canGuard: h.canGuard.Load, launch: h.launch,
		recovery: recovery, journal: &connection.FileJournal{Path: path}}, nil
}

func installedLinuxCore(root string) string {
	exe, err := os.Executable()
	if err != nil || filepath.Base(exe) != "Crown" || !trustedProtectionFile(exe) {
		return ""
	}
	core := filepath.Join(filepath.Dir(exe), "ThroneCore")
	if !trustedProtectionFile(core) || safeProxyPath(root, true) != nil || safeProxyPath(filepath.Join(root, protectionRecord), false) != nil {
		return ""
	}
	return core
}

func trustedProtectionFile(path string) bool {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return false
	}
	for p := path; ; p = filepath.Dir(p) {
		st, err := os.Lstat(p)
		if err != nil || st.Mode().Perm()&0022 != 0 {
			return false
		}
		info, ok := st.Sys().(*syscall.Stat_t)
		if !ok || info.Uid != 0 {
			return false
		}
		if p == path {
			if !st.Mode().IsRegular() || st.Mode().Perm()&0111 == 0 || info.Nlink != 1 {
				return false
			}
		} else if !st.IsDir() {
			return false
		}
		if p == "/" {
			return true
		}
	}
}

type linuxProtection struct {
	recovery *linuxRecovery
	core     string
	canGuard atomic.Bool
}

func (h *linuxProtection) report(ctx context.Context) (capcheck.Check, error) {
	h.canGuard.Store(false)
	op, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	r, err := connection.RunCoreCheck(h, h.core)(op)
	if err != nil {
		return r, connection.ErrTunUnavailable
	}
	if r.NetAdmin != nil && *r.NetAdmin && (r.Nftables == nil || !*r.Nftables) {
		// The Linux TUN plan requests auto_redirect.
		return r, connection.ErrUnsupported
	}
	h.canGuard.Store(r.Euid == 0 && r.KillSwitchPrivilege != nil && *r.KillSwitchPrivilege && r.Nftables != nil && *r.Nftables)
	return r, nil
}

// Resolve neither the helper nor the elevated program through PATH.
// UnixGrant supplies the fixed capability list and maps denial codes.
func (h *linuxProtection) Run(ctx context.Context, name string, args ...string) (string, error) {
	if !trustedProtectionFile(h.core) {
		return "", connection.ErrUnsupported
	}
	switch {
	case name == h.core && len(args) == 1 && args[0] == "--check":
	case name == "pkexec" && len(args) == 3 && args[0] == "setcap" && args[1] == "cap_net_admin,cap_net_raw,cap_net_bind_service=+ep" && args[2] == h.core:
		name, args[0] = "/usr/bin/pkexec", "/usr/sbin/setcap"
		if !trustedProtectionFile(name) || !trustedProtectionFile(args[0]) {
			return "", connection.ErrUnsupported
		}
	default:
		return "", connection.ErrUnsupported
	}
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin"}
	cmd.Dir = "/"
	out, err := cmd.Output()
	if exit, ok := err.(*exec.ExitError); ok {
		return "", &connection.ExitError{Code: exit.ExitCode()}
	}
	if err != nil || len(out) > 16<<10 {
		return "", connection.ErrUnsupported
	}
	return string(out), nil
}

type linuxGuardProcess struct {
	cmd    *exec.Cmd
	input  io.WriteCloser
	output io.ReadCloser
}

func (g *linuxGuardProcess) Stdin() io.WriteCloser { return g.input }
func (g *linuxGuardProcess) Stdout() io.Reader     { return g.output }
func (g *linuxGuardProcess) Wait() error           { defer g.output.Close(); return g.cmd.Wait() }

func (h *linuxProtection) Launch(ctx context.Context) (connection.GuardProcess, error) {
	watch := h.recovery.active.Load()
	if _, err := h.report(ctx); watch == nil || err != nil || !h.canGuard.Load() || ctx.Err() != nil {
		return nil, connection.ErrKillSwitch
	}
	// Manager owns stdin and the READY protocol. A cancelled start must
	// disarm by EOF, never by killing the process.
	cmd := sibling(filepath.Dir(h.core), "ThroneCore")
	cmd.Args = append(cmd.Args, "--guard")
	input, err := cmd.StdinPipe()
	if err != nil {
		return nil, connection.ErrKillSwitch
	}
	read, write, err := os.Pipe()
	if err != nil {
		input.Close()
		return nil, connection.ErrKillSwitch
	}
	cmd.Stdout = write
	if cmd.Start() != nil {
		input.Close()
		read.Close()
		write.Close()
		return nil, connection.ErrKillSwitch
	}
	write.Close()
	if watch.BindGuard(ctx, cmd.Process.Pid) != nil {
		input.Close()
		read.Close()
		go func() { _ = cmd.Wait() }()
		return nil, connection.ErrKillSwitch
	}
	return &linuxGuardProcess{cmd, drainGuard{input, watch}, read}, nil
}

func (h *linuxProtection) launch(ctx context.Context, r *connection.Request) (protectedSession, error) {
	watch := h.recovery.active.Load()
	if watch == nil || r.Mode != connection.ModeTun || !trustedProtectionFile(h.core) || r.KillSwitch && !h.canGuard.Load() {
		return nil, connection.ErrTunUnavailable
	}
	private, err := privateDirFor("crown-profile-ipc")
	if err != nil {
		return nil, ErrProfileStart
	}
	ch, err := startCoreIdentity(ctx, filepath.Dir(h.core), private, r.KillSwitch)
	if err != nil {
		return nil, ErrProfileStart
	}
	interrupt := context.AfterFunc(ctx, func() { _ = ch.conn.Close() })
	ctrl := &control{ch.conn, 1}
	// Re-check the actual running child before CheckConfig or Start. The
	// grant could have changed since --check or activation of the guard.
	var reply gen.IsPrivilegedResponse
	if ctrl.request("IsPrivileged", &gen.EmptyReq{}, &reply) != nil || int(reply.GetCorePid()) != ch.process.Pid ||
		!reply.GetHasPrivilege() || !reply.GetNetAdmin() || !reply.GetTunDevice() ||
		r.KillSwitch && !reply.GetKillSwitchPrivilege() {
		err = connection.ErrTunUnavailable
	} else if watch.BindCore(ctx, ch.process.Pid, r.Config) != nil {
		err = connection.ErrTunUnavailable
	} else {
		watch.bound.Store(true)
		ch.plainTun = !r.KillSwitch
		loadErr := ctrl.load(ctx, r.Config)
		// Snapshot even when a late Start reply was lost. Never let a cancelled
		// coordinator turn an unverified process into a successful launch.
		readback, cancel := context.WithTimeout(context.Background(), timeout)
		captureErr := watch.Capture(readback)
		cancel()
		if loadErr != nil || captureErr != nil {
			err = ErrProfileStart
		}
	}
	if !interrupt() || ctx.Err() != nil || err != nil {
		ch.close()
		if err == nil {
			err = ctx.Err()
		}
		return nil, err
	}
	s := &proxySession{control: ctrl, child: ch, done: make(chan error)}
	go func() { <-ch.done; _ = ch.conn.Close(); close(s.done) }()
	return &linuxProtectedSession{s, watch}, nil
}
