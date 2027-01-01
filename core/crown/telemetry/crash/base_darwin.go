package crash

import "unsafe"

// moduleBase is the executable's Mach-O header, found without cgo (and so without dyld's image list): the header is the
// start of the __TEXT segment, which holds all the code and is mapped whole, so walking down from any function meets it
// before an unmapped page.
func moduleBase() (uintptr, bool) {
	const (
		page    = 4096
		most    = 1 << 30
		magic64 = 0xfeedfacf
		execute = 2 // MH_EXECUTE
	)
	entry := goexitEntry()
	if entry == 0 {
		return 0, false
	}
	first := entry &^ (page - 1)
	for at := first; at > page && first-at < most; at -= page {
		// The address of mapped code, not of a Go object: nothing for the garbage collector to move.
		header := *(**machHeader)(unsafe.Pointer(&at))
		if header.magic == magic64 && header.fileType == execute {
			return at, true
		}
	}
	return 0, false
}

// machHeader is the start of mach_header_64.
type machHeader struct {
	magic, cpuType, cpuSubtype, fileType uint32
}
