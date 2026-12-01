package execute

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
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
	for _, expired := range []bool{false, true} {
		name := "configured delays"
		if expired {
			name = "deadline between batches"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx := context.Background()
				result := Result{Plan: Plan{
					Entries:     []PlanEntry{{ID: 1, Sequence: 1, Batch: 1}, {ID: 2, Sequence: 2, Batch: 2}},
					Concurrency: 1, InitialDelay: 15 * time.Millisecond, BetweenBatches: 20 * time.Millisecond,
				}}
				budget := time.Second
				if expired {
					budget = 25 * time.Millisecond
				}
				runCtx, cancel := context.WithTimeout(ctx, budget)
				defer cancel()
				dispatch(ctx, runCtx, time.Now(), &result, func(context.Context, PlanEntry) (Response, string) {
					return Response{Status: http.StatusNoContent, ReadComplete: true}, ""
				})
				if expired {
					if result.Outcome != Incomplete || result.Reason != "overall_timeout" || len(result.Deliveries) != 1 ||
						result.Deliveries[0].Status != http.StatusNoContent || !result.Deliveries[0].ReadComplete || result.Deliveries[0].Error != "" {
						t.Fatalf("deadline between batches produced %+v", result)
					}
					return
				}
				requireResult(t, result, Completed, "", 2, http.StatusNoContent)
				first, second := result.Deliveries[0], result.Deliveries[1]
				if first.Elapsed != result.Plan.InitialDelay ||
					second.Elapsed-first.CompletionOffset != result.Plan.BetweenBatches {
					t.Fatalf("configured delays were not observed: %+v", result.Deliveries)
				}
			})
		})
	}
}

// pendingDeadline models a deadline whose timer has not signaled cancellation.
type pendingDeadline struct {
	context.Context
	at time.Time
}

func (d pendingDeadline) Deadline() (time.Time, bool) { return d.at, true }

func TestDispatchRejectsElapsedDeadline(t *testing.T) {
	parent := context.Background()
	now := time.Now()
	ctx := pendingDeadline{Context: parent, at: now}
	result := Result{Plan: Plan{Entries: []PlanEntry{{ID: 1, Sequence: 1, Batch: 1}}, Concurrency: 1}}
	dispatch(parent, ctx, now, &result, func(context.Context, PlanEntry) (Response, string) {
		t.Error("delivery started at or after the deadline")
		return Response{}, ""
	})
	requireResult(t, result, Incomplete, "overall_timeout", 0, 0)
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
