package launchplan

import (
	"errors"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The agreed outcome of every row of the matrix (scope-protocols.md): what the Go generator does with it today.
var wantLaunch = map[string]Code{
	"autoselector": CodeNotPorted, "socks": CodeNotPorted, "http": CodeNotPorted, "shadowsocks": "",
	"trojan": CodeNotPorted, "vmess": CodeNotPorted, "vless": CodeNotPorted, "xrayvless": CodeNotPorted,
	"hysteria": CodeNotPorted, "tuic": CodeNotPorted, "naive": CodeNotPorted, "trusttunnel": CodeNotPorted,
	"anytls": CodeNotPorted, "mieru": CodeNotPorted, "snell": CodeNotPorted, "shadowtls": CodeNotPorted,
	"wireguard": CodeNotPorted, "masque": CodeNotPorted, "masque-client": CodeNotPorted, "openvpn": CodeNotPorted,
	"openconnect": CodeNotPorted, "ikev2": CodeNotPorted, "tailscale": CodeNotPorted, "ssh": CodeNotPorted,
	"dnstt": CodeNotPorted, "masterdns": CodeNotPorted,
	"direct": CodeRefused, "custom": CodeRefused, "extracore": CodeRefused, "chain": CodeNotPorted,
}

func codeOf(err error) Code {
	var refused *Error
	if errors.As(err, &refused) {
		return refused.Code
	}
	if err != nil {
		return "other"
	}
	return ""
}

func TestEveryRowHasItsAgreedLaunchOutcome(t *testing.T) {
	if len(registry) != len(wantLaunch) {
		t.Fatalf("registry has %d rows, the matrix %d", len(registry), len(wantLaunch))
	}
	for _, row := range Types() {
		want, ok := wantLaunch[row.ID]
		if !ok {
			t.Errorf("%s is in no row of the matrix", row.ID)
			continue
		}
		if got := codeOf(CanLaunch(row.ID)); got != want {
			t.Errorf("%s: launch outcome %q, want %q", row.ID, got, want)
		}
	}
	if got := codeOf(CanLaunch("vpnservice")); got != CodeUnknownType {
		t.Errorf("unknown type: %q, want %q", got, CodeUnknownType)
	}
}

// The rows that are not imported are exactly the local or refused ones; no refused row comes from a subscription.
func TestRowsOutsideImportAreLocalOrKept(t *testing.T) {
	for _, row := range registry {
		if row.Import == (row.Saved == SavedRuns) {
			continue
		}
		t.Errorf("%s: import %v with saved %v", row.ID, row.Import, row.Saved)
	}
	for _, id := range []string{"direct", "custom", "extracore", "chain"} {
		row, _ := Lookup(id)
		if row.Import || row.Subscription || row.Rename || row.Export != ExportArchive {
			t.Errorf("%s: %+v, want archive only", id, row)
		}
	}
	if row, _ := Lookup("autoselector"); !row.Subscription || row.Rename || row.Import {
		t.Errorf("autoselector: %+v, want a recount from subscriptions and no import", row)
	}
}

func TestAliasesStayInsideTheRegistry(t *testing.T) {
	for alias, id := range map[string]string{"hysteria2": "hysteria", "openvpn-client": "openvpn", "ikev2-client": "ikev2"} {
		if got, ok := Canonical(alias); !ok || got != id {
			t.Errorf("%s → %s %v, want %s", alias, got, ok, id)
		}
		if row, ok := Lookup(alias); !ok || row.ID != id {
			t.Errorf("Lookup(%s) = %s %v", alias, row.ID, ok)
		}
	}
	if _, ok := Canonical("warp"); ok {
		t.Error("warp is a registry type")
	}
}

func TestSchemes(t *testing.T) {
	cases := map[string]string{
		"ss": "shadowsocks", "SS": "shadowsocks", "socks4a": "socks", "https": "http", "hy2+realm+http": "hysteria",
		"naive+quic": "naive", "tt": "trusttunnel", "mierus": "mieru", "amneziawg": "wireguard",
		"masque": "masque-client", "dnst": "dnstt", "stormdns": "masterdns", "vless": "vless",
	}
	for scheme, want := range cases {
		row, err := SchemeType(scheme)
		if err != nil || row.ID != want {
			t.Errorf("%s → %s %v, want %s", scheme, row.ID, err, want)
		}
	}
	if code := codeOf(func() error { _, err := SchemeType("warp"); return err }()); code != CodeRefused {
		t.Errorf("warp: %q, want refused", code)
	}
	for _, scheme := range []string{"ts", "crown", "vpn", "file", ""} {
		if code := codeOf(func() error { _, err := SchemeType(scheme); return err }()); code != CodeUnknownType {
			t.Errorf("%q: %q, want unknown", scheme, code)
		}
	}
	seen := map[string]string{}
	for _, row := range registry {
		for _, scheme := range row.Schemes {
			if other, twice := seen[scheme]; twice {
				t.Errorf("scheme %s is in %s and %s", scheme, other, row.ID)
			}
			seen[scheme] = row.ID
		}
	}
}

// The registry follows the table of scope-protocols.md: the same IDs in the same order, the same schemes.
func TestRegistryFollowsTheMatrixDocument(t *testing.T) {
	text, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "design", "migration", "scope-protocols.md"))
	if err != nil {
		t.Fatal(err)
	}
	row := regexp.MustCompile("(?m)^\\| `([a-z0-9-]+)` \\| ([^|]*) \\|")
	var ids []string
	for _, match := range row.FindAllStringSubmatch(string(text), -1) {
		id, imports := match[1], match[2]
		ids = append(ids, id)
		got, ok := Lookup(id)
		if !ok {
			continue
		}
		// The schemes are the comma-separated words before the first " · ", if that part has no "S " or "C " mark.
		first := strings.Split(imports, " · ")[0]
		if strings.HasPrefix(first, "S ") || strings.HasPrefix(first, "C ") || first == "Нет" {
			continue
		}
		for _, scheme := range strings.Split(first, ", ") {
			scheme = strings.TrimSpace(strings.TrimSuffix(scheme, " по выбору движка"))
			if !slices.Contains(got.Schemes, scheme) && !(id == "xrayvless" && scheme == "vless") && !(id == "masque" && scheme == "masque") {
				t.Errorf("%s: scheme %s of the matrix is not in the registry", id, scheme)
			}
		}
	}
	var registered []string
	for _, row := range registry {
		registered = append(registered, row.ID)
	}
	if !slices.Equal(ids, registered) {
		t.Errorf("matrix IDs %v\nregistry IDs %v", ids, registered)
	}
}

// The package stays portable: the standard library only, so core/mobile and the shared core can import it without
// the desktop RPC code or sing-box.
func TestImportsOnlyTheStandardLibrary(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, spec := range parsed.Imports {
			path, _ := strconv.Unquote(spec.Path.Value)
			if first := strings.Split(path, "/")[0]; strings.Contains(first, ".") || first == "ThroneCore" {
				t.Errorf("%s imports %s", file, path)
			}
		}
	}
}
