// Package keywords recognizes the servers for whitelists by the keywords in their names (traffic-modes spec
// "Распознавание серверов для белых списков"): a server is one when its name holds one of the configured keywords as
// a whole word, ignoring case. There is no other way to mark a server.
//
// The behavior follows WhitelistKeywords.kt of FolkiDevv/Crown (ADR 0003). The keywords come from
// checkconfig.Config.WLKeywords.
package keywords

import (
	"slices"
	"strings"
	"unicode"
)

// nothing matches nothing: no keyword configured means no server for whitelists.
const nothing = "(?!)"

// Pattern returns a regular expression found in a name that holds any of keywords as a word: the keyword quoted, not
// preceded or followed by a letter, so «БС» matches in «RU LTE обход БС» and «БС-2» but not inside «ОБСЕРВАТОРИЯ»,
// and «LTE» not in «SPLTEST». Digits and punctuation count as word boundaries («LTE2»). Keywords are trimmed, empty
// ones dropped and repeats kept once. The string is exactly the one regex() of the Kotlin code returns.
//
// The pattern is a Java regular expression with a lookbehind, so Go's regexp cannot compile it. It goes to the
// auto-selector's tier filters as it is. To match the way Java does with CASE_INSENSITIVE | UNICODE_CASE and find(),
// compile it with QRegularExpression::CaseInsensitiveOption and search it with match() (not an anchored match).
// Qt always compiles in UTF mode (PCRE2_UTF), where \p{L} and caseless matching of non-ASCII letters (Cyrillic «бс»
// and «БС») work without UseUnicodePropertiesOption, so no other option is needed. The one known difference is the
// Turkish «ı» and «İ»: Java takes them for «i» (upper case, then lower case), PCRE2 folding does not.
func Pattern(keywords []string) string {
	words := normalize(keywords)
	if len(words) == 0 {
		return nothing
	}
	quoted := make([]string, len(words))
	for i, word := range words {
		quoted[i] = quote(word)
	}
	return `(?<!\p{L})(?:` + strings.Join(quoted, "|") + `)(?!\p{L})`
}

// NotPattern returns a regular expression found in exactly the names Pattern is not found in: the ordinary servers.
// It is compiled and searched the same way as Pattern.
func NotPattern(keywords []string) string {
	return `(?s)^(?!.*` + Pattern(keywords) + `)`
}

// IsWhitelistServer reports whether name holds one of keywords as a whole word, ignoring case, as Pattern finds it.
// It does not use regular expressions: RE2 has no lookbehind.
func IsWhitelistServer(name string, keywords []string) bool {
	words := normalize(keywords)
	if len(words) == 0 {
		return false
	}
	runes := []rune(name)
	for start := range runes {
		if start > 0 && unicode.IsLetter(runes[start-1]) {
			continue
		}
		for _, word := range words {
			if end, ok := matchAt(runes, start, word); ok && (end == len(runes) || !unicode.IsLetter(runes[end])) {
				return true
			}
		}
	}
	return false
}

// matchAt compares word with runes from start rune by rune, ignoring case, and returns where the match ends.
func matchAt(runes []rune, start int, word string) (int, bool) {
	i := start
	for _, want := range word {
		if i == len(runes) || !equalFold(runes[i], want) {
			return 0, false
		}
		i++
	}
	return i, true
}

// equalFold compares two characters the way Java does with CASE_INSENSITIVE | UNICODE_CASE: one against one, each
// mapped to upper case and then to lower case, so «ı» and «I» equal «i» as in Java.
func equalFold(a, b rune) bool {
	return a == b || unicode.ToLower(unicode.ToUpper(a)) == unicode.ToLower(unicode.ToUpper(b))
}

// normalize trims the keywords as Kotlin's trim() does, drops the empty ones and keeps each once, in order.
func normalize(keywords []string) []string {
	words := make([]string, 0, len(keywords))
	for _, keyword := range keywords {
		word := strings.TrimFunc(keyword, isKotlinWhitespace)
		if word != "" && !slices.Contains(words, word) {
			words = append(words, word)
		}
	}
	return words
}

// isKotlinWhitespace is Kotlin's Char.isWhitespace: Character.isWhitespace or Character.isSpaceChar, that is every
// space, line and paragraph separator plus the ASCII controls \t \n \v \f \r and \x1C–\x1F.
func isKotlinWhitespace(r rune) bool {
	return unicode.In(r, unicode.Z) || r >= '\t' && r <= '\r' || r >= 0x1C && r <= 0x1F
}

// quote is Java's Pattern.quote: the text between \Q and \E, with every \E inside it closed, escaped and reopened.
func quote(s string) string {
	if !strings.Contains(s, `\E`) {
		return `\Q` + s + `\E`
	}
	var b strings.Builder
	b.WriteString(`\Q`)
	for {
		i := strings.Index(s, `\E`)
		if i < 0 {
			break
		}
		b.WriteString(s[:i])
		b.WriteString(`\E\\E\Q`)
		s = s[i+2:]
	}
	b.WriteString(s)
	b.WriteString(`\E`)
	return b.String()
}
