package crash

import (
	"bufio"
	"os"
	"strconv"
	"strings"
)

// moduleBase is the lowest mapping of the executable in /proc/self/maps: 0x400000 for a non-PIE Go binary.
func moduleBase() (uintptr, bool) {
	exe, err := os.Readlink("/proc/self/exe")
	if err != nil {
		return 0, false
	}
	maps, err := os.Open("/proc/self/maps")
	if err != nil {
		return 0, false
	}
	defer maps.Close()
	scanner := bufio.NewScanner(maps)
	for scanner.Scan() {
		// 00400000-00452000 r-xp 00000000 08:02 173521 /usr/bin/ThroneCore
		fields := strings.Fields(scanner.Text())
		if len(fields) < 6 || strings.Join(fields[5:], " ") != exe || fields[2] != "00000000" {
			continue
		}
		start, _, _ := strings.Cut(fields[0], "-")
		base, err := strconv.ParseUint(start, 16, 64)
		if err != nil {
			return 0, false
		}
		return uintptr(base), true
	}
	return 0, false
}
