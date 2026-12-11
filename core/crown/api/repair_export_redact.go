package api

import (
	"fmt"
	"net"
	"net/url"
	"strings"

	"ThroneCore/crown/repair/report"
)

// newReportRedactor is the cleaning of the «Починка» archive with the request's servers, subscriptions and secrets.
//
// TODO(#86): a stand-in until the report redactor (core/crown/redact) lands; then this becomes redact.New(servers,
// subscriptions, secrets, nil, nil). It hides only the given values, without the redactor's patterns (URLs, IPs…):
// each one, in any ASCII case, becomes <server-N> (a host:port server's host too), <subscription-N> (its host
// <subscription-N-host>) or <redacted>. JSON files are cleaned string by string (report.RedactJSON), so the values'
// JSON escapes do not hide them.
func newReportRedactor(servers, subscriptions, secrets []string) report.Redactor {
	r := &literalRedactor{root: &trieNode{}}
	for i, subscription := range subscriptions {
		r.add(subscription, fmt.Sprintf("<subscription-%d>", i+1))
		r.add(hostOf(subscription), fmt.Sprintf("<subscription-%d-host>", i+1))
	}
	for i, server := range servers {
		label := fmt.Sprintf("<server-%d>", i+1)
		r.add(server, label)
		if host, _, err := net.SplitHostPort(strings.TrimSpace(server)); err == nil {
			r.add(host, label)
		}
	}
	for _, secret := range secrets {
		r.add(secret, "<redacted>")
	}
	return r
}

// hostOf is the host of a subscription link, with or without its scheme; "" when it has none.
func hostOf(link string) string {
	link = strings.TrimSpace(link)
	if !strings.Contains(link, "://") {
		link = "https://" + link
	}
	if u, err := url.Parse(link); err == nil {
		return u.Hostname()
	}
	return ""
}

// literalRedactor replaces the longest listed value at each position of the text, in any ASCII case, in one pass
// over a trie of the values: the time grows with the text, not with the number of values.
type literalRedactor struct {
	root *trieNode
}

type trieNode struct {
	next  map[byte]*trieNode
	label string
}

func (r *literalRedactor) add(value, label string) {
	value = strings.TrimSpace(value)
	// A value this short would eat the text around it.
	if len(value) < 3 {
		return
	}
	node := r.root
	for i := 0; i < len(value); i++ {
		c := lower(value[i])
		if node.next == nil {
			node.next = map[byte]*trieNode{}
		}
		child, ok := node.next[c]
		if !ok {
			child = &trieNode{}
			node.next[c] = child
		}
		node = child
	}
	// The first label given to a value stays: a subscription before a server with the same text.
	if node.label == "" {
		node.label = label
	}
}

func (r *literalRedactor) RedactText(text string) string {
	if r.root.next == nil {
		return text
	}
	var b strings.Builder
	start := 0 // text[start:i] is not copied yet
	for i := 0; i < len(text); {
		node, end, label := r.root, 0, ""
		for j := i; j < len(text); j++ {
			node = node.next[lower(text[j])]
			if node == nil {
				break
			}
			if node.label != "" {
				end, label = j+1, node.label
			}
		}
		if label == "" {
			i++
			continue
		}
		b.WriteString(text[start:i])
		b.WriteString(label)
		i, start = end, end
	}
	if start == 0 {
		return text
	}
	b.WriteString(text[start:])
	return b.String()
}

func lower(c byte) byte {
	if 'A' <= c && c <= 'Z' {
		return c + 'a' - 'A'
	}
	return c
}
