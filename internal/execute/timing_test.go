package execute

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestDeadlines(t *testing.T) {
	tests := []struct {
		name, settings string
		outcome        Outcome
		reason         string
	}{
		{"request", "limits: {request_timeout: 100ms, overall_timeout: 2s, max_response_bytes: 64}",
			Failed, "request_timeout"},
		{"overall", "initial_delay: 120ms\n  limits: {request_timeout: 240ms, overall_timeout: 240ms, max_response_bytes: 64}",
			Incomplete, "overall_timeout"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				w.Header().Set("Content-Length", "1")
				w.(http.Flusher).Flush()
				<-r.Context().Done()
			}))
			defer server.Close()
			s := parse(t, server.URL, "limits: {request_timeout: 1s, overall_timeout: 2s, max_response_bytes: 64}", tt.settings)
			result := run(t, context.Background(), s)
			requireResult(t, result, tt.outcome, tt.reason, 1, http.StatusOK)
		})
	}
}

func TestExecutionDelays(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	s := parse(t, server.URL, "concurrency: 1", "concurrency: 1\n  initial_delay: 15ms\n  between_requests: 20ms")
	result := run(t, context.Background(), s)
	requireResult(t, result, Completed, "", 2, http.StatusNoContent)
	first, second := result.Deliveries[0], result.Deliveries[1]
	if first.Elapsed < 15*time.Millisecond || second.Elapsed-first.Elapsed-first.Duration < 20*time.Millisecond {
		t.Fatalf("configured delays were not observed: %+v", result.Deliveries)
	}

	s = parse(t, server.URL, "concurrency: 1", "concurrency: 1\n  initial_delay: 120ms\n  between_requests: 150ms",
		"request_timeout: 1s, overall_timeout: 2s", "request_timeout: 150ms, overall_timeout: 200ms")
	result = run(t, context.Background(), s)
	if result.Outcome != Incomplete || result.Reason != "overall_timeout" || len(result.Deliveries) != 1 ||
		result.Deliveries[0].Status != http.StatusNoContent || result.Deliveries[0].Error != "" {
		t.Fatalf("overall deadline during the delay produced %+v", result)
	}
}

func TestCancellation(t *testing.T) {
	tests := []struct {
		name, delays string
		attempts     int
	}{
		{"initial delay", "  initial_delay: 1s\n", 0},
		{"in flight", "", 1},
		{"between requests", "  between_requests: 1s\n", 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch tt.name {
				case "in flight":
					_, _ = io.Copy(io.Discard, r.Body)
					cancel()
					<-r.Context().Done()
				case "between requests":
					w.WriteHeader(http.StatusNoContent)
				default:
					t.Error("an initial-delay cancellation reached the server")
				}
			}))
			defer server.Close()
			s := parse(t, server.URL, "  limits:", tt.delays+"  limits:")
			switch tt.name {
			case "initial delay":
				timer := time.AfterFunc(25*time.Millisecond, cancel)
				defer timer.Stop()
			case "between requests":
				// Cancel after the first response has had time to complete.
				timer := time.AfterFunc(200*time.Millisecond, cancel)
				defer timer.Stop()
			}
			result := run(t, ctx, s)
			switch tt.name {
			case "between requests":
				if result.Outcome != Canceled || result.Reason != "canceled" || len(result.Deliveries) != 1 ||
					result.Deliveries[0].Status != http.StatusNoContent || result.Deliveries[0].Error != "" {
					t.Fatalf("between-request cancellation produced %+v", result)
				}
			default:
				requireResult(t, result, Canceled, "canceled", tt.attempts, 0)
			}
		})
	}
}
