// Package execute delivers validated HTTP scenarios sequentially.
package execute

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/orivstelq/faultline/internal/scenario"
)

const maxResponseHeaderBytes = 64 * 1024

var errDialDestination = errors.New("dial destination rejected")

type Outcome string

const (
	Completed  Outcome = "completed"
	Failed     Outcome = "failed"
	Canceled   Outcome = "canceled"
	Incomplete Outcome = "incomplete"
)

type Result struct {
	Outcome    Outcome
	Reason     string
	Planned    int
	Deliveries []Delivery
}

type Delivery struct {
	Sequence int
	Elapsed  time.Duration
	Duration time.Duration
	Status   int
	Error    string
}

// Run stops on the first delivery error or cancellation. A delivery entry
// records an attempt even when the transport cannot confirm a response.
func Run(parent context.Context, s scenario.Scenario) (Result, error) {
	if err := s.Validate(); err != nil {
		return Result{}, err
	}
	if s.Execution.Concurrency != 1 {
		return Result{}, errors.New("HTTP execution only supports concurrency 1")
	}
	if len(s.StateAssertions) != 0 {
		return Result{}, errors.New("HTTP execution requires an empty state_assertions list")
	}
	origin, err := url.Parse(string(s.Target))
	if err != nil {
		return Result{}, errors.New("could not construct request origin")
	}
	path, err := url.ParseRequestURI(string(s.Request.Path))
	if err != nil || path.RequestURI() != string(s.Request.Path) {
		return Result{}, errors.New("execution requires a request path that can be sent verbatim")
	}
	origin.Path, origin.RawPath = path.Path, path.RawPath
	origin.RawQuery, origin.ForceQuery = path.RawQuery, path.ForceQuery
	target := origin.String()

	headers := make(http.Header, len(s.Request.Headers)+1)
	headers.Set("User-Agent", "") // Suppress the default when the scenario omits it.
	for name, value := range s.Request.Headers {
		headers.Set(name, string(value))
	}
	body := ""
	if s.Request.Body != nil {
		body = string(*s.Request.Body)
	}

	e := s.Execution
	ctx, cancel := context.WithTimeout(parent, time.Duration(e.Limits.OverallTimeout))
	defer cancel()
	start := time.Now()
	transport := newTransport()
	defer transport.CloseIdleConnections()

	result := Result{Planned: int(e.RequestCount), Deliveries: make([]Delivery, 0, int(e.RequestCount))}
	delay := time.Duration(e.InitialDelay)
	for sequence := 1; sequence <= result.Planned; sequence++ {
		if !wait(ctx, delay) {
			result.Outcome, result.Reason = stopped(parent)
			return result, nil
		}
		begin := time.Now()
		requestCtx, requestCancel := context.WithTimeout(ctx, time.Duration(e.Limits.RequestTimeout))
		entry := Delivery{Sequence: sequence, Elapsed: begin.Sub(start)}
		entry.Status, entry.Error = deliver(requestCtx, transport, string(s.Request.Method), target,
			headers, body, int64(e.Limits.MaxResponseBytes))
		if entry.Error == "" && requestCtx.Err() != nil {
			entry.Error = classify(requestCtx, requestCtx.Err())
		}
		requestCancel()
		entry.Duration = time.Since(begin)
		result.Deliveries = append(result.Deliveries, entry)
		if ctx.Err() != nil {
			result.Outcome, result.Reason = stopped(parent)
			if entry.Error != "" {
				result.Deliveries[len(result.Deliveries)-1].Error = result.Reason
			}
			return result, nil
		}
		if entry.Error != "" {
			result.Outcome, result.Reason = Failed, entry.Error
			return result, nil
		}
		delay = time.Duration(e.BetweenRequests)
	}
	result.Outcome = Completed
	return result, nil
}

func wait(ctx context.Context, delay time.Duration) bool {
	if delay > 0 {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
		}
	}
	return ctx.Err() == nil
}

func stopped(parent context.Context) (Outcome, string) {
	if parent.Err() != nil {
		return Canceled, "canceled"
	}
	return Incomplete, "overall_timeout"
}

func newTransport() *http.Transport {
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	return &http.Transport{
		DialContext:            dialLoopback,
		DisableKeepAlives:      true,
		DisableCompression:     true,
		MaxResponseHeaderBytes: maxResponseHeaderBytes,
		Protocols:              protocols,
	}
}

func dialLoopback(ctx context.Context, network, address string) (net.Conn, error) {
	destination, err := netip.ParseAddrPort(address)
	if err != nil || network != "tcp" || destination.Port() == 0 || !scenario.IsLoopbackIP(destination.Addr()) {
		return nil, errDialDestination
	}
	var dialer net.Dialer
	return dialer.DialContext(ctx, "tcp", destination.String())
}

func deliver(ctx context.Context, transport *http.Transport, method, target string, headers http.Header, body string, limit int64) (int, string) {
	request, err := http.NewRequestWithContext(ctx, method, target, strings.NewReader(body))
	if err != nil {
		return 0, "invalid_request"
	}
	request.Header = headers.Clone()
	request.GetBody = nil
	// RoundTrip sends one HTTP transaction and never follows redirects.
	response, err := transport.RoundTrip(request)
	if err != nil {
		return 0, classify(ctx, err)
	}
	defer response.Body.Close()

	switch response.StatusCode {
	case 300, 301, 302, 303, 305, 307, 308:
		return response.StatusCode, "redirect_rejected"
	case http.StatusSwitchingProtocols:
		return response.StatusCode, "protocol_upgrade_rejected"
	}
	n, err := io.Copy(io.Discard, io.LimitReader(response.Body, limit+1))
	if n > limit {
		return response.StatusCode, "response_body_limit"
	}
	if err != nil {
		return response.StatusCode, classify(ctx, err)
	}
	return response.StatusCode, ""
}

func classify(ctx context.Context, err error) string {
	var certificate *tls.CertificateVerificationError
	switch {
	case errors.Is(ctx.Err(), context.Canceled):
		return "canceled"
	case errors.Is(ctx.Err(), context.DeadlineExceeded), errors.Is(err, context.DeadlineExceeded):
		return "request_timeout"
	case errors.Is(err, errDialDestination):
		return "destination_rejected"
	case errors.As(err, &certificate):
		return "tls_verification"
	}
	// net/http exposes the header limit failure as an untyped diagnostic.
	headerLimit := fmt.Sprintf("net/http: server response headers exceeded %d bytes; aborted", maxResponseHeaderBytes)
	for cause := err; cause != nil; cause = errors.Unwrap(cause) {
		if cause.Error() == headerLimit {
			return "response_header_limit"
		}
	}
	return "transport_error"
}
