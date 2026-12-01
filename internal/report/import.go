package report

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/orivstelq/faultline/internal/execute"
	"github.com/orivstelq/faultline/internal/jsondoc"
	"github.com/orivstelq/faultline/internal/localfile"
)

// MaxBytes is the maximum size of an imported JSON report.
const MaxBytes = 2 * 1024 * 1024

var ErrTooLarge = errors.New("report exceeds the size limit")
var ErrIncompatible = errors.New("incompatible replay report version")

var errInvalid = errors.New("invalid replay report")

func Load(ctx context.Context, path string) (Report, error) {
	f, err := localfile.Open(path)
	if err != nil {
		return Report{}, errors.New("could not open replay report as a regular file")
	}
	defer f.Close()
	r, err := Read(ctx, f)
	if errors.Is(err, ErrTooLarge) {
		return Report{}, errInvalid
	}
	return r, err
}

// Read validates a report from a bounded stream using the replay contract.
func Read(ctx context.Context, source io.Reader) (Report, error) {
	data, err := io.ReadAll(io.LimitReader(source, MaxBytes+1))
	if len(data) > MaxBytes {
		return Report{}, ErrTooLarge
	}
	if err != nil {
		return Report{}, errInvalid
	}
	return decode(ctx, data)
}

func decode(ctx context.Context, data []byte) (Report, error) {
	raw, ok := jsondoc.Parse(ctx, data, 8)
	var r Report
	if !ok || json.Unmarshal(data, &r) != nil || r.SchemaVersion < 1 || r.PlannerVersion < 1 {
		return Report{}, errInvalid
	}
	if r.SchemaVersion != SchemaVersion || r.PlannerVersion != execute.PlannerVersion {
		return Report{}, ErrIncompatible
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
	if strings.TrimSpace(r.FaultlineVersion) == "" || !r.Plan.valid() || len(r.Deliveries) != n || v.Assertions == nil || len(v.Assertions) > scenarioAssertionBound ||
		r.PeakInFlight < 0 || r.PeakInFlight > r.Plan.Concurrency || r.MaxBatchDispatchSpread < 0 ||
		!validStatus(v.Status) || !validVerificationReason(v.Reason) || (v.ReadComplete && execute.BlockedResponseStatus(v.Status) != "") {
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
		if r.Reason == "" || r.Reason == "canceled" || r.Reason == "overall_timeout" || !validDeliveryError(r.Reason) {
			return false
		}
	default:
		return false
	}
	execution := execute.Result{Outcome: r.Outcome, Verification: execute.VerificationResult{Verdict: v.Verdict, Reason: v.Reason}}
	skipped := false
	for i, assertion := range v.Assertions {
		if assertion.ID != i+1 || (assertion.Outcome != notEvaluated && assertion.Outcome != "matched" &&
			assertion.Outcome != "mismatch" && assertion.Outcome != "missing") {
			return false
		}
		if skipped && assertion.Outcome != notEvaluated {
			return false
		}
		skipped = assertion.Outcome == notEvaluated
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
	if r.ExitCode != execution.ExitCode() {
		return false
	}
	return r.validVerification(counts)
}

func (r Report) validVerification(counts Counts) bool {
	v := r.Verification
	a := counts.Assertions
	noResponse := v.Status == 0 && !v.ReadComplete
	unevaluated := a.NotEvaluated == len(v.Assertions)
	hasChecks := false
	for _, delivery := range r.Deliveries {
		if delivery.StatusCheck != notEvaluated {
			hasChecks = true
			break
		}
	}
	if r.Outcome != execute.Completed {
		if !unevaluated || !noResponse {
			return false
		}
		if v.Verdict == execute.Inconclusive {
			// Expectations can be configured even when no status was confirmed.
			return v.Reason == "delivery_incomplete"
		}
		return v.Verdict == execute.NotEvaluated && v.Reason == "" && len(v.Assertions) == 0 && !hasChecks
	}
	if counts.ReadsCompleted != counts.Planned || (len(v.Assertions) == 0 && !noResponse) {
		return false
	}
	evidenceRead := v.ReadComplete && v.Status >= 200 && v.Status < 300
	if !unevaluated && !evidenceRead {
		return false
	}
	if counts.StatusMismatches > 0 && v.Reason != "canceled" {
		return v.Verdict == execute.Fail && v.Reason == "delivery_status_mismatch"
	}
	switch v.Reason {
	case "":
		switch {
		case len(v.Assertions) == 0 && hasChecks:
			return v.Verdict == execute.Pass
		case len(v.Assertions) == 0:
			return v.Verdict == execute.NotEvaluated
		case a.NotEvaluated != 0 || a.Missing != 0:
			return false
		case a.Mismatched > 0:
			return v.Verdict == execute.Fail
		default:
			return v.Verdict == execute.Pass
		}
	case "delivery_incomplete", "delivery_status_mismatch":
		return false
	}
	if v.Verdict != execute.Inconclusive {
		return false
	}
	switch v.Reason {
	case "overlap_not_observed":
		return noResponse && unevaluated && r.Plan.Concurrency >= 2 && r.PeakInFlight < 2
	case "dispatch_window_exceeded":
		return noResponse && unevaluated && r.Plan.Concurrency >= 2 && r.MaxBatchDispatchSpread > time.Nanosecond
	}
	if len(v.Assertions) == 0 {
		return false
	}
	switch v.Reason {
	case "canceled", "overall_timeout", "request_timeout":
		return true
	case "missing_evidence":
		return a.Missing > 0 && a.NotEvaluated == 0
	case "invalid_json":
		return evidenceRead && unevaluated
	case "verification_http_status":
		return v.ReadComplete && !evidenceRead && unevaluated
	default:
		return !v.ReadComplete && unevaluated
	}
}

// Each YAML assertion requires more than 16 bytes in the bounded scenario.
const scenarioAssertionBound = 16384

func (r Report) validDeliveries(attempts int) bool {
	dispatches, completions := make([]*Delivery, attempts+1), make([]*Delivery, attempts+1)
	statusChecks := make(map[int]string)
	hasChecks, hasUnchecked := false, false
	hasFailure := false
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
		if d.DispatchOrder < 1 || d.DispatchOrder > attempts || dispatches[d.DispatchOrder] != nil ||
			d.CompletionOrder < 1 || d.CompletionOrder > attempts || completions[d.CompletionOrder] != nil ||
			d.DispatchOffset < 0 || d.CompletionOffset < d.DispatchOffset || d.Duration != d.CompletionOffset-d.DispatchOffset {
			return false
		}
		if d.ReadComplete {
			if execute.BlockedResponseStatus(d.Status) != "" {
				return false
			}
			switch d.Error {
			case "":
			case "canceled", "request_timeout", "overall_timeout":
				if r.Outcome == execute.Completed {
					return false
				}
			default:
				return false
			}
		} else if d.Error == "" {
			return false
		}
		hasFailure = hasFailure || d.Error == r.Reason
		confirmed := d.Status != 0 || d.ReadComplete
		switch d.StatusCheck {
		case notEvaluated:
			hasUnchecked = hasUnchecked || confirmed
		case "matched", "mismatch":
			if !confirmed || (d.StatusCheck == "matched" && (d.Status < 200 || d.Status > 599 || execute.BlockedResponseStatus(d.Status) != "")) {
				return false
			}
			if previous, exists := statusChecks[d.Status]; exists && previous != d.StatusCheck {
				return false
			}
			statusChecks[d.Status] = d.StatusCheck
			hasChecks = true
		default:
			return false
		}
		dispatches[d.DispatchOrder], completions[d.CompletionOrder] = &r.Deliveries[i], &r.Deliveries[i]
	}
	if (hasChecks && hasUnchecked) || (r.Outcome == execute.Failed && !hasFailure) {
		return false
	}
	return r.validTiming(dispatches[1:], completions[1:])
}

func (r Report) validTiming(dispatches, completions []*Delivery) bool {
	if len(dispatches) == 0 {
		return r.MaxBatchDispatchSpread == 0 && r.PeakInFlight == 0
	}
	type boundaries struct{ starts, ends int }
	events := make(map[time.Duration]boundaries, len(dispatches)*2)
	var spread, first, lastDispatch, lastCompletion, batchEnd time.Duration
	batch, count := 1, 0
	for i, d := range dispatches {
		c := completions[i]
		if d.DispatchOffset < lastDispatch || c.CompletionOffset < lastCompletion {
			return false
		}
		lastDispatch, lastCompletion = d.DispatchOffset, c.CompletionOffset
		next := r.Plan.Entries[d.Sequence-1].Batch
		if next != batch {
			if next != batch+1 || count != r.Plan.Concurrency || d.DispatchOffset < batchEnd {
				return false
			}
			batch, count = next, 0
		}
		if count == 0 {
			first = d.DispatchOffset
		}
		count++
		spread = max(spread, d.DispatchOffset-first)
		batchEnd = max(batchEnd, d.CompletionOffset)
		start, end := events[d.DispatchOffset], events[d.CompletionOffset]
		start.starts++
		events[d.DispatchOffset] = start
		if d.DispatchOffset == d.CompletionOffset {
			end = start
		}
		end.ends++
		events[d.CompletionOffset] = end
	}
	if spread != r.MaxBatchDispatchSpread {
		return false
	}

	times := make([]time.Duration, 0, len(events))
	for offset := range events {
		times = append(times, offset)
	}
	slices.Sort(times)
	// Equal timestamps do not encode the interleaving of dispatch and
	// completion. Validate peak against the possible range at those ties.
	active, minimum, maximum := 0, 1, 0
	for _, offset := range times {
		event := events[offset]
		maximum = max(maximum, active+event.starts)
		active += event.starts - event.ends
		minimum = max(minimum, active)
	}
	return r.PeakInFlight >= minimum && r.PeakInFlight <= maximum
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
