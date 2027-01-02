package desktop

import (
	"unicode/utf16"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

type deviceRegistryKey interface {
	GetValue(string, []byte) (int, uint32, error)
	Close() error
}

func platformDeviceFacts() (deviceFacts, error) {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Cryptography`, registry.QUERY_VALUE)
	return windowsDeviceFacts(key, err, windowsDeviceHost)
}

// QSysInfo::machineHostName uses the DNS host name, not the NetBIOS name.
func windowsDeviceHost() (string, error) {
	var name [1000]uint16
	n := uint32(len(name))
	if windows.GetComputerNameEx(windows.ComputerNameDnsHostname, &name[0], &n) != nil || n >= uint32(len(name)) {
		return "", errProfileData
	}
	return string(utf16.Decode(name[:n])), nil
}

// Only the absence of the key or value permits DeviceDetailsHelper's fallback.
// A read error must never silently change which identity a subscription sees.
func windowsDeviceFacts(key deviceRegistryKey, openErr error, hostname func() (string, error)) (deviceFacts, error) {
	if openErr == nil {
		// Read one bounded REG_SZ directly. GetStringValue would silently
		// discard an embedded NUL and everything following it.
		var raw [2000]byte // 999 request bytes as UTF-16LE plus a terminator
		n, kind, err := key.GetValue("MachineGuid", raw[:])
		if key.Close() != nil {
			return deviceFacts{}, errProfileData
		}
		if err == nil {
			if kind != registry.SZ || n < 4 || n > len(raw) || n%2 != 0 || raw[n-2] != 0 || raw[n-1] != 0 {
				return deviceFacts{}, errProfileData
			}
			// Preserve the spelling from Qt. The request contract permits ASCII only.
			id := make([]byte, n/2-1)
			for i := range id {
				if raw[2*i+1] != 0 {
					return deviceFacts{}, errProfileData
				}
				id[i] = raw[2*i]
			}
			if !requestValue(string(id)) {
				return deviceFacts{}, errProfileData
			}
			return deviceFacts{platform: "windows", uniqueID: string(id)}, nil
		}
		if err != registry.ErrNotExist {
			return deviceFacts{}, errProfileData
		}
	} else if openErr != registry.ErrNotExist {
		return deviceFacts{}, errProfileData
	}

	host, err := hostname()
	f := deviceFacts{platform: "windows", host: host, productType: "windows"}
	if err != nil || f.hardwareID() == "" {
		return deviceFacts{}, errProfileData
	}
	return f, nil
}
