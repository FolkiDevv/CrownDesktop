package netcheck

import (
	"context"
	"crypto/x509"
	"errors"
	"net/http"
	"time"

	"ThroneCore/crown/checkconfig"
	"ThroneCore/crown/prober"
)

// ClockResult is what «Время на устройстве» found. Whether the offset is a problem (more than 60 s) is the model's
// call, not this package's.
type ClockResult struct {
	// Found: a time host told the time. False is «нет источника времени».
	Found bool
	// OffsetSeconds is how far the clock is ahead of the host's time, negative when it is behind; whole seconds,
	// toward zero, as the Date header has whole seconds only.
	OffsetSeconds int64
	// Source is the address that told the time.
	Source string
}

// Clock compares the clock with the Date header of the trusted time hosts of cfg, through network, in turn until one
// tells the time. HTTPS is asked first; when it fails on the certificate, the same host is asked over plain HTTP: a
// clock off by far breaks TLS itself, and plain HTTP still tells the time. Any other failure goes on to the next host.
// Without a network (nil) there is no time source.
func Clock(ctx context.Context, network prober.Network, cfg checkconfig.Config) ClockResult {
	return clock(ctx, network, cfg, defaults)
}

func clock(ctx context.Context, network prober.Network, cfg checkconfig.Config, s settings) ClockResult {
	if network == nil {
		return ClockResult{}
	}
	client := prober.NewClient(network, cfg, s.rootCAs)
	defer client.Close()
	for _, host := range cfg.TimeHosts {
		secure, plain := s.timeURLs(host)
		result, err := askTime(ctx, client, secure)
		if err != nil && isCertificateError(err) && ctx.Err() == nil {
			result, err = askTime(ctx, client, plain)
		}
		if err == nil {
			return result
		}
		if ctx.Err() != nil {
			break
		}
	}
	return ClockResult{}
}

var errNoDate = errors.New("no Date header")

// askTime sends a HEAD request to address and reads the time from its Date header. The clock is read halfway through
// the request.
func askTime(ctx context.Context, client *prober.Client, address string) (ClockResult, error) {
	ctx, cancel := context.WithTimeout(ctx, prober.Deadline)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodHead, address, nil)
	if err != nil {
		return ClockResult{}, err
	}
	sent := time.Now()
	response, err := client.Do(request)
	if err != nil {
		return ClockResult{}, err
	}
	received := time.Now()
	response.Body.Close()
	date, err := http.ParseTime(response.Header.Get("Date"))
	if err != nil {
		return ClockResult{}, errNoDate
	}
	middle := sent.Add(received.Sub(sent) / 2)
	offset := middle.Sub(date)
	return ClockResult{Found: true, OffsetSeconds: int64(offset / time.Second), Source: address}, nil
}

// isCertificateError reports a TLS failure that a clock far off makes: a certificate expired or not yet valid by the
// clock, or a chain to no root the clock accepts. A certificate for another name is not one: another server answered,
// and its plain HTTP would tell nothing trustworthy.
func isCertificateError(err error) bool {
	var invalid x509.CertificateInvalidError
	var unknown x509.UnknownAuthorityError
	return (errors.As(err, &invalid) && invalid.Reason == x509.Expired) || errors.As(err, &unknown)
}
