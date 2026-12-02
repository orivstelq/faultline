package execute

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/orivstelq/faultline/internal/demo"
	"github.com/orivstelq/faultline/internal/scenario"
)

// Functional HTTP fixtures use these budgets to bound a stalled request or
// run. Tests of deadlines override them with the budget under test.
const fixtureLimits = "request_timeout: 10s, overall_timeout: 30s"

const scenarioYAML = `version: 1
target: %s
request:
  method: POST
  path: /order-events?private-query=private-value
  headers:
    Content-Type: application/json
    Authorization: Bearer private-token
    Idempotency-Key: private-key
  body: '{"event_id":"private-event"}'
execution:
  request_count: 2
  concurrency: 1
  limits: {` + fixtureLimits + `, max_response_bytes: 64}
`

func parse(t *testing.T, target string, replacements ...string) scenario.Scenario {
	t.Helper()
	input := strings.NewReplacer(replacements...).Replace(fmt.Sprintf(scenarioYAML, target))
	s, err := scenario.Parse(strings.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func run(t *testing.T, ctx context.Context, s scenario.Scenario) Result {
	t.Helper()
	result, err := Run(ctx, s)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestDuplicateDelivery(t *testing.T) {
	for _, tt := range []struct {
		mode       demo.Mode
		wantOrders int
		lastStatus int
	}{
		{demo.Buggy, 2, http.StatusCreated},
		{demo.Fixed, 1, http.StatusOK},
	} {
		t.Run(string(tt.mode), func(t *testing.T) {
			type wireRequest struct {
				Method, URI, Body string
				Headers           http.Header
			}
			recorded := make(chan wireRequest, 4)
			handler := demo.NewHandler(tt.mode)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost {
					body, err := io.ReadAll(r.Body)
					if err != nil {
						t.Error(err)
					}
					r.Body.Close()
					r.Body = io.NopCloser(strings.NewReader(string(body)))
					recorded <- wireRequest{r.Method, r.RequestURI, string(body), r.Header.Clone()}
				}
				handler.ServeHTTP(w, r)
			}))
			defer server.Close()

			s := parse(t, server.URL+"/", "/order-events?private-query=private-value",
				"/order%2Devents?private-query=private-value&repeat=1&repeat=2")
			result := run(t, context.Background(), s)
			if result.Outcome != Completed || len(result.Deliveries) != 2 || len(recorded) != 2 {
				t.Fatalf("unexpected result %+v or delivery count %d", result, len(recorded))
			}
			first, second := <-recorded, <-recorded
			if !reflect.DeepEqual(first, second) || first.Method != http.MethodPost ||
				first.URI != string(s.Request.Path) || first.Body != `{"event_id":"private-event"}` ||
				first.Headers.Get("Authorization") != "Bearer private-token" ||
				first.Headers.Get("Idempotency-Key") != "private-key" ||
				first.Headers.Get("Content-Type") != "application/json" ||
				first.Headers.Get("Accept-Encoding") != "" {
				t.Fatal("the deliveries did not preserve the configured request")
			}
			a, b := result.Deliveries[0], result.Deliveries[1]
			if a.Sequence != 1 || b.Sequence != 2 || a.Status != http.StatusCreated || b.Status != tt.lastStatus ||
				a.Duration < 0 || b.Duration < 0 || b.Elapsed < a.Elapsed+a.Duration {
				t.Fatalf("unexpected delivery metadata %+v", result.Deliveries)
			}

			response, err := server.Client().Get(server.URL + "/state")
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			var state struct {
				Orders   int `json:"orders"`
				Received int `json:"events_received"`
			}
			if err := json.NewDecoder(response.Body).Decode(&state); err != nil ||
				response.StatusCode != http.StatusOK || state.Orders != tt.wantOrders || state.Received != 2 {
				t.Fatalf("unexpected backend state %+v, HTTP %d, error %v", state, response.StatusCode, err)
			}
		})
	}
}

func TestRejectBeforeExecuting(t *testing.T) {
	tests := []struct {
		name, reason string
		mutate       func(*scenario.Scenario)
	}{
		{"external host on revalidation", "literal loopback", func(s *scenario.Scenario) { s.Target = "http://example.org" }},
		{"authority in path", "origin-relative", func(s *scenario.Scenario) { s.Request.Path = "//example.org/" }},
		{"path would be rewritten", "origin-relative", func(s *scenario.Scenario) { s.Request.Path = `/private-{path}` }},
		{"concurrency", "concurrency must be between", func(s *scenario.Scenario) { s.Execution.Concurrency = 3 }},
		{"assertions", "require verification", func(s *scenario.Scenario) {
			s.StateAssertions = []scenario.StateAssertion{{Path: "/private-key", Equals: "private-value"}}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := parse(t, "http://127.0.0.1:1")
			tt.mutate(&s)
			result, err := Run(context.Background(), s)
			if err == nil || !strings.Contains(err.Error(), tt.reason) || len(result.Deliveries) != 0 {
				t.Fatalf("expected rejection before attempt, got %+v, %v", result, err)
			}
		})
	}
}

func TestDialRejectsUnsafeDestination(t *testing.T) {
	tests := []struct{ network, address string }{
		{"tcp", "8.8.8.8:80"}, {"tcp", "localhost:80"}, {"tcp", "[::ffff:127.0.0.1]:80"},
		{"tcp", "[::1%lo0]:80"}, {"tcp", "127.1:80"}, {"tcp", "127.0.0.1:0"},
		{"tcp", "127.0.0.1:65536"}, {"unix", "127.0.0.1:80"},
	}
	for _, tt := range tests {
		t.Run(tt.network+" "+tt.address, func(t *testing.T) {
			conn, err := dialLoopback(context.Background(), tt.network, tt.address)
			if conn != nil {
				conn.Close()
			}
			if !errors.Is(err, errDialDestination) {
				t.Fatalf("expected dial policy rejection, got %v", err)
			}
		})
	}
}

func TestNoProxyOrRedirect(t *testing.T) {
	var offTarget atomic.Int32
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		offTarget.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer sink.Close()
	for _, key := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY"} {
		t.Setenv(key, sink.URL)
	}
	t.Setenv("NO_PROXY", "")
	if transport := newTransport(); transport.Proxy != nil {
		t.Fatal("transport must not consult proxy settings")
	}

	for _, location := range []string{"/different-path", sink.URL + "/private-redirect", "https://example.org/private-redirect", "http://%zz"} {
		t.Run(location, func(t *testing.T) {
			var hits atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				hits.Add(1)
				w.Header().Set("Location", location)
				w.WriteHeader(http.StatusTemporaryRedirect)
			}))
			defer server.Close()
			result := run(t, context.Background(), parse(t, server.URL))
			requireResult(t, result, Failed, "redirect_rejected", 1, http.StatusTemporaryRedirect)
			if hits.Load() != 1 || offTarget.Load() != 0 {
				t.Fatalf("redirect or proxy contacted, origin hits %d, off-target hits %d", hits.Load(), offTarget.Load())
			}
		})
	}
}

func TestResponseLimits(t *testing.T) {
	tests := []struct {
		name, reason string
		status       int
		handler      http.HandlerFunc
	}{
		{"header limit", "response_header_limit", 0, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Private-Header", "private-header-value"+strings.Repeat("x", maxResponseHeaderBytes))
		}},
		{"body limit", "response_body_limit", 200, func(w http.ResponseWriter, _ *http.Request) {
			io.WriteString(w, strings.Repeat("private-body", 6))
		}},
		{"chunked body limit", "response_body_limit", 200, func(w http.ResponseWriter, _ *http.Request) {
			w.(http.Flusher).Flush()
			io.WriteString(w, strings.Repeat("private-body", 6))
		}},
		{"exact body limit", "", 200, func(w http.ResponseWriter, _ *http.Request) {
			io.WriteString(w, strings.Repeat("x", 64))
		}},
		{"non-2xx response is an observation", "", 503, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusServiceUnavailable)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(tt.handler)
			defer server.Close()
			result := run(t, context.Background(), parse(t, server.URL, "request_count: 2", "request_count: 1"))
			outcome := Completed
			if tt.reason != "" {
				outcome = Failed
			}
			requireResult(t, result, outcome, tt.reason, 1, tt.status)
		})
	}
}

func TestTLSVerification(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("untrusted HTTPS endpoint received a request")
	}))
	defer server.Close()
	result := run(t, context.Background(), parse(t, server.URL))
	requireResult(t, result, Failed, "tls_verification", 1, 0)
}

func TestTransportDoesNotReplayUnconfirmedRequest(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !r.Close {
			t.Error("delivery did not request a fresh connection")
		}
		if hits.Add(1) == 1 {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		conn.Close()
	}))
	defer server.Close()
	s := parse(t, server.URL, "method: POST", "method: GET", "request_count: 2", "request_count: 3",
		"  body: '{\"event_id\":\"private-event\"}'\n", "")
	result := run(t, context.Background(), s)
	requireResult(t, result, Failed, "connection_closed", 2, 0)
	if hits.Load() != 2 || result.Deliveries[0].Status != http.StatusNoContent {
		t.Fatalf("unexpected attempts %d or responses %+v", hits.Load(), result.Deliveries)
	}
}

func requireResult(t *testing.T, got Result, outcome Outcome, reason string, attempts, lastStatus int) {
	t.Helper()
	if got.Outcome != outcome || got.Reason != reason || len(got.Deliveries) != attempts {
		t.Fatalf("unexpected result %+v, want %s/%s and %d attempts", got, outcome, reason, attempts)
	}
	if attempts > 0 {
		last := got.Deliveries[attempts-1]
		if last.Status != lastStatus || last.Error != reason {
			t.Fatalf("unexpected last delivery %+v, want %d/%s", last, lastStatus, reason)
		}
	}
}
