// Command ldflags checks the telemetry build values in CROWN_TELEMETRY_URL, CROWN_TELEMETRY_DOMAINS and
// CROWN_TELEMETRY_KEYS (telemetry.ParseBuildValues) and prints the -X flags that link them into the core; nothing when
// none is set. A bad value fails it with a message that names the variable and never repeats its value.
// script/build_go.sh runs it.
//
// On GitHub Actions CROWN_TELEMETRY_DOMAINS takes only hashes: the logs of a public repository show the variables in
// the clear. `go run ./crown/telemetry/cmd/ldflags -hash host...` prints the hashes to set instead of the hosts.
package main

import (
	"fmt"
	"os"
	"regexp"
	"strings"

	"ThroneCore/crown/telemetry"
)

const pkg = "ThroneCore/crown/telemetry."

var hashRe = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "-hash" {
		for _, host := range os.Args[2:] {
			if normalized := telemetry.NormalizeHost(host); normalized != "" {
				fmt.Println(telemetry.DomainHash(normalized))
			} else {
				fmt.Fprintln(os.Stderr, "not a host name or an IP address:", host)
				os.Exit(1)
			}
		}
		return
	}
	if os.Getenv("GITHUB_ACTIONS") == "true" {
		for _, entry := range strings.Split(os.Getenv("CROWN_TELEMETRY_DOMAINS"), ",") {
			if entry = strings.TrimSpace(entry); entry != "" && !hashRe.MatchString(entry) {
				fmt.Fprintln(os.Stderr, "telemetry build values: on CI CROWN_TELEMETRY_DOMAINS takes only the SHA-256 hashes"+
					" of the hosts, as the CI logs show it (go run ./crown/telemetry/cmd/ldflags -hash host)")
				os.Exit(1)
			}
		}
	}
	values, err := telemetry.ParseBuildValues(os.Getenv("CROWN_TELEMETRY_URL"), os.Getenv("CROWN_TELEMETRY_DOMAINS"),
		os.Getenv("CROWN_TELEMETRY_KEYS"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "telemetry build values:", err)
		os.Exit(1)
	}
	var flags []string
	// In a fixed order: the same values give the same flags, and so the same build.
	for _, flag := range [][2]string{{"buildURL", values.URL}, {"buildDomains", values.Domains}, {"buildKeys", values.Keys}} {
		if name, value := flag[0], flag[1]; value != "" {
			// Normalized values hold no quote or space: the flags pass through the shell as they are.
			flags = append(flags, "-X '"+pkg+name+"="+value+"'")
		}
	}
	if values.URL != "" {
		fmt.Fprintln(os.Stderr, "telemetry build values: on")
	} else {
		fmt.Fprintln(os.Stderr, "telemetry build values: no CROWN_TELEMETRY_URL, the core is built without telemetry")
	}
	fmt.Print(strings.Join(flags, " "))
}
