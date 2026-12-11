package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"
)

// errRedactionTimeout: the cleaning took longer than its budget; the archive is refused, never sent half cleaned.
var errRedactionTimeout = errors.New("repair export: cleaning the report took too long")

// redactionBudget is the most time the cleaning of one archive may take (the client waits 60 s for the answer).
const redactionBudget = 45 * time.Second

// newReportRedactor is the cleaning of the «Починка» archive with the request's servers, subscriptions and secrets.
//
// TODO(#86): a stand-in until the report redactor (core/crown/redact) lands; then this becomes redact.New(servers,
// subscriptions, secrets, nil, nil). It hides only the given values, without the redactor's patterns (URLs, IPs…):
// each one, in any ASCII case and in its JSON-escaped forms, becomes <server-N> (a host:port server's host too),
// <subscription-N> (its host <subscription-N-host>) or <redacted>. JSON files are also cleaned string by string
// (report.RedactJSON).
func newReportRedactor(servers, subscriptions, secrets []string) *literalRedactor {
	r := &literalRedactor{nodes: []trieNode{{}}, deadline: time.Now().Add(redactionBudget)}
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
	candidates := []string{link}
	// No scheme of its own (a "://" in its query is not one): read it as an https link.
	if i := strings.Index(link, "://"); i <= 0 || strings.ContainsAny(link[:i], "/?#") {
		candidates = append(candidates, "https://"+link)
	}
	for _, candidate := range candidates {
		if u, err := url.Parse(candidate); err == nil && u.Hostname() != "" {
			return u.Hostname()
		}
	}
	// A link url.Parse refuses (a bad escape, a space): the host by hand.
	host := link
	if i := strings.Index(host, "://"); i >= 0 {
		host = host[i+3:]
	}
	if i := strings.IndexAny(host, "/?#"); i >= 0 {
		host = host[:i]
	}
	if i := strings.LastIndex(host, "@"); i >= 0 {
		host = host[i+1:]
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return strings.Trim(host, "[]")
}

// literalRedactor replaces the longest listed value at each position of the text, in any ASCII case, by a walk of a
// trie of the values. The trie is flat (one slice of nodes); the walk stops at the deadline, and Err then refuses the
// whole archive.
type literalRedactor struct {
	nodes    []trieNode
	deadline time.Time
	err      error
}

type trieNode struct {
	edges []trieEdge
	label string
}

type trieEdge struct {
	c     byte
	child int32
}

func (r *literalRedactor) child(node int32, c byte) int32 {
	for _, e := range r.nodes[node].edges {
		if e.c == c {
			return e.child
		}
	}
	return -1
}

// add puts value and its JSON-escaped forms (a log line may hold JSON) in the trie.
func (r *literalRedactor) add(value, label string) {
	value = strings.TrimSpace(value)
	// A value this short would eat the text around it.
	if len(value) < 3 {
		return
	}
	forms := []string{value, strings.ReplaceAll(value, "/", `\/`)}
	for _, escapeHTML := range []bool{true, false} {
		var b bytes.Buffer
		encoder := json.NewEncoder(&b)
		encoder.SetEscapeHTML(escapeHTML)
		if encoder.Encode(value) == nil {
			quoted := strings.TrimSuffix(b.String(), "\n")
			forms = append(forms, quoted[1:len(quoted)-1])
		}
	}
	for _, form := range forms {
		r.addForm(form, label)
	}
}

func (r *literalRedactor) addForm(value, label string) {
	node := int32(0)
	for i := 0; i < len(value); i++ {
		c := lower(value[i])
		next := r.child(node, c)
		if next < 0 {
			next = int32(len(r.nodes))
			r.nodes = append(r.nodes, trieNode{})
			r.nodes[node].edges = append(r.nodes[node].edges, trieEdge{c, next})
		}
		node = next
	}
	// The first label given to a value stays: a subscription before a server with the same text.
	if r.nodes[node].label == "" {
		r.nodes[node].label = label
	}
}

// Err is errRedactionTimeout when a text was not cleaned in time.
func (r *literalRedactor) Err() error { return r.err }

func (r *literalRedactor) RedactText(text string) string {
	if r.err != nil {
		return ""
	}
	if len(r.nodes[0].edges) == 0 {
		return text
	}
	var b strings.Builder
	start := 0 // text[start:i] is not copied yet
	// steps counts the trie steps; the clock is read every 4096 of them, however deep the walks go.
	for i, steps, nextCheck := 0, 0, 0; i < len(text); {
		if steps >= nextCheck {
			if time.Now().After(r.deadline) {
				r.err = errRedactionTimeout
				return ""
			}
			nextCheck = steps + 4096
		}
		node, end, label := int32(0), 0, ""
		for j := i; j < len(text); j++ {
			steps++
			node = r.child(node, lower(text[j]))
			if node < 0 {
				break
			}
			if l := r.nodes[node].label; l != "" {
				end, label = j+1, l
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
