package execute

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/orivstelq/faultline/internal/demo"
)

func receive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(4 * time.Second):
		t.Fatal("timed out waiting for a test synchronization point")
		var zero T
		return zero
	}
}

func TestConcurrentBatchBarrier(t *testing.T) {
	entries := []PlanEntry{{ID: 1}, {ID: 2}, {ID: 3}}
	started := make(chan time.Time, len(entries))
	release := make(chan struct{})
	done := make(chan struct{})
	defer func() {
		close(release)
		receive(t, done)
	}()
	go func() {
		defer close(done)
		runBatch(entries, func(_ PlanEntry, barrier time.Time) {
			started <- barrier
			<-release
		})
	}()
	first := receive(t, started)
	if first.IsZero() {
		t.Fatal("batch has no barrier time")
	}
	for range len(entries) - 1 {
		if other := receive(t, started); other != first {
			t.Fatal("workers did not receive the same barrier time")
		}
	}
}

func TestConcurrentBatchesRespectWorkerLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const width, count = 32, 65
		arrivals := make(chan int, count)
		release := []chan struct{}{make(chan struct{}), make(chan struct{}), make(chan struct{})}
		ctx, cancel := context.WithCancel(context.Background())
		plan := makePlan(scheduledScenario(t, "http://127.0.0.1:1", count, width, nil, "").Execution)
		resultCh := make(chan Result, 1)
		done := make(chan struct{})
		defer func() {
			cancel()
			<-done
		}()
		go func() {
			defer close(done)
			var active atomic.Int32
			result := Result{Plan: plan}
			dispatch(ctx, ctx, time.Now(), &result, func(batchCtx context.Context, entry PlanEntry) (Response, string) {
				id := entry.ID - 1
				if active.Add(1) > width {
					t.Error("observed more active deliveries than the worker limit")
				}
				defer active.Add(-1)
				arrivals <- id
				select {
				case <-release[id/width]:
					return Response{Status: http.StatusNoContent, ReadComplete: true}, ""
				case <-batchCtx.Done():
					return Response{}, "canceled"
				}
			})
			resultCh <- result
		}()
		seen := make([]bool, count)
		for wave := range release {
			for range min(width, count-wave*width) {
				id := receive(t, arrivals)
				if id/width != wave || seen[id] {
					t.Fatalf("event %d was duplicated or dispatched outside its batch", id)
				}
				seen[id] = true
			}
			close(release[wave])
		}
		result := receive(t, resultCh)
		if result.Outcome != Completed || result.PeakInFlight != width || len(result.Deliveries) != count {
			t.Fatalf("unexpected worker-limit result: %+v", result)
		}
		if len(arrivals) != 0 {
			t.Fatal("observed additional deliveries")
		}
		dispatches, completions := make([]bool, count+1), make([]bool, count+1)
		for i, entry := range result.Deliveries {
			if entry.Sequence != i+1 || !entry.ReadComplete || entry.Status != http.StatusNoContent ||
				entry.Duration < 0 || entry.Elapsed+entry.Duration != entry.CompletionOffset ||
				entry.DispatchOrder <= 0 || entry.DispatchOrder > count || entry.CompletionOrder <= 0 || entry.CompletionOrder > count ||
				dispatches[entry.DispatchOrder] || completions[entry.CompletionOrder] {
				t.Fatalf("unexpected observation for slot %d: %+v", i+1, entry)
			}
			dispatches[entry.DispatchOrder] = true
			completions[entry.CompletionOrder] = true
		}
		var spread time.Duration
		for batch := range slices.Chunk(result.Deliveries, width) {
			first, last := batch[0].Elapsed, batch[0].Elapsed
			for _, delivery := range batch[1:] {
				first, last = min(first, delivery.Elapsed), max(last, delivery.Elapsed)
			}
			spread = max(spread, last-first)
		}
		if result.MaxBatchDispatchSpread != spread {
			t.Fatalf("dispatch spread %s, want %s", result.MaxBatchDispatchSpread, spread)
		}
	})
}

func TestConcurrentPartialFailureStopsQueuedWork(t *testing.T) {
	blockedStarted, blockedCanceled := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch string(body) {
		case "done-1", "done-2", "done-3":
			w.WriteHeader(http.StatusNoContent)
		case "in-flight":
			close(blockedStarted)
			<-r.Context().Done()
			close(blockedCanceled)
		case "oversized":
			select {
			case <-blockedStarted:
				fmt.Fprint(w, strings.Repeat("private-body", 100))
			case <-r.Context().Done():
			}
		default:
			t.Error("queued or later-batch request was sent")
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer server.Close()
	// Keep the delayed slot behind the request budget while the handler gate
	// orders the in-flight request and the oversized response.
	s := scheduledScenario(t, server.URL, 7, 3, []string{
		"done-1", "done-2", "done-3", "oversized", "in-flight", "delayed", "next-batch",
	}, "  schedule: {delays: [0s, 0s, 0s, 0s, 0s, 15s, 0s]}\n")
	result := run(t, context.Background(), s)
	receive(t, blockedCanceled)
	if result.Outcome != Failed || result.Reason != "response_body_limit" || len(result.Deliveries) != 5 {
		t.Fatalf("unexpected partial failure %+v", result)
	}
	if !slices.EqualFunc(result.Deliveries[:3], []int{1, 2, 3}, func(entry Delivery, seq int) bool {
		return entry.Sequence == seq && entry.ReadComplete
	}) || result.Deliveries[3].Status != http.StatusOK || result.Deliveries[3].ReadComplete ||
		result.Deliveries[3].Error != "response_body_limit" || result.Deliveries[4].Error != "canceled" {
		t.Fatalf("unexpected attempt evidence %+v", result.Deliveries)
	}
}

// signaledDeadline lets the fixture expire the parent only after both
// HTTP requests arrive. The real timers are covered in TestDeadlines.
type signaledDeadline struct {
	context.Context
	expired <-chan struct{}
}

func (d signaledDeadline) Done() <-chan struct{} { return d.expired }

func (d signaledDeadline) Err() error {
	select {
	case <-d.expired:
		return context.DeadlineExceeded
	default:
		return nil
	}
}

func TestConcurrentCancellationAndDeadline(t *testing.T) {
	tests := []struct {
		name, reason string
		outcome      Outcome
	}{
		{"cancel", "canceled", Canceled},
		{"overall deadline", "overall_timeout", Incomplete},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			arrivals := make(chan string, 4)
			server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Errorf("reading request body: %v", err)
				}
				arrivals <- string(body)
				<-r.Context().Done()
			}))
			defer server.Close()

			var parent context.Context
			var stop func()
			if tt.outcome == Canceled {
				parent, stop = context.WithCancel(context.Background())
			} else {
				expired := make(chan struct{})
				parent = signaledDeadline{Context: context.Background(), expired: expired}
				stop = sync.OnceFunc(func() { close(expired) })
			}
			// The queued slot stays outside the arrival watchdog. The
			// arrivals select the phase rather than a real-time initial delay.
			s := scheduledScenario(t, server.URL, 4, 3, []string{"first", "second", "delayed", "next-batch"},
				"  schedule: {delays: [0s, 0s, 15s, 0s]}\n")
			resultCh := make(chan Result, 1)
			done := make(chan struct{})
			defer func() {
				stop()
				<-done
			}()
			go func() {
				defer close(done)
				result, err := Run(parent, s)
				if err != nil {
					t.Error(err)
				}
				resultCh <- result
			}()

			watchdog := time.NewTimer(4 * time.Second)
			defer watchdog.Stop()
			seen := make(map[string]bool, 2)
			for range 2 {
				select {
				case body := <-arrivals:
					if (body != "first" && body != "second") || seen[body] {
						t.Fatalf("duplicate or queued delivery reached the server: %q", body)
					}
					seen[body] = true
				case result := <-resultCh:
					t.Fatalf("execution ended before both requests arrived: %+v", result)
				case <-watchdog.C:
					t.Fatalf("only %d of two requests reached the server", len(seen))
				}
			}
			stop()
			result := receive(t, resultCh)
			if result.Outcome != tt.outcome || result.Reason != tt.reason || len(result.Deliveries) != 2 ||
				result.PeakInFlight != 2 || result.Deliveries[0].Error != tt.reason || result.Deliveries[1].Error != tt.reason {
				t.Fatalf("unexpected result %+v", result)
			}
			if len(arrivals) != 0 {
				t.Fatal("queued or later-batch request reached the server")
			}
		})
	}
}

func TestConcurrentVerificationConditions(t *testing.T) {
	tests := []struct {
		name, settings, reason string
		synchronize            bool
		verdict                Verdict
	}{
		{"overlap absent", "  require_overlap: true\n  schedule: {delays: [0s, 350ms]}\n",
			"overlap_not_observed", false, Inconclusive},
		{"window exceeded", "  dispatch_window: 1ms\n  schedule: {delays: [0s, 150ms]}\n",
			"dispatch_window_exceeded", true, Inconclusive},
		{"both conditions met", "  require_overlap: true\n  dispatch_window: 30s\n", "", true, Pass},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gate := make(chan struct{})
			var posts, gets atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet {
					gets.Add(1)
					fmt.Fprint(w, `{"orders":1}`)
					return
				}
				_, _ = io.Copy(io.Discard, r.Body)
				n := posts.Add(1)
				if tt.synchronize {
					if n == 2 {
						close(gate)
					}
					select {
					case <-gate:
					case <-r.Context().Done():
					}
				}
				w.WriteHeader(http.StatusNoContent)
			}))
			defer server.Close()
			s := verificationScenario(t, server.URL, "  - {path: /orders, equals: 1}\n",
				"  concurrency: 1\n", "  concurrency: 2\n"+tt.settings)
			result := run(t, context.Background(), s)
			expectedGETs := int32(0)
			if tt.verdict == Pass {
				expectedGETs = 1
			}
			if result.Outcome != Completed || result.Verification.Verdict != tt.verdict || result.Verification.Reason != tt.reason ||
				gets.Load() != expectedGETs || posts.Load() != 2 {
				t.Fatalf("unexpected result %+v with %d verification requests", result, gets.Load())
			}
		})
	}
}

func TestConcurrentLogicalDemo(t *testing.T) {
	tests := []struct {
		mode    demo.Mode
		workers int
		want    Verdict
	}{
		{demo.RaceBuggy, 1, Pass}, {demo.RaceFixed, 1, Pass},
		{demo.RaceBuggy, 2, Fail}, {demo.RaceFixed, 2, Pass},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%s-%d", tt.mode, tt.workers), func(t *testing.T) {
			server := httptest.NewServer(demo.NewHandler(tt.mode))
			defer server.Close()
			bodyHeader, condition := "", ""
			if tt.workers > 1 {
				bodyHeader = "    X-Faultline-Demo-Barrier: '2'\n"
				condition = "  require_overlap: true\n"
			}
			s := verificationScenario(t, server.URL, "  - {path: /orders, equals: 1}\n  - {path: /events_received, equals: 2}\n",
				"  concurrency: 1\n", fmt.Sprintf("  concurrency: %d\n%s", tt.workers, condition),
				"  body:", bodyHeader+"  body:",
				"/private%2Dstate?private-query=private-value", "/state",
				"/order-events?private-query=private-value", "/order-events")
			result := run(t, context.Background(), s)
			if result.Outcome != Completed || result.Verification.Verdict != tt.want || result.PeakInFlight != tt.workers {
				t.Fatalf("unexpected result %+v", result)
			}
		})
	}
}
