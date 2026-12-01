// Package execute plans and delivers validated HTTP scenarios.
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
	"runtime"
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
	Outcome                Outcome
	Reason                 string
	Plan                   Plan
	Deliveries             []Delivery
	PeakInFlight           int
	MaxBatchDispatchSpread time.Duration
	Verification           VerificationResult
}

type Delivery struct {
	Sequence         int
	DispatchOrder    int
	CompletionOrder  int
	Elapsed          time.Duration
	CompletionOffset time.Duration
	Duration         time.Duration
	Response
	Error       string
	StatusCheck AssertionOutcome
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
	result := Result{Plan: makePlan(e)}
	result.Verification.Assertions = make([]AssertionOutcome, len(s.StateAssertions))
	result.Verification.Verdict = NotEvaluated
	if s.Verification != nil {
		result.Verification.Verdict = Inconclusive
		result.Verification.Reason = "delivery_incomplete"
	}

	transport := newTransport()
	transport.MaxConnsPerHost = result.Plan.Concurrency
	defer transport.CloseIdleConnections()
	dispatch(parent, ctx, start, &result, func(batchCtx context.Context, entry PlanEntry) (Response, string) {
		payload := body
		if s.Request.EventBodies != nil {
			payload = string(s.Request.EventBodies[entry.ID-1])
		}
		requestCtx, requestCancel := context.WithTimeout(batchCtx, time.Duration(e.Limits.RequestTimeout))
		defer requestCancel()
		response, reason := exchange(requestCtx, transport, string(s.Request.Method), target,
			headers, payload, int64(e.Limits.MaxResponseBytes), io.Discard)
		if reason == "" && requestCtx.Err() != nil {
			reason = classify(requestCtx, requestCtx.Err())
		}
		return response, reason
	})
	if result.Outcome == Completed && s.Verification != nil {
		switch {
		case ctx.Err() != nil:
			result.Verification.Reason = verificationTimeout(parent, ctx, ctx)
		case e.RequireOverlap && result.PeakInFlight < 2:
			result.Verification.Reason = "overlap_not_observed"
		case e.DispatchWindow != nil && result.MaxBatchDispatchSpread > time.Duration(*e.DispatchWindow):
			result.Verification.Reason = "dispatch_window_exceeded"
		default:
			result.Verification = verify(parent, ctx, transport, *origin, s)
		}
	}
	for i := range result.Deliveries {
		result.Deliveries[i].StatusCheck = statusCheck(s, result.Deliveries[i].Response)
		if result.Deliveries[i].StatusCheck == Mismatch && result.Outcome == Completed && result.Verification.Reason != "canceled" {
			result.Verification.Verdict = Fail
			result.Verification.Reason = "delivery_status_mismatch"
		}
	}
	if result.Outcome == Completed && len(s.Request.ExpectedStatuses) > 0 && result.Verification.Verdict == NotEvaluated {
		result.Verification.Verdict = Pass
	}
	if result.Outcome != Completed && len(s.Request.ExpectedStatuses) > 0 && s.Verification == nil {
		result.Verification.Verdict = Inconclusive
		result.Verification.Reason = "delivery_incomplete"
	}
	return result, nil
}

func statusCheck(s scenario.Scenario, response Response) AssertionOutcome {
	if (response.Status == 0 && !response.ReadComplete) || len(s.Request.ExpectedStatuses) == 0 {
		return ""
	}
	for _, expected := range s.Request.ExpectedStatuses {
		if int(expected) == response.Status {
			return Matched
		}
	}
	return Mismatch
}

// ExitCode is the process status for an execution whose output was delivered.
func (r Result) ExitCode() int {
	switch {
	case r.Outcome == Canceled || r.Verification.Reason == "canceled":
		return 130
	case r.Outcome != Completed:
		return 1
	}
	switch r.Verification.Verdict {
	case Pass, NotEvaluated:
		return 0
	case Fail:
		return 3
	default:
		return 1
	}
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
	if reason := BlockedResponseStatus(state.Status); reason != "" {
		return state, reason
	}
	if state.Status < 200 || state.Status > 599 {
		return state, "transport_error"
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

// BlockedResponseStatus identifies statuses Faultline has never followed or read.
func BlockedResponseStatus(status int) string {
	switch status {
	case 300, 301, 302, 303, 305, 307, 308:
		return "redirect_rejected"
	case http.StatusSwitchingProtocols:
		return "protocol_upgrade_rejected"
	default:
		return ""
	}
}

// WinSock reports native error numbers even though syscall also defines POSIX
// names on Windows.
func socketErrorIs(err error, errno syscall.Errno, winsock syscall.Errno) bool {
	return errors.Is(err, errno) || (runtime.GOOS == "windows" && errors.Is(err, winsock))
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
	case socketErrorIs(err, syscall.ECONNREFUSED, 10061):
		return "connection_refused"
	case socketErrorIs(err, syscall.ECONNRESET, 10054):
		return "connection_reset"
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, syscall.EPIPE):
		return "connection_closed"
	case socketErrorIs(err, syscall.ENETUNREACH, 10051), socketErrorIs(err, syscall.EHOSTUNREACH, 10065):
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
