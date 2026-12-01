package execute

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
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
	const width, count = 32, 65
	arrivals := make(chan int, count)
	release := []chan struct{}{make(chan struct{}), make(chan struct{}), make(chan struct{})}
	var active atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		payload, err := io.ReadAll(r.Body)
		id, parseErr := strconv.Atoi(string(payload))
		if err != nil || parseErr != nil || id < 0 || id >= count {
			t.Error("unexpected body at server")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if active.Add(1) > width {
			t.Error("server observed more active requests than the worker limit")
		}
		defer active.Add(-1)
		arrivals <- id
		select {
		case <-release[id/width]:
			w.WriteHeader(http.StatusNoContent)
		case <-r.Context().Done():
		}
	}))
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	bodies := make([]string, count)
	for i := range bodies {
		bodies[i] = strconv.Itoa(i)
	}
	s := scheduledScenario(t, server.URL, count, width, bodies, "")
	resultCh := make(chan Result, 1)
	go func() {
		result, err := Run(ctx, s)
		if err != nil {
			t.Error(err)
		}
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
		t.Fatalf("got %s, peak %d, %d attempts, spread %s", result.Outcome, result.PeakInFlight,
			len(result.Deliveries), result.MaxBatchDispatchSpread)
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
	s := scheduledScenario(t, server.URL, 7, 3, []string{
		"done-1", "done-2", "done-3", "oversized", "in-flight", "delayed", "next-batch",
	}, "  schedule: {delays: [0s, 0s, 0s, 0s, 0s, 1500ms, 0s]}\n")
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

func TestConcurrentCancellationAndDeadline(t *testing.T) {
	tests := []struct {
		name, settings string
		cancel         bool
		outcome        Outcome
		reason         string
	}{
		{"cancel", "  schedule: {delays: [0s, 0s, 1500ms, 0s]}\n", true, Canceled, "canceled"},
		{"overall deadline", "  initial_delay: 200ms\n  schedule: {delays: [0s, 0s, 350ms, 0s]}\n",
			false, Incomplete, "overall_timeout"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			arrivals := make(chan struct{}, 4)
			server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				if string(body) != "first" && string(body) != "second" {
					t.Error("queued work was dispatched")
				}
				arrivals <- struct{}{}
				<-r.Context().Done()
			}))
			defer server.Close()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var limits []string
			if !tt.cancel {
				limits = []string{"request_timeout: 1s, overall_timeout: 2s", "request_timeout: 500ms, overall_timeout: 500ms"}
			}
			s := scheduledScenario(t, server.URL, 4, 3, []string{"first", "second", "delayed", "next-batch"}, tt.settings, limits...)
			resultCh := make(chan Result, 1)
			go func() {
				result, err := Run(ctx, s)
				if err != nil {
					t.Error(err)
				}
				resultCh <- result
			}()
			receive(t, arrivals)
			receive(t, arrivals)
			if tt.cancel {
				cancel()
			}
			result := receive(t, resultCh)
			if result.Outcome != tt.outcome || result.Reason != tt.reason || len(result.Deliveries) != 2 ||
				result.PeakInFlight != 2 || result.Deliveries[0].Error != tt.reason || result.Deliveries[1].Error != tt.reason {
				t.Fatalf("unexpected result %+v", result)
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
		{"both conditions met", "  require_overlap: true\n  dispatch_window: 2s\n", "", true, Pass},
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
