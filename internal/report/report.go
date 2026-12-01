// Package report defines Faultline's redacted, versioned JSON output.
package report

import (
	"strconv"
	"time"

	"github.com/orivstelq/faultline/internal/buildinfo"
	"github.com/orivstelq/faultline/internal/execute"
	"github.com/orivstelq/faultline/internal/scenario"
)

const SchemaVersion = 1

type Report struct {
	SchemaVersion          int             `json:"schema_version"`
	PlannerVersion         int             `json:"planner_version"`
	FaultlineVersion       string          `json:"faultline_version"`
	Outcome                execute.Outcome `json:"execution_outcome"`
	Reason                 string          `json:"execution_reason"`
	ExitCode               int             `json:"exit_code"`
	Plan                   Plan            `json:"plan"`
	Deliveries             []Delivery      `json:"deliveries"`
	Verification           Verification    `json:"verification"`
	Counts                 Counts          `json:"counts"`
	PeakInFlight           int             `json:"peak_client_in_flight"`
	MaxBatchDispatchSpread time.Duration   `json:"max_batch_dispatch_spread_ns"`
}

type Plan struct {
	ScenarioVersion int           `json:"scenario_version"`
	Concurrency     int           `json:"concurrency"`
	InitialDelay    time.Duration `json:"initial_delay_ns"`
	BetweenBatches  time.Duration `json:"between_batches_ns"`
	Order           string        `json:"order"`
	DelayMode       string        `json:"delay_mode"`
	MaxJitter       time.Duration `json:"max_jitter_ns"`
	Seed            *string       `json:"seed"`
	Entries         []Entry       `json:"entries"`
}

type Entry struct {
	Sequence int           `json:"sequence"`
	ID       int           `json:"id"`
	Batch    int           `json:"batch"`
	Delay    time.Duration `json:"delay_ns"`
}

type Delivery struct {
	Sequence         int           `json:"sequence"`
	Attempted        bool          `json:"attempted"`
	Status           int           `json:"http_status"`
	ReadComplete     bool          `json:"read_complete"`
	StatusCheck      string        `json:"status_check"`
	Error            string        `json:"error_code"`
	DispatchOrder    int           `json:"dispatch_order"`
	CompletionOrder  int           `json:"completion_order"`
	DispatchOffset   time.Duration `json:"dispatch_offset_ns"`
	CompletionOffset time.Duration `json:"completion_offset_ns"`
	Duration         time.Duration `json:"duration_ns"`
}

type Verification struct {
	Verdict      execute.Verdict `json:"verdict"`
	Reason       string          `json:"reason"`
	Status       int             `json:"http_status"`
	ReadComplete bool            `json:"read_complete"`
	Assertions   []Assertion     `json:"assertions"`
}

type Assertion struct {
	ID      int    `json:"id"`
	Outcome string `json:"outcome"`
}

type Counts struct {
	Planned          int                     `json:"planned"`
	Attempted        int                     `json:"attempted"`
	HeadersReceived  int                     `json:"headers_received"`
	ReadsCompleted   int                     `json:"reads_completed"`
	StatusMismatches int                     `json:"status_mismatches"`
	Assertions       execute.AssertionCounts `json:"assertions"`
}

const planned execute.Outcome = "planned"
const notEvaluated = "not_evaluated"

func Planned(s scenario.Scenario, plan execute.Plan) Report {
	return New(s, execute.Result{
		Outcome: planned, Plan: plan,
		Verification: execute.VerificationResult{
			Verdict:    execute.NotEvaluated,
			Assertions: make([]execute.AssertionOutcome, len(s.StateAssertions)),
		},
	})
}

func PlanMetadata(s scenario.Scenario, p execute.Plan) Plan {
	plan := Plan{
		ScenarioVersion: int(s.Version), Concurrency: p.Concurrency,
		InitialDelay: p.InitialDelay, BetweenBatches: p.BetweenBatches,
		Order: string(s.Execution.Schedule.Order), DelayMode: "none",
		Entries: make([]Entry, len(p.Entries)),
	}
	if plan.Order == "" {
		plan.Order = "listed"
	}
	if p.Seed != nil {
		seed := strconv.FormatUint(*p.Seed, 10)
		plan.Seed = &seed
	}
	switch schedule := s.Execution.Schedule; {
	case schedule.Delays != nil:
		plan.DelayMode = "explicit"
	case schedule.MaxJitter != nil:
		plan.DelayMode = "jitter"
		plan.MaxJitter = time.Duration(*schedule.MaxJitter)
	}
	for i, entry := range p.Entries {
		plan.Entries[i] = Entry{Sequence: entry.Sequence, ID: entry.ID, Batch: entry.Batch, Delay: entry.Delay}
	}
	return plan
}

func New(s scenario.Scenario, result execute.Result) Report {
	v := result.Verification
	r := Report{
		SchemaVersion: SchemaVersion, PlannerVersion: execute.PlannerVersion, FaultlineVersion: buildinfo.Version(),
		Outcome: result.Outcome, Reason: result.Reason, ExitCode: result.ExitCode(),
		Plan:       PlanMetadata(s, result.Plan),
		Deliveries: make([]Delivery, len(result.Plan.Entries)),
		Verification: Verification{
			Verdict: v.Verdict, Reason: v.Reason, Status: v.Status, ReadComplete: v.ReadComplete,
			Assertions: make([]Assertion, len(v.Assertions)),
		},
		PeakInFlight: result.PeakInFlight, MaxBatchDispatchSpread: result.MaxBatchDispatchSpread,
	}
	if r.Outcome == planned {
		r.ExitCode = 0
	}
	for i := range r.Deliveries {
		r.Deliveries[i] = Delivery{Sequence: i + 1, StatusCheck: notEvaluated}
	}
	for _, d := range result.Deliveries {
		r.Deliveries[d.Sequence-1] = Delivery{
			Sequence: d.Sequence, Attempted: true, Status: d.Status, ReadComplete: d.ReadComplete,
			StatusCheck: outcome(d.StatusCheck), Error: d.Error,
			DispatchOrder: d.DispatchOrder, CompletionOrder: d.CompletionOrder,
			DispatchOffset: d.Elapsed, CompletionOffset: d.CompletionOffset, Duration: d.Duration,
		}
	}
	for i, a := range v.Assertions {
		r.Verification.Assertions[i] = Assertion{ID: i + 1, Outcome: outcome(a)}
	}
	r.Counts = r.counts(v.Counts())
	return r
}

func outcome(value execute.AssertionOutcome) string {
	if value == "" {
		return notEvaluated
	}
	return string(value)
}

func (r Report) counts(assertions execute.AssertionCounts) Counts {
	c := Counts{Planned: len(r.Plan.Entries), Assertions: assertions}
	for _, delivery := range r.Deliveries {
		if delivery.Attempted {
			c.Attempted++
		}
		if delivery.Status != 0 {
			c.HeadersReceived++
		}
		if delivery.ReadComplete {
			c.ReadsCompleted++
		}
		if delivery.StatusCheck == string(execute.Mismatch) {
			c.StatusMismatches++
		}
	}
	return c
}
