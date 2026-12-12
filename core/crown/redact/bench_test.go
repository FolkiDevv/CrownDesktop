package redact

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"
)

// The speed the issue asks for: a 5 MB log with 200 servers is cleaned in under 2 s on CI.

const benchLogBytes = 5 << 20

// benchSetup returns a redactor of 200 servers (domains, IPv4 and IPv6 addresses, single labels), 3 subscriptions and
// 200 secrets, and a synthetic sing-box / Xray log of 5 MB that names them.
func benchSetup() (*Redactor, string) {
	rnd := rand.New(rand.NewSource(1))
	word := func(n int) string {
		const letters = "abcdefghijklmnopqrstuvwxyz0123456789"
		b := make([]byte, n)
		for i := range b {
			b[i] = letters[rnd.Intn(len(letters))]
		}
		return string(b)
	}
	var servers, secrets, subs []string
	for i := 0; i < 200; i++ {
		switch i % 4 {
		case 0, 1:
			servers = append(servers, fmt.Sprintf("n%d-%s.provider%d.example", i, word(5), i%7))
		case 2:
			servers = append(servers, fmt.Sprintf("203.0.%d.%d", i%250, 1+i%200))
		default:
			servers = append(servers, fmt.Sprintf("2001:db8:%x::%x", i, i+1))
		}
		secrets = append(secrets, word(8+i%24))
	}
	for i := 0; i < 3; i++ {
		subs = append(subs, "https://sub"+fmt.Sprint(i)+".panel.example/api/"+word(24))
	}
	r := New(servers, subs, secrets, nil, nil)
	templates := []func() string{
		func() string {
			return fmt.Sprintf("+0300 2026-12-10 21:%02d:%02d INFO [%d %dms] outbound/vless[proxy]: outbound connection to %s:443",
				rnd.Intn(60), rnd.Intn(60), rnd.Intn(99999), rnd.Intn(900), servers[rnd.Intn(len(servers))])
		},
		func() string {
			return fmt.Sprintf("+0300 2026-12-10 21:00:00 DEBUG dns: exchanged www.%s.com A 60 via https://dns.google/dns-query", word(7))
		},
		func() string {
			return fmt.Sprintf("+0300 2026-12-10 21:00:00 INFO inbound/mixed[mixed-in]: inbound connection from 127.0.0.1:%d", 40000+rnd.Intn(20000))
		},
		func() string {
			return fmt.Sprintf("xray: [Info] [%d] proxy/socks: TCP Connect request to tcp:cdn.%s.net:443", rnd.Intn(1e6), word(6))
		},
		func() string {
			return fmt.Sprintf("+0300 2026-12-10 21:00:00 ERROR [%d] connection: open connection to %s:443 using outbound/vless[proxy]: dial tcp %s:443: i/o timeout",
				rnd.Intn(99999), word(9)+".example.org", servers[rnd.Intn(len(servers))])
		},
		func() string {
			return fmt.Sprintf("+0300 2026-12-10 21:00:00 WARN auth failed for user %s uuid %s", secrets[rnd.Intn(len(secrets))], "b831381d-6324-4d53-ad4f-8cda48b30811")
		},
		func() string {
			return fmt.Sprintf(`{"outbounds":[{"type":"vless","server":"%s","server_port":443,"uuid":"%s","tls":{"server_name":"%s"}}]}`,
				servers[rnd.Intn(len(servers))], secrets[rnd.Intn(len(secrets))], servers[rnd.Intn(len(servers))])
		},
		func() string {
			return "+0300 2026-12-10 21:00:00 INFO router: updated default interface Ethernet, index 7"
		},
	}
	var b strings.Builder
	for b.Len() < benchLogBytes {
		b.WriteString(templates[rnd.Intn(len(templates))]())
		b.WriteByte('\n')
	}
	return r, b.String()
}

func BenchmarkRedactText5MB(b *testing.B) {
	r, log := benchSetup()
	b.SetBytes(int64(len(log)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r.RedactText(log)
	}
}

func TestRedactText5MBUnderTwoSeconds(t *testing.T) {
	if testing.Short() {
		t.Skip("speed check")
	}
	r, log := benchSetup()
	start := time.Now()
	out := r.RedactText(log)
	elapsed := time.Since(start)
	t.Logf("%d bytes in %v", len(log), elapsed)
	if elapsed > 2*time.Second {
		t.Errorf("5 MB with 200 servers took %v, want under 2 s", elapsed)
	}
	if strings.Contains(out, "provider1.example") || strings.Contains(out, "203.0.") {
		t.Error("a server is left")
	}
}
