package keywords

import (
	"os"
	"slices"
	"strings"
	"testing"

	"ThroneCore/crown/checkconfig"
)

// The scenarios of WhitelistKeywordsTest.kt, one for one.

var keywords = []string{"БС", "белые списки", "LTE", "WL", "white list"}

func checkNames(t *testing.T, words []string, want bool, names ...string) {
	t.Helper()
	for _, name := range names {
		if got := IsWhitelistServer(name, words); got != want {
			t.Errorf("IsWhitelistServer(%q, %q) = %v, want %v", name, words, got, want)
		}
	}
}

func TestSpecExample(t *testing.T) {
	checkNames(t, keywords, true, "RU LTE обход БС")
}

func TestCaseIsIgnored(t *testing.T) {
	checkNames(t, keywords, true, "ru lte", "обход бс", "Сервер Бс", "БЕЛЫЕ СПИСКИ · Москва", "Germany wl", "Mts WHITE LIST")
}

func TestCyrillicKeywordsMatchAsWords(t *testing.T) {
	checkNames(t, keywords, true, "🇷🇺 Москва [БС]", "БС-2", "Москва БС2", "белые списки")
	checkNames(t, keywords, false, "ОБСЕРВАТОРИЯ", "Обслуживание", "сервер РБС")
}

func TestNoFalseMatchesInsideWords(t *testing.T) {
	checkNames(t, keywords, false, "SPLTEST 1", "Delta Netherlands", "Bowling", "WLAN Finland", "Germany 2", "")
}

func TestDigitsAndPunctuationAreBoundaries(t *testing.T) {
	checkNames(t, keywords, true, "LTE1", "RU-LTE-1", "(WL) Kazan", "ru_lte")
}

func TestRegexMetacharactersAreEscaped(t *testing.T) {
	words := []string{"a.b", "c+", "[x]", `\E(`}
	checkNames(t, words, true, "server a.b", "c+ 1", "srv [x]", `srv \E( 1`)
	checkNames(t, words, false, "server axb", "cc 1", "srv x")
}

func TestNoKeywordsMatchNothing(t *testing.T) {
	checkNames(t, nil, false, "RU LTE обход БС")
	checkNames(t, []string{"  ", ""}, false, "anything")
	// notRegex(emptyList()) is found in every name: (?s)^(?!.*(?!)) has a lookahead that never matches.
	if got := NotPattern(nil); got != `(?s)^(?!.*(?!))` {
		t.Errorf("NotPattern(nil) = %q", got)
	}
}

// TestNotRegexSelectsTheOrdinaryServers is notRegexSelectsTheOrdinaryServers: the Java tier filters (regex and
// notRegex) are checked by Golden.java itself, which golden.txt is the output of; here the Go matcher agrees with
// them on the same names.
func TestNotRegexSelectsTheOrdinaryServers(t *testing.T) {
	checkNames(t, keywords, true, "RU LTE обход БС", "Москва БС", "germany wl", "ru lte\nline two")
	checkNames(t, keywords, false, "Germany 2", "ОБСЕРВАТОРИЯ", "SPLTEST", "WLAN", "")
}

// TestMatchesJavaOnCorpus compares IsWhitelistServer with what Pattern finds in Java, with the keywords of
// config.json, and with Java's case folding of single characters.
func TestMatchesJavaOnCorpus(t *testing.T) {
	g := readGolden(t)
	if len(g.verdicts) < 30 || len(g.folds) < 100 {
		t.Fatalf("golden.txt holds only %d verdicts and %d folds", len(g.verdicts), len(g.folds))
	}
	bundled := checkconfig.Bundled().WLKeywords
	for name, want := range g.verdicts {
		name := strings.ReplaceAll(name, `\n`, "\n")
		if got := IsWhitelistServer(name, bundled); got != want {
			t.Errorf("IsWhitelistServer(%q) = %v, Java finds %v", name, got, want)
		}
	}
	for _, f := range g.folds {
		if got := IsWhitelistServer(f.name, []string{f.keyword}); got != f.want {
			t.Errorf("IsWhitelistServer(%q, %q) = %v, Java finds %v", f.name, f.keyword, got, f.want)
		}
	}
}

// The keyword sets of Golden.java, in its order.
var goldenSets = [][]string{
	nil, // filled from checkconfig: the keywords of config.json
	{},
	{"  ", ""},
	{"a.b", "c+", "[x]", `\E(`},
	{" LTE ", "LTE", " WL ", "\tx\\Ey\\E\u001f"},
}

func TestPatternsMatchKotlin(t *testing.T) {
	g := readGolden(t)
	sets := slices.Clone(goldenSets)
	sets[0] = checkconfig.Bundled().WLKeywords
	if want := []string{"БС", "белые списки", "белый список", "белых списков", "whitelist", "white list", "WL", "LTE", "Обход"}; !slices.Equal(sets[0], want) {
		t.Fatalf("config.json keywords changed to %q: regenerate golden.txt with Golden.java", sets[0])
	}
	if len(g.patterns) != len(sets) {
		t.Fatalf("golden.txt has %d pattern pairs, want %d", len(g.patterns), len(sets))
	}
	for i, words := range sets {
		if got := Pattern(words); got != g.patterns[i][0] {
			t.Errorf("Pattern(%q)\n got %s\nwant %s", words, got, g.patterns[i][0])
		}
		if got := NotPattern(words); got != g.patterns[i][1] {
			t.Errorf("NotPattern(%q)\n got %s\nwant %s", words, got, g.patterns[i][1])
		}
	}
}

type fold struct {
	want          bool
	keyword, name string
}

type golden struct {
	patterns [][2]string
	verdicts map[string]bool
	folds    []fold
}

// readGolden reads testdata/golden.txt, the output of `java testdata/Golden.java`.
func readGolden(t *testing.T) golden {
	t.Helper()
	data, err := os.ReadFile("testdata/golden.txt")
	if err != nil {
		t.Fatal(err)
	}
	g := golden{verdicts: map[string]bool{}}
	for line := range strings.Lines(strings.ReplaceAll(string(data), "\r\n", "\n")) {
		fields := strings.Split(strings.TrimSuffix(line, "\n"), "\t")
		switch fields[0] {
		case "P":
			g.patterns = append(g.patterns, [2]string{fields[1]})
		case "N":
			g.patterns[len(g.patterns)-1][1] = fields[1]
		case "M":
			g.verdicts[fields[2]] = fields[1] == "true"
		case "F":
			g.folds = append(g.folds, fold{fields[1] == "true", fields[2], fields[3]})
		default:
			t.Fatalf("bad golden line %q", line)
		}
	}
	return g
}
