// Package cli implements the Faultline command line.
package cli

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/orivstelq/faultline/internal/execute"
	"github.com/orivstelq/faultline/internal/scenario"
)

const version = "0.1.0-dev"

const help = `Faultline runs bounded HTTP scenarios against literal loopback targets.

Usage:
  faultline help
  faultline version
  faultline run <scenario> [--dry-run]
  faultline demo [--mode buggy|fixed|race-buggy|race-fixed] [--port PORT]

Use faultline run --help for command details.
`

const runHelp = `Usage:
  faultline run <scenario> [--dry-run]

Deliver a versioned YAML scenario and verify any declared state assertions.
Use --dry-run to print a redacted preview without connecting.
`

const (
	exitFailure  = 1
	exitUsage    = 2
	exitMismatch = 3
	exitCanceled = 130
)

// Run writes command output to stdout and diagnostics to stderr.
func Run(args []string, stdout, stderr io.Writer) int {
	return RunContext(context.Background(), args, stdout, stderr)
}

// RunContext runs a command with cancellation for network operations.
func RunContext(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		return write(stdout, stderr, help)
	}
	switch args[0] {
	case "help", "--help", "-h":
		if len(args) == 1 {
			return write(stdout, stderr, help)
		}
		if len(args) == 2 && args[0] == "help" && args[1] == "run" {
			return write(stdout, stderr, runHelp)
		}
		if len(args) == 2 && args[0] == "help" && args[1] == "demo" {
			return write(stdout, stderr, demoHelp)
		}
	case "version", "--version":
		if len(args) == 1 {
			return write(stdout, stderr, "faultline "+version+"\n")
		}
	case "run":
		return run(ctx, args[1:], stdout, stderr)
	case "demo":
		return runDemo(ctx, args[1:], stdout, stderr)
	}
	fmt.Fprintln(stderr, "faultline: invalid command or arguments. See faultline --help.")
	return exitUsage
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		return write(stdout, stderr, runHelp)
	}

	var path string
	var dryRun bool
	for _, arg := range args {
		switch {
		case arg == "--dry-run" && !dryRun:
			dryRun = true
		case arg != "" && !strings.HasPrefix(arg, "-") && path == "":
			path = arg
		default:
			fmt.Fprint(stderr, runHelp)
			return exitUsage
		}
	}
	if path == "" {
		fmt.Fprint(stderr, runHelp)
		return exitUsage
	}
	s, err := scenario.Load(path)
	if err != nil {
		fmt.Fprintln(stderr, "faultline:", err)
		return exitFailure
	}
	if dryRun {
		return write(stdout, stderr, preview(s))
	}
	result, err := execute.Run(ctx, s)
	if err != nil {
		fmt.Fprintln(stderr, "faultline:", err)
		return exitFailure
	}
	if code := write(stdout, stderr, summary(result)); code != 0 {
		return code
	}
	switch {
	case result.Outcome == execute.Canceled || result.Verification.Reason == "canceled":
		return exitCanceled
	case result.Outcome != execute.Completed:
		return exitFailure
	}
	switch result.Verification.Verdict {
	case execute.Pass, execute.NotEvaluated:
		return 0
	case execute.Fail:
		return exitMismatch
	default:
		return exitFailure
	}
}

func summary(result execute.Result) string {
	var out strings.Builder
	fmt.Fprintf(&out, "Execution: %s", result.Outcome)
	if result.Reason != "" {
		fmt.Fprintf(&out, " (%s)", result.Reason)
	}
	fmt.Fprintln(&out)
	headers, reads := 0, 0
	for _, delivery := range result.Deliveries {
		if delivery.Status != 0 {
			headers++
		}
		if delivery.ReadComplete {
			reads++
		}
	}
	fmt.Fprintf(&out, "Planned: %d | Attempted: %d | Response headers received: %d | Completed response reads: %d\n",
		len(result.Plan.Entries), len(result.Deliveries), headers, reads)
	fmt.Fprintf(&out, "Concurrency: %d | Peak client in-flight: %d | Max batch dispatch spread: %s\n",
		result.Plan.Concurrency, result.PeakInFlight, result.MaxBatchDispatchSpread)
	fmt.Fprintf(&out, "Initial delay: %s | Between batches: %s\n", result.Plan.InitialDelay, result.Plan.BetweenBatches)
	if result.Plan.Seed != nil {
		fmt.Fprintf(&out, "Schedule seed: %d\n", *result.Plan.Seed)
	}
	attempt := 0
	for _, entry := range result.Plan.Entries {
		fmt.Fprintf(&out, "#%d id=%d batch=%d planned_delay=%s", entry.Sequence, entry.ID, entry.Batch, entry.Delay)
		if attempt == len(result.Deliveries) || result.Deliveries[attempt].Sequence != entry.Sequence {
			fmt.Fprintln(&out, " status=not_attempted")
			continue
		}
		delivery := result.Deliveries[attempt]
		attempt++
		fmt.Fprintf(&out, " dispatch=%d dispatch_offset=%s completion=%d completion_offset=%s duration=%s",
			delivery.DispatchOrder, delivery.Elapsed, delivery.CompletionOrder, delivery.CompletionOffset, delivery.Duration)
		if delivery.Status == 0 {
			fmt.Fprint(&out, " status=unconfirmed")
		} else {
			fmt.Fprintf(&out, " status=%d", delivery.Status)
		}
		fmt.Fprintf(&out, " read_complete=%t", delivery.ReadComplete)
		if delivery.Error != "" {
			fmt.Fprintf(&out, " error=%s", delivery.Error)
		}
		fmt.Fprintln(&out)
	}
	verification := result.Verification
	fmt.Fprintf(&out, "Verification: %s", verification.Verdict)
	if verification.Reason != "" {
		fmt.Fprintf(&out, " (%s)", verification.Reason)
	}
	fmt.Fprintln(&out)
	if verification.Status != 0 {
		fmt.Fprintf(&out, "Verification response: status=%d read_complete=%t\n", verification.Status, verification.ReadComplete)
	}
	if verification.Matched+verification.Mismatched+verification.Missing > 0 {
		fmt.Fprintf(&out, "Assertions matched: %d | Mismatched: %d | Missing: %d\n",
			verification.Matched, verification.Mismatched, verification.Missing)
	}
	return out.String()
}

func write(stdout, stderr io.Writer, output string) int {
	if _, err := io.WriteString(stdout, output); err != nil {
		fmt.Fprintln(stderr, "faultline: could not write output")
		return exitFailure
	}
	return 0
}

func preview(s scenario.Scenario) string {
	query := "none"
	if strings.ContainsRune(string(s.Request.Path), '?') {
		query = "[redacted]"
	}
	body := "none"
	if s.Request.Body != nil {
		body = "[redacted]"
	}
	if s.Request.EventBodies != nil {
		body = fmt.Sprintf("%d event bodies (values redacted)", len(s.Request.EventBodies))
	}
	verification := "none"
	if s.Verification != nil {
		verification = "GET (path, query, and headers redacted)"
	}
	e := s.Execution
	var out strings.Builder
	fmt.Fprintf(&out, `Dry run (no requests sent)
Scenario version: %d
Target: %s
Method: %s
Path: [redacted]
Query: %s
Headers: %d (names and values redacted)
Body: %s
Requests: %d
Concurrency: %d
Initial delay: %s
Between requests: %s
Request timeout: %s
Overall timeout: %s
Max response bytes: %d
Verification: %s
State assertions declared: %d
`, s.Version, s.Target, s.Request.Method, query, len(s.Request.Headers), body,
		e.RequestCount, e.Concurrency, e.InitialDelay, e.BetweenRequests,
		e.Limits.RequestTimeout, e.Limits.OverallTimeout, e.Limits.MaxResponseBytes, verification, len(s.StateAssertions))
	if e.Schedule.Seed != nil {
		fmt.Fprintf(&out, "Schedule seed: %d\n", *e.Schedule.Seed)
	}
	return out.String()
}
