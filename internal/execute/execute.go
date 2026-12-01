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
	"syscall"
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
	Outcome      Outcome
	Reason       string
	Planned      int
	Deliveries   []Delivery
	Verification VerificationResult
}

type Delivery struct {
	Sequence int
	Elapsed  time.Duration
	Duration time.Duration
	Response
	Error string
}

type Response struct {
	Status       int
	ReadComplete bool
}

// Run stops on the first delivery error or cancellation. A delivery entry
// records an attempt even when the transport cannot confirm a response.
func Run(parent context.Context, s scenario.Scenario) (Result, error) {
	if err := s.Validate(); err != nil {
		return Result{}, err
	}
	origin, _ := url.Parse(string(s.Target)) // Validated above.
	target := sameOriginURL(*origin, string(s.Request.Path))
	headers := configuredHeaders(s.Request.Headers)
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
	result.Verification.Verdict = NotEvaluated
	if s.Verification != nil {
		result.Verification = VerificationResult{Verdict: Inconclusive, Reason: "delivery_incomplete"}
	}
	delay := time.Duration(e.InitialDelay)
	for sequence := 1; sequence <= result.Planned; sequence++ {
		if !wait(ctx, delay) {
			result.Outcome, result.Reason = stopped(parent)
			return result, nil
		}
		begin := time.Now()
		requestCtx, requestCancel := context.WithTimeout(ctx, time.Duration(e.Limits.RequestTimeout))
		entry := Delivery{Sequence: sequence, Elapsed: begin.Sub(start)}
		entry.Response, entry.Error = exchange(requestCtx, transport, string(s.Request.Method), target,
			headers, body, int64(e.Limits.MaxResponseBytes), io.Discard)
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
	if s.Verification != nil {
		result.Verification = verify(parent, ctx, transport, *origin, s)
	}
	return result, nil
}

func sameOriginURL(origin url.URL, rawPath string) string {
	path, _ := url.ParseRequestURI(rawPath) // Validated before execution.
	origin.Path, origin.RawPath = path.Path, path.RawPath
	origin.RawQuery, origin.ForceQuery = path.RawQuery, path.ForceQuery
	return origin.String()
}

func configuredHeaders(config scenario.Headers) http.Header {
	headers := make(http.Header, len(config)+1)
	headers.Set("User-Agent", "") // Suppress the default when the scenario omits it.
	for name, value := range config {
		headers.Set(name, string(value))
	}
	return headers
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
	if parent.Err() == context.Canceled {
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

func exchange(ctx context.Context, transport *http.Transport, method, target string, headers http.Header, body string, limit int64, sink io.Writer) (Response, string) {
	request, err := http.NewRequestWithContext(ctx, method, target, strings.NewReader(body))
	if err != nil {
		return Response{}, "invalid_request"
	}
	request.Header = headers.Clone()
	request.GetBody = nil
	// RoundTrip sends one HTTP transaction and never follows redirects.
	response, err := transport.RoundTrip(request)
	if err != nil {
		return Response{}, classify(ctx, err)
	}
	defer response.Body.Close()

	state := Response{Status: response.StatusCode}
	switch response.StatusCode {
	case 300, 301, 302, 303, 305, 307, 308:
		return state, "redirect_rejected"
	case http.StatusSwitchingProtocols:
		return state, "protocol_upgrade_rejected"
	}
	n, err := io.Copy(sink, io.LimitReader(response.Body, limit+1))
	if n > limit {
		return state, "response_body_limit"
	}
	if err != nil {
		return state, classify(ctx, err)
	}
	state.ReadComplete = true
	return state, ""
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
	case errors.Is(err, syscall.ECONNREFUSED):
		return "connection_refused"
	case errors.Is(err, syscall.ECONNRESET):
		return "connection_reset"
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, syscall.EPIPE):
		return "connection_closed"
	case errors.Is(err, syscall.ENETUNREACH), errors.Is(err, syscall.EHOSTUNREACH):
		return "connection_unreachable"
	}
	// net/http exposes the header limit failure as an untyped diagnostic.
	headerLimit := fmt.Sprintf("net/http: server response headers exceeded %d bytes; aborted", maxResponseHeaderBytes)
	for cause := err; cause != nil; cause = errors.Unwrap(cause) {
		if cause.Error() == headerLimit {
			return "response_header_limit"
		}
	}
	var networkError *net.OpError
	if errors.As(err, &networkError) && networkError.Op == "dial" {
		return "connection_failed"
	}
	return "transport_error"
}
