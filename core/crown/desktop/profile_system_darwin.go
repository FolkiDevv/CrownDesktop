//go:build darwin && !ios

package desktop

import (
	"regexp"

	"github.com/ebitengine/purego"
)

const (
	macIOKit          = "/System/Library/Frameworks/IOKit.framework/IOKit"
	macCoreFoundation = "/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation"
	macRoman          = 0 // kCFStringEncodingMacRoman, as used by QSysInfo::machineUniqueId
)

var macPlatformUUID = regexp.MustCompile("^[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12}$")

func platformDeviceFacts() (deviceFacts, error) {
	return macDeviceFacts(purego.Dlopen, purego.Dlclose, func(handle uintptr, name string, fn any) bool {
		sym, err := purego.Dlsym(handle, name)
		if err != nil || sym == 0 {
			return false
		}
		purego.RegisterFunc(fn, sym)
		return true
	})
}

// Load only for this lookup. Keep all references inside the lifetimes of
// both frameworks. Never forward loader errors or registry data.
func macDeviceFacts(open func(string, int) (uintptr, error), closeLib func(uintptr) error, bind func(uintptr, string, any) bool) (facts deviceFacts, err error) {
	release := func(handle uintptr) {
		if closeLib(handle) != nil {
			facts, err = deviceFacts{}, errProfileData
		}
	}
	const flags = purego.RTLD_NOW | purego.RTLD_LOCAL
	cf, e := open(macCoreFoundation, flags)
	if e != nil || cf == 0 {
		return deviceFacts{}, errProfileData
	}
	defer release(cf)
	kit, e := open(macIOKit, flags)
	if e != nil || kit == 0 {
		return deviceFacts{}, errProfileData
	}
	defer release(kit)

	// Darwin uses 32-bit Mach ports, signed kern_return_t, 64-bit CFIndex
	// and CFTypeID, and an unsigned byte for CoreFoundation Boolean.
	var (
		matching      func(string) uintptr
		service       func(uint32, uintptr) uint32
		property      func(uint32, uintptr, uintptr, uint32) uintptr
		releaseObject func(uint32) int32
		createString  func(uintptr, string, uint32) uintptr
		releaseCF     func(uintptr)
		typeID        func(uintptr) uint64
		stringTypeID  func() uint64
		length        func(uintptr) int64
		copyString    func(uintptr, *[37]byte, int64, uint32) uint8
	)
	if !bind(kit, "IOServiceMatching", &matching) ||
		!bind(kit, "IOServiceGetMatchingService", &service) ||
		!bind(kit, "IORegistryEntryCreateCFProperty", &property) ||
		!bind(kit, "IOObjectRelease", &releaseObject) ||
		!bind(cf, "CFStringCreateWithCString", &createString) ||
		!bind(cf, "CFRelease", &releaseCF) ||
		!bind(cf, "CFGetTypeID", &typeID) ||
		!bind(cf, "CFStringGetTypeID", &stringTypeID) ||
		!bind(cf, "CFStringGetLength", &length) ||
		!bind(cf, "CFStringGetCString", &copyString) {
		return deviceFacts{}, errProfileData
	}

	match := matching("IOPlatformExpertDevice")
	if match == 0 {
		return deviceFacts{}, errProfileData
	}
	// IOServiceGetMatchingService consumes the matching dictionary on
	// both success and failure. Zero selects kIOMainPortDefault.
	entry := service(0, match)
	if entry == 0 {
		return deviceFacts{}, errProfileData
	}
	defer func() {
		if releaseObject(entry) != 0 {
			facts, err = deviceFacts{}, errProfileData
		}
	}()
	key := createString(0, "IOPlatformUUID", macRoman)
	if key == 0 {
		return deviceFacts{}, errProfileData
	}
	defer releaseCF(key)
	value := property(entry, key, 0, 0)
	if value == 0 {
		return deviceFacts{}, errProfileData
	}
	defer releaseCF(value)
	kind := stringTypeID()
	if kind == 0 || typeID(value) != kind || length(value) != 36 {
		return deviceFacts{}, errProfileData
	}
	var uuid [37]byte
	uuid[36] = 0xff
	if copyString(value, &uuid, int64(len(uuid)), macRoman) != 1 || uuid[36] != 0 || !macPlatformUUID.MatchString(string(uuid[:36])) {
		return deviceFacts{}, errProfileData
	}
	return deviceFacts{platform: "darwin", uniqueID: string(uuid[:36])}, nil
}
