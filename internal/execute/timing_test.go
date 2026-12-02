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
		name, limits string
		outcome      Outcome
		reason       string
	}{
		{"request", "request_timeout: 100ms, overall_timeout: 30s",
			Failed, "request_timeout"},
		{"overall", "request_timeout: 240ms, overall_timeout: 240ms",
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
			s := parse(t, server.URL, fixtureLimits, tt.limits)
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
	for _, phase := range []string{"initial delay", "between requests"} {
		t.Run(phase, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				plan := Plan{
					Entries:     []PlanEntry{{ID: 1, Sequence: 1, Batch: 1}, {ID: 2, Sequence: 2, Batch: 2}},
					Concurrency: 1,
				}
				attempts := 0
				if phase == "initial delay" {
					plan.InitialDelay = time.Second
				} else {
					plan.BetweenBatches = time.Second
					attempts = 1
				}
				var started int
				var done bool
				result := Result{Plan: plan}
				go func() {
					dispatch(ctx, ctx, time.Now(), &result, func(context.Context, PlanEntry) (Response, string) {
						started++
						return Response{Status: http.StatusNoContent, ReadComplete: true}, ""
					})
					done = true
				}()
				synctest.Wait()
				if done || started != attempts {
					t.Fatalf("expected dispatcher waiting in %s after %d attempts, got attempts=%d done=%t",
						phase, attempts, started, done)
				}
				cancel()
				synctest.Wait()
				if !done || result.Outcome != Canceled || result.Reason != "canceled" || len(result.Deliveries) != attempts ||
					(attempts == 1 && (result.Deliveries[0].Status != http.StatusNoContent ||
						!result.Deliveries[0].ReadComplete || result.Deliveries[0].Error != "")) {
					t.Fatalf("unexpected cancellation result: %+v", result)
				}
			})
		})
	}

	t.Run("in flight", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			cancel()
			<-r.Context().Done()
		}))
		defer server.Close()
		result := run(t, ctx, parse(t, server.URL))
		requireResult(t, result, Canceled, "canceled", 1, 0)
	})
}
