package crash

import "golang.org/x/sys/windows"

// moduleBase is the load address of the executable's image.
func moduleBase() (uintptr, bool) {
	var module windows.Handle
	if err := windows.GetModuleHandleEx(0, nil, &module); err != nil || module == 0 {
		return 0, false
	}
	return uintptr(module), true
}
