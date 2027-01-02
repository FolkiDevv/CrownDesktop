package desktop

import "golang.org/x/sys/windows"

func openCardLink(page string) bool {
	target, err := windows.UTF16PtrFromString(page)
	if err != nil {
		return false
	}
	verb, _ := windows.UTF16PtrFromString("open")
	return windows.ShellExecute(0, verb, target, nil, nil, 1) == nil
}
