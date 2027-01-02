package desktop

import "strings"

// deviceFacts contains only values supplied by the caller. Platform is a
// GOOS name. A missing persisted ID never causes generation of a new one.
type deviceFacts struct {
	platform, uniqueID, host, productType string
	machineID, dbusID, persistedID        string
}

// hardwareID follows DeviceDetailsHelper's source order. Keep the original
// spelling of an existing identity, including hex case and UUID punctuation.
func (f deviceFacts) hardwareID() string {
	switch f.platform {
	case "windows", "darwin":
		id := f.uniqueID
		if f.platform == "windows" && id == "" && requestValue(f.host) && requestValue(f.productType) {
			id = f.host + "-" + f.productType
		}
		if requestValue(id) {
			return id
		}
	case "linux":
		for _, raw := range []string{f.machineID, f.dbusID, f.persistedID} {
			// Qt reads at most 256 bytes. A longer input is ambiguous:
			// neither truncate it nor silently switch to another identity.
			if len(raw) > 256 {
				return ""
			}
			if id := strings.TrimSpace(raw); deviceMachineID(id) {
				return id
			}
		}
	}
	return ""
}

func deviceMachineID(id string) bool {
	if len(id) != 32 {
		return false
	}
	for i := range len(id) {
		c := id[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}
