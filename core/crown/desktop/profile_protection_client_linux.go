//go:build linux && !android

package desktop

import (
	"context"
	"os"
	"syscall"

	"ThroneCore/crown/desktop/connection"
	"ThroneCore/crown/desktop/protectionrecovery"
)

func (src ProfileSource) clientProtection() *protectionPlatform {
	if !protectionrecovery.Qualified() {
		return src.linuxClientProtection(newLinuxGrantReport)
	}
	return src.linuxClientProtection(newLinuxProtection)
}

func newLinuxGrantReport(root string, _ protectionRecovery) (*protectionPlatform, error) {
	core := installedLinuxCore(root)
	if core == "" || os.Geteuid() == 0 || os.Getuid() != os.Geteuid() {
		return nil, connection.ErrUnsupported
	}
	// Automatic diagnostics must not acquire privileges on exec.
	st, err := os.Lstat(core)
	if err != nil || st.Mode()&(os.ModeSetuid|os.ModeSetgid) != 0 {
		return nil, connection.ErrUnsupported
	}
	if _, err := syscall.Getxattr(core, "security.capability", nil); err != syscall.ENODATA && err != syscall.ENOTSUP {
		return nil, connection.ErrUnsupported
	}
	h := &linuxProtection{core: core}
	return linuxGrantReport(h.report), nil
}

func linuxGrantReport(report connection.CoreCheck) *protectionPlatform {
	// --check can prove a missing NET_ADMIN, but cannot attest to the
	// full capability set checked by IsPrivileged at launch.
	return &protectionPlatform{diagnose: func(ctx context.Context) connection.GrantStatus {
		r, err := report(ctx)
		if err == nil && ctx.Err() == nil && r.Euid > 0 && r.Ruid == r.Euid && !r.Setuid &&
			r.TunDevice != nil && *r.TunDevice && r.NetAdmin != nil && !*r.NetAdmin {
			return connection.GrantMissing
		}
		return connection.GrantUnsupported
	}}
}

func (src ProfileSource) linuxClientProtection(build func(string, protectionRecovery) (*protectionPlatform, error)) *protectionPlatform {
	if !src.supportsSelectors() || src.library.options.allowPlan != nil {
		return nil
	}
	// The constructor owns qualification and installation trust. A refusal
	// still goes through openProtection to check for pending recovery.
	platform, err := build(src.systemDir, &linuxRecovery{})
	if err != nil {
		return nil
	}
	return platform
}
