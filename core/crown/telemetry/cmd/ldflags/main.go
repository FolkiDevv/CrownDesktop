// Command ldflags checks the telemetry build values in CROWN_TELEMETRY_URL, CROWN_TELEMETRY_DOMAINS and
// CROWN_TELEMETRY_KEYS (telemetry.ParseBuildValues) and prints the -X flags that link them into the core; nothing when
// none is set. A bad value fails it with a message that names the variable and never repeats its value.
// script/build_go.sh runs it.
package main

import (
	"fmt"
	"os"
	"strings"

	"ThroneCore/crown/telemetry"
)

const pkg = "ThroneCore/crown/telemetry."

func main() {
	values, err := telemetry.ParseBuildValues(os.Getenv("CROWN_TELEMETRY_URL"), os.Getenv("CROWN_TELEMETRY_DOMAINS"),
		os.Getenv("CROWN_TELEMETRY_KEYS"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "telemetry build values:", err)
		os.Exit(1)
	}
	var flags []string
	for name, value := range map[string]string{"buildURL": values.URL, "buildDomains": values.Domains, "buildKeys": values.Keys} {
		if value != "" {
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
