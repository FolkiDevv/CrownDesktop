package catalog

import (
	"strings"
	"testing"
)

func TestCountry(t *testing.T) {
	for _, tc := range []struct{ name, tested, want string }{
		{"US first 🇪🇺 🇨🇦 🇩🇪", "FR", "CA"},
		{"🇿🇿🇩🇪", "", "DE"},
		{"DE1 [NL] Switzerland", "", "DE"},
		{"sweDE nld fr", "", ""},
		{"WS SS BS TG YT VA LA AD", " fr ", "FR"},
		{"new zealand-1 USA", "", "NZ"},
		{"uk 1", "", "GB"},
		{"GUINEA-BISSAU", "", "GW"},
		{"Гвинея-Бисау", "", "GW"},
		{"Германия 2", "NL", "DE"},
		{"Виргинские острова (США)", "", "VI"},
		{"того Chad Jersey Мали Чад", "EU", ""},
		{"Англия Германия", "", "GB"},
		{"Индонезия 🇪🇺", "", "ID"},
		{"TÜRKİYE", "id", "ID"},
		{"RUSSİA Colombia", "DE", "CO"},
		{"İFR", "NL", "NL"},
		{"İFrance", "GB", "FR"},
		{"𐐒DE𐐒", "", "DE"},
		{"DEмой", "", ""},
		{"-", " XK ", "XK"},
		{"-", "zz", ""},
	} {
		if got := Country(tc.name, tc.tested); got != tc.want {
			t.Errorf("%q, %q: got %q want %q", tc.name, tc.tested, got, tc.want)
		}
	}
	if len(codes) != 250 {
		t.Errorf("%d country codes", len(codes))
	}
	for word := range names {
		if len(spellings(word)) == 0 {
			t.Errorf("unreachable spelling: %q", word)
		}
	}
	for _, c := range countries {
		flag := string(rune(c.code[0]-'A')+0x1f1e6) + string(rune(c.code[1]-'A')+0x1f1e6)
		if got := Country("FR "+flag, "US"); got != c.code {
			t.Errorf("flag %s: %q", c.code, got)
		}
		for _, name := range strings.Split(c.aliases, "|") {
			if name != "" && Detect(name) != c.code {
				t.Errorf("alias %q: %s", name, Detect(name))
			}
		}
	}
}

func BenchmarkCountry(b *testing.B) {
	samples := []string{"DE1-WS", "proxy-🇵🇱 Frankfurt", "США 10", "неизвестно", "United States of America", "North 30", "WL Германия", "🇳🇱 Amsterdam"}
	b.ReportAllocs()
	i := 0
	for b.Loop() {
		Country(samples[i%len(samples)], "")
		i++
	}
}
