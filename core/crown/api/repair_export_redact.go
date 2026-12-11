package api

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"ThroneCore/crown/repair/report"
)

// newReportRedactor is the cleaning of the «Починка» archive with the request's servers, subscriptions and secrets.
//
// TODO(#86): a stand-in until the report redactor (core/crown/redact) lands; then this becomes redact.New(servers,
// subscriptions, secrets, nil, nil). It hides only the given values, without the redactor's patterns (URLs, IPs…):
// each one, in any case and with JSON's escaped "\/", becomes <server-N>, <subscription-N> (its host
// <subscription-N-host>) or <redacted>.
func newReportRedactor(servers, subscriptions, secrets []string) report.Redactor {
	labels := map[string]string{}
	add := func(value, label string) {
		value = strings.TrimSpace(value)
		// A value this short would eat the text around it.
		if len(value) < 3 {
			return
		}
		for _, form := range []string{value, strings.ReplaceAll(value, "/", `\/`)} {
			if _, taken := labels[strings.ToLower(form)]; !taken {
				labels[strings.ToLower(form)] = label
			}
		}
	}
	for i, subscription := range subscriptions {
		add(subscription, fmt.Sprintf("<subscription-%d>", i+1))
		if u, err := url.Parse(strings.TrimSpace(subscription)); err == nil && u.Hostname() != "" {
			add(u.Hostname(), fmt.Sprintf("<subscription-%d-host>", i+1))
		}
	}
	for i, server := range servers {
		add(server, fmt.Sprintf("<server-%d>", i+1))
	}
	for _, secret := range secrets {
		add(secret, "<redacted>")
	}
	if len(labels) == 0 {
		return literalRedactor{}
	}
	values := make([]string, 0, len(labels))
	for value := range labels {
		values = append(values, value)
	}
	// The longest first: a subscription URL before its host, a host before a part of it.
	slices.SortFunc(values, func(a, b string) int {
		if len(a) != len(b) {
			return len(b) - len(a)
		}
		return strings.Compare(a, b)
	})
	quoted := make([]string, len(values))
	for i, value := range values {
		quoted[i] = regexp.QuoteMeta(value)
	}
	return literalRedactor{pattern: regexp.MustCompile("(?i)" + strings.Join(quoted, "|")), labels: labels}
}

type literalRedactor struct {
	pattern *regexp.Regexp
	labels  map[string]string
}

func (r literalRedactor) RedactText(text string) string {
	if r.pattern == nil {
		return text
	}
	return r.pattern.ReplaceAllStringFunc(text, func(match string) string {
		if label, ok := r.labels[strings.ToLower(match)]; ok {
			return label
		}
		// Unicode case folding matched a form ToLower does not give back: hidden all the same.
		return "<redacted>"
	})
}
