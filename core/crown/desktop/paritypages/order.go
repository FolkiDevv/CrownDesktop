package paritypages

import (
	"cmp"
	"strings"
	"unicode/utf8"
)

// Match ServerList::NaturalCompare without parsing a provider's numeric
// suffix as a machine integer. The number can be arbitrarily long.
func compareNames(a, b string) int {
	for a != "" && b != "" {
		if digit(a[0]) && digit(b[0]) {
			var left, right string
			left, a = number(a)
			right, b = number(b)
			if c := cmp.Compare(len(left), len(right)); c != 0 {
				return c
			}
			if c := strings.Compare(left, right); c != 0 {
				return c
			}
			continue
		}
		if c := cmp.Compare(a[0], b[0]); c != 0 {
			return c
		}
		a, b = a[1:], b[1:]
	}
	return cmp.Compare(len(a), len(b))
}

func digit(c byte) bool { return c >= '0' && c <= '9' }

func number(s string) (string, string) {
	n := 0
	for n < len(s) && digit(s[n]) {
		n++
	}
	return strings.TrimLeft(s[:n], "0"), s[n:]
}

func sortName(name string) string {
	name = strings.TrimSpace(name)
	first, n := utf8.DecodeRuneInString(name)
	second, m := utf8.DecodeRuneInString(name[n:])
	if first >= '🇦' && first <= '🇿' && second >= '🇦' && second <= '🇿' {
		if rest := strings.TrimSpace(name[n+m:]); rest != "" {
			name = rest
		}
	}
	return strings.ToLower(name)
}
