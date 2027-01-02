package capcheck

import (
	"testing"

	"golang.org/x/sys/unix"
)

func TestLinuxTunPrivileges(t *testing.T) {
	required := []int{
		unix.CAP_NET_ADMIN, unix.CAP_NET_RAW, unix.CAP_NET_BIND_SERVICE,
		unix.CAP_SYS_PTRACE, unix.CAP_DAC_READ_SEARCH,
	}
	var full [2]unix.CapUserData
	for _, c := range required {
		full[c/32].Effective |= 1 << uint(c%32)
	}
	var result Result
	result.setPrivileges(false, full, nil)
	if result.TunPrivilege == nil || !*result.TunPrivilege || result.NetAdmin == nil || !*result.NetAdmin ||
		result.KillSwitchPrivilege == nil || *result.KillSwitchPrivilege {
		t.Fatal("full effective capabilities must grant TUN alone")
	}
	for _, missing := range required {
		data := full
		data[missing/32].Effective &^= 1 << uint(missing%32)
		data[missing/32].Permitted |= 1 << uint(missing%32)
		var partial Result
		partial.setPrivileges(false, data, nil)
		if partial.TunPrivilege == nil || *partial.TunPrivilege || partial.NetAdmin == nil || *partial.NetAdmin != (missing != unix.CAP_NET_ADMIN) {
			t.Errorf("incorrect privileges without effective capability %d", missing)
		}
	}
}

func TestLinuxRootTunPrivileges(t *testing.T) {
	var data [2]unix.CapUserData
	var root Result
	root.setPrivileges(true, data, nil)
	if root.TunPrivilege == nil || !*root.TunPrivilege || root.NetAdmin == nil || *root.NetAdmin ||
		root.KillSwitchPrivilege == nil || *root.KillSwitchPrivilege {
		t.Fatal("root alone must not imply NET_ADMIN or kill switch access")
	}
	data[unix.CAP_NET_ADMIN/32].Effective = 1 << (unix.CAP_NET_ADMIN % 32)
	var admin Result
	admin.setPrivileges(true, data, nil)
	if admin.TunPrivilege == nil || !*admin.TunPrivilege || admin.KillSwitchPrivilege == nil || !*admin.KillSwitchPrivilege {
		t.Fatal("root with NET_ADMIN must retain kill switch access")
	}
}

func TestLinuxUnknownCapabilities(t *testing.T) {
	var data [2]unix.CapUserData
	var user, root Result
	user.setPrivileges(false, data, unix.EPERM)
	root.setPrivileges(true, data, unix.EPERM)
	if user.NetAdmin != nil || user.TunPrivilege != nil || user.KillSwitchPrivilege == nil || *user.KillSwitchPrivilege {
		t.Fatal("capget failure must not confirm user privileges")
	}
	if root.NetAdmin != nil || root.TunPrivilege == nil || !*root.TunPrivilege || root.KillSwitchPrivilege != nil {
		t.Fatal("capget failure must leave NET_ADMIN and root kill switch access unknown")
	}
}
