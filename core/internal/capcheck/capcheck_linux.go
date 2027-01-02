package capcheck

import (
	"errors"
	"fmt"
	"os"

	"github.com/sagernet/nftables"
	"golang.org/x/sys/unix"
)

const tunPath = "/dev/net/tun"

func Report() Result {
	var result Result
	fail := func(format string, args ...any) {
		if result.Detail == "" {
			result.Detail = fmt.Sprintf(format, args...)
		}
	}

	if err := openTun(); err != nil {
		result.TunDevice = flag(false)
		fail("cannot open %s: %v", tunPath, err)
	} else {
		result.TunDevice = flag(true)
	}

	root := os.Geteuid() == 0
	header := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	var data [2]unix.CapUserData
	err := unix.Capget(&header, &data[0])
	result.setPrivileges(root, data, err)
	if err != nil {
		fail("cannot read the core's capabilities: %v", err)
	} else if !*result.NetAdmin {
		fail("the core does not have CAP_NET_ADMIN")
	}
	if !root {
		fail("the kill switch needs the core to run as root (a setuid-root core); capabilities alone are not enough")
	}
	return result
}

// Opening without TUNSETIFF creates nothing: it only proves the device exists and the cgroup lets the core use it.
func openTun() error {
	for {
		fd, err := unix.Open(tunPath, unix.O_RDWR|unix.O_CLOEXEC, 0)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return err
		}
		_ = unix.Close(fd)
		return nil
	}
}

// sing-box's service unit set: tun/nftables/sysctl, raw sockets, ports < 1024 and find_process on other users' sockets.
var tunCapabilities = []int{
	unix.CAP_NET_ADMIN,
	unix.CAP_NET_RAW,
	unix.CAP_NET_BIND_SERVICE,
	unix.CAP_SYS_PTRACE,
	unix.CAP_DAC_READ_SEARCH,
}

// --check and IsPrivileged use the same snapshot. Root still needs NET_ADMIN for the kill switch.
func (r *Result) setPrivileges(root bool, data [2]unix.CapUserData, err error) {
	if root {
		r.TunPrivilege = flag(true)
	} else {
		r.KillSwitchPrivilege = flag(false)
	}
	if err != nil {
		return
	}
	has := func(capability int) bool {
		return data[capability/32].Effective&(1<<uint(capability%32)) != 0
	}
	r.NetAdmin = flag(has(unix.CAP_NET_ADMIN))
	if root {
		r.KillSwitchPrivilege = flag(*r.NetAdmin)
		return
	}
	for _, capability := range tunCapabilities {
		if !has(capability) {
			r.TunPrivilege = flag(false)
			return
		}
	}
	r.TunPrivilege = flag(true)
}

// nfnetlink refuses every request without CAP_NET_ADMIN, so a permission error says nothing about the kernel.
func nftablesUsable() (*bool, string) {
	conn, err := nftables.New()
	if err == nil {
		_, err = conn.ListTablesOfFamily(nftables.TableFamilyINet)
	}
	switch {
	case err == nil:
		return flag(true), ""
	case errors.Is(err, unix.EPERM), errors.Is(err, unix.EACCES):
		return nil, fmt.Sprintf("list the nftables tables: %v", err)
	}
	return flag(false), fmt.Sprintf("list the nftables tables: %v", err)
}
