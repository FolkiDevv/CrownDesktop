//go:build !windows && !linux && !darwin

package netwatch

import (
	"errors"
	"net/netip"
	"syscall"

	"github.com/sagernet/sing/common/control"
)

const errNetDown = syscall.ENETDOWN

func defaultRoutes() ([]route, error) {
	return nil, errors.New("default routes are not read on this OS")
}

func kindOf(control.Interface) kind {
	return kind{}
}

func interfaceDNS(int, string) []netip.Addr {
	return nil
}
