package main

import "syscall"

func base() uintptr {
	h, _, _ := syscall.NewLazyDLL("kernel32.dll").NewProc("GetModuleHandleW").Call(0)
	return h
}
