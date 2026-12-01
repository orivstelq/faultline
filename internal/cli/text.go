package cli

import (
	"fmt"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/orivstelq/faultline/internal/report"
	"github.com/orivstelq/faultline/internal/scenario"
)

func executionLine(out *strings.Builder, r report.Report) {
	fmt.Fprintf(out, "%-12s  outcome=%s exit_code=%d", "execution", r.Outcome, r.ExitCode)
	if r.Reason != "" {
		fmt.Fprintf(out, " reason=%s", r.Reason)
	}
	out.WriteByte('\n')
}

func planLine(out *strings.Builder, plan report.Plan) {
	seed := "-"
	if plan.Seed != nil {
		seed = *plan.Seed
	}
	fmt.Fprintf(out, "%-12s  concurrency=%d seed=%s initial_delay_ns=%d between_batches_ns=%d\n",
		"plan", plan.Concurrency, seed, plan.InitialDelay.Nanoseconds(), plan.BetweenBatches.Nanoseconds())
}

func summary(r report.Report) string {
	var out strings.Builder
	executionLine(&out, r)
	c := r.Counts
	fmt.Fprintf(&out, "%-12s  planned=%d attempted=%d headers_received=%d reads_completed=%d status_mismatches=%d\n",
		"deliveries", c.Planned, c.Attempted, c.HeadersReceived, c.ReadsCompleted, c.StatusMismatches)
	planLine(&out, r.Plan)
	fmt.Fprintf(&out, "%-12s  peak_in_flight=%d max_batch_dispatch_spread_ns=%d\n",
		"client", r.PeakInFlight, r.MaxBatchDispatchSpread.Nanoseconds())

	v := r.Verification
	fmt.Fprintf(&out, "%-12s  verdict=%s", "verification", v.Verdict)
	if v.Reason != "" {
		fmt.Fprintf(&out, " reason=%s", v.Reason)
	}
	if v.Status != 0 {
		fmt.Fprintf(&out, " http_status=%d read_complete=%t", v.Status, v.ReadComplete)
	}
	out.WriteByte('\n')
	if len(v.Assertions) != 0 {
		fmt.Fprintf(&out, "%-12s  matched=%d mismatch=%d missing=%d not_evaluated=%d\n",
			"assertions", c.Assertions.Matched, c.Assertions.Mismatched, c.Assertions.Missing, c.Assertions.NotEvaluated)
	}
	out.WriteByte('\n')

	table := tabwriter.NewWriter(&out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "seq\tid\tbatch\tdelay_ns\tdispatch\tdispatch_ns\tcomplete\tcomplete_ns\tduration_ns\thttp_status\tread_complete\tstatus_check\terror_code")
	for i, entry := range r.Plan.Entries {
		fmt.Fprintf(table, "%d\t%d\t%d\t%d\t", entry.Sequence, entry.ID, entry.Batch, entry.Delay.Nanoseconds())
		d := r.Deliveries[i]
		if !d.Attempted {
			fmt.Fprintln(table, "-\t-\t-\t-\t-\t-\t-\t-\t-")
			continue
		}
		status, errorCode := "-", "-"
		if d.Status != 0 {
			status = strconv.Itoa(d.Status)
		}
		if d.Error != "" {
			errorCode = d.Error
		}
		fmt.Fprintf(table, "%d\t%d\t%d\t%d\t%d\t%s\t%t\t%s\t%s\n",
			d.DispatchOrder, d.DispatchOffset.Nanoseconds(), d.CompletionOrder, d.CompletionOffset.Nanoseconds(),
			d.Duration.Nanoseconds(), status, d.ReadComplete, d.StatusCheck, errorCode)
	}
	_ = table.Flush() // The writer is an in-memory string builder.
	return out.String()
}

func preview(s scenario.Scenario, r report.Report) string {
	query, body := "none", "none"
	if strings.ContainsRune(string(s.Request.Path), '?') {
		query = "redacted"
	}
	if s.Request.Body != nil || s.Request.EventBodies != nil {
		body = "redacted"
	}

	var out strings.Builder
	executionLine(&out, r)
	fmt.Fprintf(&out, "%-12s  scenario_version=%d method=%s headers=%d query=%s body=%s",
		"request", s.Version, s.Request.Method, len(s.Request.Headers), query, body)
	if s.Request.EventBodies != nil {
		fmt.Fprintf(&out, " event_bodies=%d", len(s.Request.EventBodies))
	}
	out.WriteByte('\n')
	fmt.Fprintf(&out, "%-12s  planned=%d attempted=%d\n", "deliveries", r.Counts.Planned, r.Counts.Attempted)
	planLine(&out, r.Plan)
	limits := s.Execution.Limits
	fmt.Fprintf(&out, "%-12s  request_timeout_ns=%d overall_timeout_ns=%d max_response_bytes=%d\n", "limits",
		time.Duration(limits.RequestTimeout).Nanoseconds(), time.Duration(limits.OverallTimeout).Nanoseconds(), limits.MaxResponseBytes)
	fmt.Fprintf(&out, "%-12s  verdict=%s configured=%t assertions=%d\n",
		"verification", r.Verification.Verdict, s.Verification != nil, len(s.StateAssertions))
	return out.String()
}
