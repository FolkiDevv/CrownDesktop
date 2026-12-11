package telemetry

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	ifTypeEthernet = 6  // IF_TYPE_ETHERNET_CSMACD
	ifTypeWifi     = 71 // IF_TYPE_IEEE80211
)

// interfaceKind asks GetAdaptersAddresses for the type of the adapter with this index.
func interfaceKind(index int, _ string) string {
	size := uint32(16 << 10)
	for range 3 {
		buf := make([]byte, size)
		first := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0]))
		err := windows.GetAdaptersAddresses(windows.AF_UNSPEC, 0, 0, first, &size)
		if err == windows.ERROR_BUFFER_OVERFLOW {
			continue
		}
		if err != nil {
			return NetOther
		}
		for adapter := first; adapter != nil; adapter = adapter.Next {
			if int(adapter.IfIndex) != index && int(adapter.Ipv6IfIndex) != index {
				continue
			}
			switch adapter.IfType {
			case ifTypeWifi:
				return NetWifi
			case ifTypeEthernet:
				return NetEthernet
			}
			return NetOther
		}
		return NetOther
	}
	return NetOther
}
