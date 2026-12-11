package redact

import (
	"regexp"
	"testing"
)

// The key/value scanners find what the Kotlin patterns find. The oracles are the patterns written for RE2: the
// backreference `("?)…\1` as two alternatives (quoted key first), which RE2 runs as Java's backtracking would.

const (
	oracleSecretKey = `[\w\-]*(?:password|passwd|pass|secret|token|key|uuid|auth|psk|short_id)[\w\-]*`
	oracleSecretVal = reString + `|` + reArray + `|` + reObject + `|[^\s,;&}\]]+`
	oracleServerKey = `server|server_name|sni|host|address|path|service_name`
	oracleServerVal = `"(?:[^"\\]|\\.)*"|[^\s,;&}\]]+`
)

func oracle(key, value string) *regexp.Regexp {
	// The separator is Java's \s, which has \v; RE2's has not.
	pair := `(` + key + `)([ \t\n\x0B\f\r]*[:=][ \t\n\x0B\f\r]*)(` + value + `)`
	return regexp.MustCompile(`(?i)"` + pair[:len(key)+2] + `"` + pair[len(key)+2:] + `|` + pair)
}

var oracles = []struct {
	name   string
	rule   *pairRule
	oracle *regexp.Regexp
}{
	{"secret", logSecret, oracle(oracleSecretKey, oracleSecretVal)},
	{"server", logServer, oracle(oracleServerKey, oracleServerVal)},
	{"camel", camelSecret, oracle(camelSecretKeys, camelSecretValue)},
}

func oracleReplace(re *regexp.Regexp, s string) string {
	return replaceGroups(re, s, func(g func(int) string) string {
		quote, key, separator, value := `"`, g(1), g(2), g(3)
		if key == "" {
			quote, key, separator, value = "", g(4), g(5), g(6)
		}
		return "[" + quote + "|" + key + "|" + separator + "|" + value + "]"
	})
}

func scannerReplace(rule *pairRule, s string) string {
	return rule.replace(s, func(quote, key, separator, value string) string {
		return "[" + quote + "|" + key + "|" + separator + "|" + value + "]"
	})
}

var pairSeeds = []string{
	`{"password": "x y", "uuid":"b831381d", "server":"vpn.example.com","server_port":443}`,
	`password=hunter2; token = abc,auth:{"u":"v"} "secrets":["a","b"]`,
	`myhost=foo host_name=bar xserver_name: baz "sni":"front" path=/ws?ed=2048`,
	`"password=x" "passwordless" key= ,key=;"key" : [1,[2,"]"]] "seed":"s" shortIds:["a","b"]`,
	`"serverName":"x","SERVICE_NAME"="y" verify-peer-cert-by-name=z mldsa65Verify:"\"q\""`,
	`a=password=b "pass"="unterminated  "key":{"a":{"b":"c"}}x`,
}

func TestPairScannersMatchTheirPatterns(t *testing.T) {
	for _, o := range oracles {
		for _, s := range pairSeeds {
			if want, got := oracleReplace(o.oracle, s), scannerReplace(o.rule, s); want != got {
				t.Errorf("%s on %q:\nwant %s\n got %s", o.name, s, want, got)
			}
		}
	}
}

func FuzzPairScanners(f *testing.F) {
	for _, s := range pairSeeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		// RE2's (?i) folds "ſ" to "s" and the Kelvin sign to "k", Java's (?i) only ASCII: the oracle holds for ASCII.
		for i := 0; i < len(s); i++ {
			if s[i] >= 0x80 {
				return
			}
		}
		for _, o := range oracles {
			if want, got := oracleReplace(o.oracle, s), scannerReplace(o.rule, s); want != got {
				t.Fatalf("%s on %q:\nwant %s\n got %s", o.name, s, want, got)
			}
		}
	})
}
