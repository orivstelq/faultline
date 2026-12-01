package report

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/orivstelq/faultline/internal/execute"
	"github.com/orivstelq/faultline/internal/scenario"
)

func roundTrip(t *testing.T, r Report) {
	t.Helper()
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	got, err := decode(context.Background(), data)
	if err != nil || !reflect.DeepEqual(got, r) {
		t.Fatalf("round trip: %v\n%s", err, data)
	}
}

func TestEngineReportsRoundTrip(t *testing.T) {
	tests := []struct {
		name, evidence, stop string
		verificationStatus   int
		outcome              execute.Outcome
		verdict              execute.Verdict
		reason               string
		exit                 int
	}{
		{name: "delivery only", outcome: execute.Completed, verdict: execute.NotEvaluated},
		{name: "state pass", evidence: `{"ok":true}`, outcome: execute.Completed, verdict: execute.Pass},
		{name: "state mismatch", evidence: `{"ok":false}`, outcome: execute.Completed, verdict: execute.Fail, exit: 3},
		{name: "missing evidence", evidence: `{}`, outcome: execute.Completed, verdict: execute.Inconclusive, reason: "missing_evidence", exit: 1},
		{name: "invalid evidence", evidence: `{`, outcome: execute.Completed, verdict: execute.Inconclusive, reason: "invalid_json", exit: 1},
		{name: "verification HTTP status", evidence: `{}`, verificationStatus: 503, outcome: execute.Completed, verdict: execute.Inconclusive, reason: "verification_http_status", exit: 1},
		{name: "verification transport failure", evidence: `{}`, verificationStatus: 307, outcome: execute.Completed, verdict: execute.Inconclusive, reason: "redirect_rejected", exit: 1},
		{name: "verification request timed out", evidence: `{}`, stop: "verification timeout", outcome: execute.Completed, verdict: execute.Inconclusive, reason: "request_timeout", exit: 1},
		{name: "verification canceled", evidence: `{}`, stop: "verification", outcome: execute.Completed, verdict: execute.Inconclusive, reason: "canceled", exit: 130},
		{name: "timing gate", evidence: `{}`, stop: "dispatch window", outcome: execute.Completed, verdict: execute.Inconclusive, reason: "dispatch_window_exceeded", exit: 1},
		{name: "failed delivery", stop: "body limit", outcome: execute.Failed, verdict: execute.NotEvaluated, exit: 1},
		{name: "failed delivery with assertions", evidence: `{}`, stop: "body limit", outcome: execute.Failed, verdict: execute.Inconclusive, reason: "delivery_incomplete", exit: 1},
		{name: "deadline before dispatch", stop: "deadline", outcome: execute.Incomplete, verdict: execute.NotEvaluated, exit: 1},
		{name: "deadline with assertions", evidence: `{}`, stop: "deadline", outcome: execute.Incomplete, verdict: execute.Inconclusive, reason: "delivery_incomplete", exit: 1},
		{name: "cancel before dispatch", stop: "before", outcome: execute.Canceled, verdict: execute.NotEvaluated, exit: 130},
		{name: "cancel during delivery", stop: "delivery", outcome: execute.Canceled, verdict: execute.NotEvaluated, exit: 130},
		{name: "cancel during delivery with assertions", evidence: `{}`, stop: "delivery", outcome: execute.Canceled, verdict: execute.Inconclusive, reason: "delivery_incomplete", exit: 130},
	}
	for _, tt := range tests {
		for _, status := range []struct{ name, config string }{
			{"unchecked", ""},
			{"matched", "  expected_statuses: [201, 202]\n"},
			{"mismatched", "  expected_statuses: [200]\n"},
			{"mixed", "  expected_statuses: [201]\n"},
		} {
			t.Run(tt.name+"/"+status.name, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Method == http.MethodGet {
						if tt.stop == "verification" {
							cancel()
						}
						if tt.stop == "verification timeout" {
							<-r.Context().Done()
							return
						}
						if tt.verificationStatus != 0 {
							w.WriteHeader(tt.verificationStatus)
						}
						io.WriteString(w, tt.evidence)
						return
					}
					body, _ := io.ReadAll(r.Body)
					if string(body) == "first" {
						w.WriteHeader(201)
						return
					}
					if tt.stop == "delivery" {
						cancel()
					}
					w.WriteHeader(202)
					if tt.stop == "body limit" {
						io.WriteString(w, strings.Repeat("X", 128))
					}
				}))
				defer server.Close()

				width, timing := 1, ""
				requestTimeout := "1s"
				if tt.stop == "verification timeout" {
					requestTimeout = "200ms"
				}
				if tt.stop == "dispatch window" {
					width, timing = 2, "  dispatch_window: 1ns\n  schedule: {delays: [0s, 10ms]}\n"
				}
				input := fmt.Sprintf(`version: 1
target: %s
request:
  method: POST
  path: /deliver
  event_bodies: [first, second]
%sexecution:
  request_count: 2
  concurrency: %d
%s  limits: {request_timeout: %s, overall_timeout: 2s, max_response_bytes: 64}
`, server.URL, status.config, width, timing, requestTimeout)
				if tt.evidence != "" {
					input += "verification: {path: /state}\nstate_assertions: [{path: /ok, equals: true}]\n"
				}
				s, err := scenario.Parse(strings.NewReader(input))
				if err != nil {
					t.Fatal(err)
				}
				var runCtx context.Context = ctx
				switch tt.stop {
				case "before":
					cancel()
				case "deadline":
					expired, stop := context.WithDeadline(ctx, time.Now().Add(-time.Second))
					defer stop()
					runCtx = expired
				}
				result, err := execute.Run(runCtx, s)
				if err != nil {
					t.Fatal(err)
				}
				r := New(s, result)
				verdict, reason, exit := tt.verdict, tt.reason, tt.exit
				switch {
				case status.config == "":
				case tt.outcome != execute.Completed:
					verdict, reason = execute.Inconclusive, "delivery_incomplete"
				case tt.reason == "canceled":
				case status.name != "matched":
					verdict, reason, exit = execute.Fail, "delivery_status_mismatch", 3
				case tt.verdict == execute.NotEvaluated:
					verdict = execute.Pass
				}
				if r.Outcome != tt.outcome || r.Verification.Verdict != verdict || r.Verification.Reason != reason || r.ExitCode != exit {
					t.Fatalf("got %s/%s/%s/%d, want %s/%s/%s/%d", r.Outcome, r.Verification.Verdict, r.Verification.Reason, r.ExitCode, tt.outcome, verdict, reason, exit)
				}
				if r.Outcome == execute.Completed {
					want := map[string][2]string{
						"unchecked":  {notEvaluated, notEvaluated},
						"matched":    {"matched", "matched"},
						"mismatched": {"mismatch", "mismatch"},
						"mixed":      {"matched", "mismatch"},
					}[status.name]
					if r.Deliveries[0].StatusCheck != want[0] || r.Deliveries[1].StatusCheck != want[1] {
						t.Fatalf("delivery status checks do not match %v: %+v", want, r.Deliveries)
					}
				}
				roundTrip(t, r)
			})
		}
	}
}

func TestTimingConditionsWithoutAssertionRows(t *testing.T) {
	for _, reason := range []string{"overlap_not_observed", "dispatch_window_exceeded"} {
		t.Run(reason, func(t *testing.T) {
			r, err := Load(context.Background(), "../../docs/report-example.json")
			if err != nil {
				t.Fatal(err)
			}
			if reason == "overlap_not_observed" {
				r.PeakInFlight = 1
				first := &r.Deliveries[0]
				second := &r.Deliveries[1]
				first.DispatchOrder, first.CompletionOrder = 1, 1
				first.DispatchOffset, first.CompletionOffset, first.Duration = 1, 3, 2
				second.DispatchOrder, second.CompletionOrder = 2, 2
				second.DispatchOffset, second.CompletionOffset, second.Duration = 4, 6, 2
				r.MaxBatchDispatchSpread = 3
			}
			r.Verification = Verification{Verdict: execute.Inconclusive, Reason: reason, Assertions: []Assertion{}}
			r.Counts.Assertions = execute.AssertionCounts{}
			r.ExitCode = 1
			roundTrip(t, r)
		})
	}
}

func TestRejectContradictoryReports(t *testing.T) {
	for _, tt := range []struct {
		name   string
		change func(*Report)
	}{
		{"pass without evidence", func(r *Report) { r.Verification.ReadComplete = false }},
		{"matched and unchecked delivery responses", func(r *Report) { r.Deliveries[0].StatusCheck = notEvaluated }},
		{"same delivery status matched and mismatched", func(r *Report) {
			r.Deliveries[0].Status = r.Deliveries[1].Status
			r.Deliveries[0].StatusCheck = "mismatch"
			r.Counts.StatusMismatches = 1
			r.Verification.Verdict, r.Verification.Reason, r.ExitCode = execute.Fail, "delivery_status_mismatch", 3
		}},
		{"completed redirect", func(r *Report) { r.Deliveries[0].Status = 307 }},
		{"out of order dispatch timestamps", func(r *Report) {
			r.Deliveries[0].DispatchOrder, r.Deliveries[1].DispatchOrder = r.Deliveries[1].DispatchOrder, r.Deliveries[0].DispatchOrder
		}},
		{"wrong batch dispatch spread", func(r *Report) { r.MaxBatchDispatchSpread++ }},
		{"impossible client peak", func(r *Report) { r.PeakInFlight = 1 }},
		{"completed with delivery error", func(r *Report) { r.Deliveries[0].Error = "request_timeout" }},
		{"failed without corresponding delivery error", func(r *Report) {
			r.Outcome, r.Reason, r.ExitCode = execute.Failed, "connection_refused", 1
			r.Verification = Verification{Verdict: execute.Inconclusive, Reason: "delivery_incomplete", Assertions: []Assertion{}}
			r.Counts.Assertions = execute.AssertionCounts{}
		}},
		{"canceled execution with state verification cancellation", func(r *Report) {
			r.Outcome, r.Reason, r.ExitCode = execute.Canceled, "canceled", 130
			r.Verification = Verification{Verdict: execute.Inconclusive, Reason: "canceled", Assertions: []Assertion{}}
			r.Counts.Assertions = execute.AssertionCounts{}
		}},
		{"overlap reported as both observed and unmet", func(r *Report) {
			r.Verification = Verification{Verdict: execute.Inconclusive, Reason: "overlap_not_observed", Assertions: []Assertion{}}
			r.Counts.Assertions = execute.AssertionCounts{}
			r.ExitCode = 1
		}},
		{"timing gate after fetching evidence", func(r *Report) {
			r.Verification.Verdict, r.Verification.Reason, r.ExitCode = execute.Inconclusive, "dispatch_window_exceeded", 1
		}},
		{"missing evidence without missing assertion", func(r *Report) {
			r.Verification.Verdict, r.Verification.Reason, r.ExitCode = execute.Inconclusive, "missing_evidence", 1
		}},
		{"assertion evaluated after a skipped assertion", func(r *Report) {
			r.Verification.Assertions[0].Outcome = notEvaluated
			r.Counts.Assertions.Matched--
			r.Counts.Assertions.NotEvaluated++
			r.Verification.Verdict, r.Verification.Reason, r.ExitCode = execute.Inconclusive, "canceled", 130
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r, err := Load(context.Background(), "../../docs/report-example.json")
			if err != nil {
				t.Fatal(err)
			}
			tt.change(&r)
			data, err := json.Marshal(r)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := decode(context.Background(), data); err == nil {
				t.Fatal("accepted contradictory report")
			}
		})
	}
}

func TestEqualTimingOffsetsPreservePossiblePeak(t *testing.T) {
	r, err := Load(context.Background(), "../../docs/report-example.json")
	if err != nil {
		t.Fatal(err)
	}
	for i := range r.Deliveries {
		d := &r.Deliveries[i]
		d.DispatchOffset, d.CompletionOffset, d.Duration = 100, 100, 0
	}
	r.MaxBatchDispatchSpread = 0
	for _, peak := range []int{1, 2} {
		r.PeakInFlight = peak
		roundTrip(t, r)
	}
}
