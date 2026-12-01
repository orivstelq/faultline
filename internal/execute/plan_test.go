package execute

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orivstelq/faultline/internal/scenario"
)

func scheduledScenario(t *testing.T, target string, count, workers int, bodies []string, settings string, replacements ...string) scenario.Scenario {
	t.Helper()
	input := fmt.Sprintf(scenarioYAML, target)
	input = strings.Replace(input, "request_count: 2\n  concurrency: 1",
		fmt.Sprintf("request_count: %d\n  concurrency: %d", count, workers), 1)
	input = strings.Replace(input, "  limits:", settings+"  limits:", 1)
	if bodies != nil {
		var encoded strings.Builder
		fmt.Fprintln(&encoded, "  event_bodies:")
		for _, body := range bodies {
			fmt.Fprintf(&encoded, "    - %q\n", body)
		}
		input = strings.Replace(input, "  body: '{\"event_id\":\"private-event\"}'\n", encoded.String(), 1)
	}
	s, err := scenario.Parse(strings.NewReader(strings.NewReplacer(replacements...).Replace(input)))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestDeterministicPlan(t *testing.T) {
	bodies := []string{"first", "second", "third", "fourth", "fifth"}
	seeded := func(seed uint64) Plan {
		return makePlan(scheduledScenario(t, "http://127.0.0.1:1", len(bodies), 2, bodies,
			fmt.Sprintf("  schedule: {order: shuffle, seed: %d, max_jitter: 5ms}\n", seed)).Execution)
	}
	plan := seeded(42)
	if plan.Seed == nil || *plan.Seed != 42 || !reflect.DeepEqual(plan, seeded(42)) ||
		slices.Equal(plan.Entries, seeded(43).Entries) {
		t.Fatal("seed did not reproduce the plan or a different seed did not change it")
	}
	ids := make([]int, 0, len(bodies))
	for i, entry := range plan.Entries {
		if entry.Sequence != i+1 || entry.Batch != i/2+1 || entry.Delay < 0 || entry.Delay > 5*time.Millisecond {
			t.Fatalf("invalid plan entry %+v", entry)
		}
		ids = append(ids, entry.ID)
	}
	slices.Sort(ids)
	if !slices.Equal(ids, []int{1, 2, 3, 4, 5}) {
		t.Fatalf("expected original IDs exactly once, got %v", ids)
	}
}

func TestPlanSizeAtRequestLimit(t *testing.T) {
	e := scheduledScenario(t, "http://127.0.0.1:1", 1000, 32, nil, "").Execution
	plan := makePlan(e)
	last := plan.Entries[len(plan.Entries)-1]
	if len(plan.Entries) != 1000 || cap(plan.Entries) != 1000 || last.ID != 1000 || last.Batch != 32 {
		t.Fatalf("unexpected plan shape, length %d capacity %d last %+v", len(plan.Entries), cap(plan.Entries), last)
	}
}

func TestShuffledBodiesDeliveredInPlanOrderSequentially(t *testing.T) {
	bodies := []string{"one", "two", "three", "four", "five"}
	received := make(chan string, len(bodies))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		select {
		case received <- string(body):
		default:
			t.Error("received an extra request")
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	s := scheduledScenario(t, server.URL, len(bodies), 1, bodies, "  schedule: {order: shuffle, seed: 42}\n")
	result := run(t, context.Background(), s)
	if result.Outcome != Completed || len(received) != len(bodies) || result.PeakInFlight != 1 {
		t.Fatalf("unexpected execution %s with %d deliveries and peak %d", result.Outcome, len(received), result.PeakInFlight)
	}
	shuffled := false
	for i, entry := range result.Plan.Entries {
		shuffled = shuffled || entry.ID != i+1
		if body := <-received; body != bodies[entry.ID-1] || result.Deliveries[i].DispatchOrder != i+1 {
			t.Fatalf("incorrect body or dispatch order for planned slot %d", i+1)
		}
	}
	if !shuffled {
		t.Fatal("expected a non-identity shuffle for the test seed")
	}
}
