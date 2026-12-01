package execute

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/orivstelq/faultline/internal/scenario"
)

const verificationConfig = `verification:
  path: /private%2Dstate?private-query=private-value
  headers:
    Authorization: Bearer private-state-token
state_assertions:
`

func verificationScenario(t *testing.T, target, assertions string, settings ...string) scenario.Scenario {
	t.Helper()
	input := fmt.Sprintf(scenarioYAML, target) + verificationConfig + assertions
	s, err := scenario.Parse(strings.NewReader(strings.NewReplacer(settings...).Replace(input)))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestVerificationOutcomes(t *testing.T) {
	tests := []struct {
		name, document, assertions, reason   string
		status, matched, mismatched, missing int
		read                                 bool
		verdict                              Verdict
	}{
		{"typed match", `{"a/b":[null,true,9007199254740993,"private-string"]}`, `  - {path: /a~1b/0, equals: null}
  - {path: /a~1b/1, equals: true}
  - {path: /a~1b/2, equals: 9.007199254740993e15}
  - {path: /a~1b/3, equals: private-string}
`, "", 200, 4, 0, 0, true, Pass},
		{"null root", "null", "  - {path: '', equals: null}\n", "", 200, 1, 0, 0, true, Pass},
		{"null is a distinct type", `{"x":null}`, "  - {path: /x, equals: 'null'}\n", "", 200, 0, 1, 0, true, Fail},
		{"mismatch with valid evidence", `{"orders":2}`, "  - {path: /orders, equals: 1}\n", "", 200, 0, 1, 0, true, Fail},
		{"absent null", `{}`, "  - {path: /x, equals: null}\n", "missing_evidence", 200, 0, 0, 1, true, Inconclusive},
		{"missing outweighs mismatch", `{"x":true}`, "  - {path: /x, equals: false}\n  - {path: /y, equals: null}\n", "missing_evidence", 200, 0, 1, 1, true, Inconclusive},
		{"malformed JSON", `{"x":`, "  - {path: /x, equals: true}\n", "invalid_json", 200, 0, 0, 0, true, Inconclusive},
		{"duplicate keys", `{"x":true,"\u0078":true}`, "  - {path: /x, equals: true}\n", "invalid_json", 200, 0, 0, 0, true, Inconclusive},
		{"oversized body", strings.Repeat("x", 65), "  - {path: /x, equals: true}\n", "response_body_limit", 200, 0, 0, 0, false, Inconclusive},
		{"HTTP failure is unavailable evidence", `{"x":true}`, "  - {path: /x, equals: true}\n", "verification_http_status", 500, 0, 0, 0, true, Inconclusive},
		{"redirect rejected", "", "  - {path: /x, equals: true}\n", "redirect_rejected", 307, 0, 0, 0, false, Inconclusive},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var posted, gets atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.Method {
				case http.MethodPost:
					posted.Add(1)
					w.WriteHeader(http.StatusNoContent)
				case http.MethodGet:
					gets.Add(1)
					if posted.Load() != 2 || r.RequestURI != "/private%2Dstate?private-query=private-value" ||
						r.Header.Get("Authorization") != "Bearer private-state-token" || r.Header.Get("Idempotency-Key") != "" || r.ContentLength != 0 {
						t.Error("verification did not use the configured GET after both deliveries")
					}
					if tt.status == 307 {
						w.Header().Set("Location", "/private-redirect")
					}
					w.WriteHeader(tt.status)
					fmt.Fprint(w, tt.document)
				default:
					t.Errorf("unexpected method %s", r.Method)
				}
			}))
			defer server.Close()
			s := verificationScenario(t, server.URL+"/", tt.assertions)
			result := run(t, context.Background(), s)
			want := VerificationResult{
				Verdict: tt.verdict, Reason: tt.reason, Response: Response{Status: tt.status, ReadComplete: tt.read},
			}
			if result.Outcome != Completed || result.Verification.Verdict != want.Verdict || result.Verification.Reason != want.Reason || result.Verification.Response != want.Response ||
				result.Verification.Counts() != (AssertionCounts{tt.matched, tt.mismatched, tt.missing, len(s.StateAssertions) - tt.matched - tt.mismatched - tt.missing}) || gets.Load() != 1 {
				t.Fatalf("got execution %s, verification %+v and %d GETs, want %+v and 1 GET", result.Outcome, result.Verification, gets.Load(), want)
			}
		})
	}
}

func TestVerificationSkippedAfterDeliveryError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			t.Error("verification ran after incomplete delivery")
		}
		fmt.Fprint(w, strings.Repeat("x", 65))
	}))
	defer server.Close()
	result := run(t, context.Background(), verificationScenario(t, server.URL, "  - {path: /x, equals: true}\n"))
	requireResult(t, result, Failed, "response_body_limit", 1, http.StatusOK)
	if result.Deliveries[0].ReadComplete || result.Verification.Verdict != Inconclusive || result.Verification.Reason != "delivery_incomplete" || result.Verification.Counts().NotEvaluated != 1 {
		t.Fatalf("unexpected incomplete delivery result %+v", result)
	}
}

func TestConnectionRefused(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	result := run(t, context.Background(), parse(t, "http://"+address))
	requireResult(t, result, Failed, "connection_refused", 1, 0)
}

func TestVerificationDeadlinesAndCancellation(t *testing.T) {
	tests := []struct {
		name, reason string
		settings     []string
		cancel       bool
	}{
		{"request timeout", "request_timeout", []string{"request_timeout: 1s", "request_timeout: 180ms"}, false},
		{"remaining overall budget", "overall_timeout", []string{
			"concurrency: 1", "concurrency: 1\n  initial_delay: 150ms",
			"request_timeout: 1s, overall_timeout: 2s", "request_timeout: 350ms, overall_timeout: 350ms",
		}, false},
		{"canceled during GET", "canceled", nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var gets atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost {
					w.WriteHeader(http.StatusNoContent)
					return
				}
				gets.Add(1)
				w.Header().Set("Content-Length", "10")
				w.WriteHeader(http.StatusOK)
				w.(http.Flusher).Flush()
				if tt.cancel {
					cancel()
				}
				<-r.Context().Done()
			}))
			defer server.Close()
			s := verificationScenario(t, server.URL, "  - {path: /x, equals: true}\n", tt.settings...)
			result := run(t, ctx, s)
			verification := result.Verification
			if result.Outcome != Completed || verification.Verdict != Inconclusive ||
				verification.Reason != tt.reason || verification.ReadComplete || gets.Load() != 1 {
				t.Fatalf("unexpected result %+v or GET count %d", result, gets.Load())
			}
			if !tt.cancel && verification.Status != http.StatusOK {
				t.Fatalf("expected headers before the timed-out read, got %+v", verification)
			}
		})
	}
}

func TestUnrecognizedHTTPStatusCannotPassVerification(t *testing.T) {
	var verificationCalled atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			verificationCalled.Store(true)
			_, _ = w.Write([]byte(`{"ok":true}`))
			return
		}
		w.WriteHeader(999)
	}))
	defer server.Close()
	s := verificationScenario(t, server.URL, "  - {path: /ok, equals: true}\n")
	result := run(t, context.Background(), s)
	requireResult(t, result, Failed, "transport_error", 1, 999)
	if result.Verification.Verdict != Inconclusive || verificationCalled.Load() {
		t.Fatal("invalid delivery status reached state verification")
	}
}
