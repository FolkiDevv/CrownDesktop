package main

import (
	"bufio"
	"os"
	"strconv"
	"strings"
)

func base() uintptr {
	exe, _ := os.Readlink("/proc/self/exe")
	f, _ := os.Open("/proc/self/maps")
	s := bufio.NewScanner(f)
	for s.Scan() {
		fs := strings.Fields(s.Text())
		if len(fs) >= 6 && fs[5] == exe && fs[2] == "00000000" {
			a, _, _ := strings.Cut(fs[0], "-")
			v, _ := strconv.ParseUint(a, 16, 64)
			return uintptr(v)
		}
	}
	return 0
}
