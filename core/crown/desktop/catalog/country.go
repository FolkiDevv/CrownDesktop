// Package catalog imports the desktop server list and routing preferences
// from a consistent copy of the user's data. It never writes to the copy.
package catalog

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

type alias struct{ suffix, code string }

// Index the first word once. A subscription may contain thousands of different
// labels. Never keep a cache keyed by those labels (they can contain user data).
var names = make(map[string][]alias)
var codes = make(map[string]string, len(countries))

func init() {
	for _, c := range countries {
		codes[c.code] = c.code
		add := func(name string) {
			name = strings.ToLower(name)
			end := wordEnd(name)
			names[name[:end]] = append(names[name[:end]], alias{name[end:], c.code})
		}
		for _, name := range []string{c.english, c.russian} {
			switch name {
			case "Того", "Chad", "Jersey", "Мали", "Чад": // common words and first names
			default:
				if utf8.RuneCountInString(name) > 2 {
					add(name)
				}
			}
		}
		if c.aliases != "" {
			for _, name := range strings.Split(c.aliases, "|") {
				add(name)
			}
		}
	}
}

// Qt checks individual QChars at word boundaries. Digits, punctuation,
// and both surrogate halves of supplementary characters delimit words.
func letter(r rune) bool { return r <= 0xffff && unicode.IsLetter(r) }

func wordEnd(s string) int {
	for i, r := range s {
		if !letter(r) {
			return i
		}
	}
	return len(s)
}

func flag(s string) string {
	// All regional indicators start with the same UTF-8 byte.
	start := strings.IndexByte(s, 0xf0)
	if start < 0 {
		return ""
	}
	const a = 0x1f1e6
	var pair [2]byte
	for _, r := range s[start:] {
		switch {
		case r < a || r >= a+26:
			pair[0] = 0
		case pair[0] == 0:
			pair[0] = byte('A' + r - a)
		default:
			pair[1] = byte('A' + r - a)
			if code := codes[string(pair[:])]; code != "" {
				return code
			}
			pair[0] = 0
		}
	}
	return ""
}

func iso(word string) string {
	if len(word) != 2 {
		return ""
	}
	// Protocols, whitelist markers, common abbreviations and city names.
	switch word {
	case "AD", "AI", "AS", "BS", "BT", "CC", "CF", "GA", "GG", "ID", "LA", "MA", "MO", "MS", "NA", "NC", "PM", "PS", "RE", "SC", "SS", "ST", "TG", "TO", "TV", "VA", "WS", "YT":
		return ""
	}
	return codes[word]
}

// The longest key in the table fits in a short stack buffer. Keep arbitrarily
// long provider labels off the heap as well. TestCountry checks the bound.
const wordBytes = 64

func spellings(word string) []alias {
	var buf [wordBytes]byte
	key := buf[:0]
	for _, r := range word {
		if len(key) > wordBytes-utf8.UTFMax {
			return nil
		}
		if r < utf8.RuneSelf {
			// word contains ASCII letters only on this branch.
			key = append(key, byte(r)|0x20)
		} else {
			key = utf8.AppendRune(key, unicode.ToLower(r))
		}
	}
	return names[string(key)]
}

// Detect returns the first real country flag anywhere in the name, then
// the earliest whole alias or unambiguous uppercase ISO code. At the same
// position the longest spelling wins (e.g. Guinea vs Guinea-Bissau).
func Detect(name string) string {
	if code := flag(name); code != "" {
		return code
	}
	// Qt expands İ to i and a combining dot when lowercasing aliases.
	// That dot separates words for aliases, but not for uppercase ISO codes
	// (which Qt reads from the original spelling).
	if strings.Contains(name, "İ") {
		name = expandDottedI(name)
	}
	for len(name) > 0 {
		r, n := utf8.DecodeRuneInString(name)
		if !letter(r) {
			name = name[n:]
			continue
		}
		end := wordEnd(name)
		word := name[:end]
		if code := iso(word); code != "" {
			return code
		}
		best, size := "", -1
		for _, a := range spellings(word) {
			if len(a.suffix) <= size {
				continue
			}
			if a.suffix != "" {
				// Match punctuation and spaces literally, without normalizing the
				// display label before detection.
				rest := name[end:]
				if len(rest) < len(a.suffix) || !strings.EqualFold(rest[:len(a.suffix)], a.suffix) {
					continue
				}
				next, _ := utf8.DecodeRuneInString(rest[len(a.suffix):])
				if letter(next) {
					continue
				}
			}
			best, size = a.code, len(a.suffix)
		}
		if best != "" {
			return best
		}
		name = name[end:]
	}
	return ""
}

func expandDottedI(name string) string {
	var out strings.Builder
	for len(name) > 0 {
		at := strings.Index(name, "İ")
		if at < 0 {
			out.WriteString(name)
			break
		}
		out.WriteString(name[:at])
		out.WriteString("i\u0307")
		name = name[at+len("İ"):]
		end := wordEnd(name)
		out.WriteString(strings.ToLower(strings.ReplaceAll(name[:end], "İ", "i\u0307")))
		name = name[end:]
	}
	return out.String()
}

// Country uses the test result of this profile only when its own name gave no country.
func Country(name, tested string) string {
	if code := Detect(name); code != "" {
		return code
	}
	return codes[strings.ToUpper(strings.TrimSpace(tested))]
}
