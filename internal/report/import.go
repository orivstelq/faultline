package report

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strconv"
	"time"

	"github.com/orivstelq/faultline/internal/execute"
	"github.com/orivstelq/faultline/internal/jsondoc"
	"github.com/orivstelq/faultline/internal/localfile"
)

const maxReportBytes = 2 * 1024 * 1024

var errInvalid = errors.New("invalid replay report")

func Load(ctx context.Context, path string) (Report, error) {
	f, err := localfile.Open(path)
	if err != nil {
		return Report{}, errors.New("could not open replay report as a regular file")
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxReportBytes+1))
	if err != nil || len(data) > maxReportBytes {
		return Report{}, errInvalid
	}
	return decode(ctx, data)
}

func decode(ctx context.Context, data []byte) (Report, error) {
	raw, ok := jsondoc.Parse(ctx, data, 8)
	var r Report
	if !ok || json.Unmarshal(data, &r) != nil {
		return Report{}, errInvalid
	}
	if r.SchemaVersion != SchemaVersion || r.PlannerVersion != execute.PlannerVersion || r.FaultlineVersion != FaultlineVersion {
		return Report{}, errors.New("incompatible replay report version")
	}
	// Round-trip the typed shape to enforce exact field names, required fields,
	// types and canonical integers independently of input key order.
	encoded, err := json.Marshal(r)
	if err != nil {
		return Report{}, errInvalid
	}
	canonical, ok := jsondoc.Parse(ctx, encoded, 8)
	if !ok || !reflect.DeepEqual(raw, canonical) || !r.valid() {
		return Report{}, errInvalid
	}
	return r, nil
}

func (p Plan) valid() bool {
	n := len(p.Entries)
	if p.ScenarioVersion != 1 || n < 1 || n > 1000 || p.Concurrency < 1 || p.Concurrency > min(n, 32) ||
		!validDelay(p.InitialDelay) || !validDelay(p.BetweenBatches) || !validDelay(p.MaxJitter) {
		return false
	}
	if p.Order != "listed" && (p.Order != "shuffle" || n < 2) {
		return false
	}
	if p.DelayMode != "none" && p.DelayMode != "explicit" && p.DelayMode != "jitter" {
		return false
	}
	if (p.DelayMode == "jitter") != (p.MaxJitter > 0) || (p.Order == "shuffle" || p.DelayMode == "jitter") != (p.Seed != nil) {
		return false
	}
	if p.Seed != nil {
		value, err := strconv.ParseUint(*p.Seed, 10, 64)
		if err != nil || strconv.FormatUint(value, 10) != *p.Seed {
			return false
		}
	}
	seen := make([]bool, n)
	for i, entry := range p.Entries {
		if entry.Sequence != i+1 || entry.Batch != i/p.Concurrency+1 || entry.ID < 1 || entry.ID > n ||
			seen[entry.ID-1] || (p.Order == "listed" && entry.ID != i+1) || !validDelay(entry.Delay) ||
			(p.DelayMode == "none" && entry.Delay != 0) || (p.DelayMode == "jitter" && entry.Delay > p.MaxJitter) {
			return false
		}
		seen[entry.ID-1] = true
	}
	return true
}

func validDelay(d time.Duration) bool { return d >= 0 && d <= 30*time.Second }

func (r Report) valid() bool {
	v := r.Verification
	n := len(r.Plan.Entries)
	if !r.Plan.valid() || len(r.Deliveries) != n || v.Assertions == nil || len(v.Assertions) > scenarioAssertionBound ||
		r.PeakInFlight < 0 || r.PeakInFlight > r.Plan.Concurrency || r.MaxBatchDispatchSpread < 0 ||
		!validStatus(v.Status) || !validVerificationReason(v.Reason) {
		return false
	}
	switch r.Outcome {
	case execute.Completed, planned:
		if r.Reason != "" {
			return false
		}
	case execute.Canceled:
		if r.Reason != "canceled" {
			return false
		}
	case execute.Incomplete:
		if r.Reason != "overall_timeout" && r.Reason != "delivery_incomplete" {
			return false
		}
	case execute.Failed:
		if r.Reason == "" || !validDeliveryError(r.Reason) {
			return false
		}
	default:
		return false
	}
	switch v.Verdict {
	case execute.Pass, execute.Fail, execute.Inconclusive, execute.NotEvaluated:
	default:
		return false
	}
	execution := execute.Result{Outcome: r.Outcome, Verification: execute.VerificationResult{Verdict: v.Verdict, Reason: v.Reason}}
	for i, assertion := range v.Assertions {
		if assertion.ID != i+1 || (assertion.Outcome != notEvaluated && assertion.Outcome != "matched" &&
			assertion.Outcome != "mismatch" && assertion.Outcome != "missing") {
			return false
		}
		execution.Verification.Assertions = append(execution.Verification.Assertions, execute.AssertionOutcome(assertion.Outcome))
	}
	counts := r.counts(execution.Verification.Counts())
	if r.Counts != counts || !r.validDeliveries(counts.Attempted) {
		return false
	}
	if r.Outcome == planned {
		return r.ExitCode == 0 && counts.Attempted == 0 && v.Verdict == execute.NotEvaluated &&
			v.Reason == "" && v.Status == 0 && !v.ReadComplete && counts.Assertions.NotEvaluated == len(v.Assertions)
	}
	if r.Outcome != execute.Completed {
		return (v.Verdict == execute.Inconclusive || v.Verdict == execute.NotEvaluated) &&
			counts.Assertions.NotEvaluated == len(v.Assertions) && v.Status == 0 && !v.ReadComplete &&
			r.ExitCode == execution.ExitCode()
	}
	if counts.ReadsCompleted != n {
		return false
	}
	statusMismatch := counts.StatusMismatches > 0 && v.Reason != "canceled"
	if statusMismatch != (v.Verdict == execute.Fail && v.Reason == "delivery_status_mismatch") {
		return false
	}
	switch v.Verdict {
	case execute.Pass, execute.NotEvaluated:
		if v.Reason != "" || counts.Assertions.Matched != len(v.Assertions) ||
			(v.Verdict == execute.NotEvaluated && len(v.Assertions) != 0) {
			return false
		}
	case execute.Fail:
		if !statusMismatch && (v.Reason != "" || counts.Assertions.Mismatched == 0 ||
			counts.Assertions.Missing != 0 || counts.Assertions.NotEvaluated != 0) {
			return false
		}
	case execute.Inconclusive:
		if v.Reason == "" || len(v.Assertions) == 0 {
			return false
		}
	}
	return r.ExitCode == execution.ExitCode()
}

// Each YAML assertion requires more than 16 bytes in the bounded scenario.
const scenarioAssertionBound = 16384

func (r Report) validDeliveries(attempts int) bool {
	dispatches, completions := make([]bool, attempts+1), make([]bool, attempts+1)
	for i, d := range r.Deliveries {
		if d.Sequence != i+1 || !validStatus(d.Status) || !validDeliveryError(d.Error) {
			return false
		}
		if !d.Attempted {
			if d != (Delivery{Sequence: i + 1, StatusCheck: notEvaluated}) {
				return false
			}
			continue
		}
		if d.DispatchOrder < 1 || d.DispatchOrder > attempts || dispatches[d.DispatchOrder] ||
			d.CompletionOrder < 1 || d.CompletionOrder > attempts || completions[d.CompletionOrder] ||
			d.DispatchOffset < 0 || d.CompletionOffset < d.DispatchOffset || d.Duration != d.CompletionOffset-d.DispatchOffset {
			return false
		}
		switch d.StatusCheck {
		case notEvaluated:
		case "matched", "mismatch":
			if d.Status == 0 && !d.ReadComplete {
				return false
			}
		default:
			return false
		}
		dispatches[d.DispatchOrder], completions[d.CompletionOrder] = true, true
	}
	if attempts <= 1 || r.Plan.Concurrency == 1 {
		if r.MaxBatchDispatchSpread != 0 {
			return false
		}
	}
	return (attempts == 0 && r.PeakInFlight == 0) ||
		(attempts > 0 && r.PeakInFlight > 0 && r.PeakInFlight <= attempts)
}

func validStatus(status int) bool { return status >= 0 && status <= 999 }

func validDeliveryError(reason string) bool {
	switch reason {
	case "", "canceled", "overall_timeout", "request_timeout", "invalid_request", "destination_rejected",
		"tls_verification", "connection_refused", "connection_reset", "connection_closed", "connection_unreachable",
		"response_header_limit", "connection_failed", "transport_error", "redirect_rejected", "protocol_upgrade_rejected",
		"response_body_limit":
		return true
	default:
		return false
	}
}

func validVerificationReason(reason string) bool {
	switch reason {
	case "delivery_incomplete", "overlap_not_observed", "dispatch_window_exceeded", "delivery_status_mismatch",
		"verification_http_status", "invalid_json", "missing_evidence":
		return true
	default:
		return validDeliveryError(reason)
	}
}
