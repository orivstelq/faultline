// Package cli implements the Faultline command line.
package cli

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/orivstelq/faultline/internal/buildinfo"
	"github.com/orivstelq/faultline/internal/report"
	"github.com/orivstelq/faultline/internal/scenario"
)

const help = `Faultline runs bounded HTTP scenarios against literal loopback targets.

Usage:
  faultline help
  faultline version
  faultline run <scenario> [--dry-run] [--format text|json] [--report FILE]
  faultline plan <scenario> [--format text|json] [--report FILE]
  faultline replay <scenario> --from REPORT [--format text|json] [--report FILE]
  faultline ui [--report FILE] [--port PORT] [--open]
  faultline demo [--mode buggy|fixed|race-buggy|race-fixed] [--port PORT]

Use faultline run --help for command details.
`

const runHelp = `Usage:
  faultline run <scenario> [--dry-run] [--format text|json] [--report FILE]

Deliver a versioned YAML scenario and verify any declared state assertions.
Use --dry-run to print a redacted preview without connecting.
`

const (
	exitFailure = 1
	exitUsage   = 2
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
		if len(args) == 2 && args[0] == "help" {
			if usage := scenarioHelp(args[1]); usage != "" {
				return write(stdout, stderr, usage)
			}
		}
		if len(args) == 2 && args[0] == "help" && args[1] == "demo" {
			return write(stdout, stderr, demoHelp)
		}
		if len(args) == 2 && args[0] == "help" && args[1] == "ui" {
			return write(stdout, stderr, uiHelp)
		}
	case "version", "--version":
		if len(args) == 1 {
			return write(stdout, stderr, "faultline "+buildinfo.Version()+"\n")
		}
	case "run", "plan", "replay":
		return runScenario(ctx, args[0], args[1:], stdout, stderr)
	case "ui":
		return runUI(ctx, args[1:], stdout, stderr)
	case "demo":
		return runDemo(ctx, args[1:], stdout, stderr)
	}
	fmt.Fprintln(stderr, "faultline: invalid command or arguments. See faultline --help.")
	return exitUsage
}

func summary(result report.Report) string {
	var out strings.Builder
	fmt.Fprintf(&out, "Execution: %s", result.Outcome)
	if result.Reason != "" {
		fmt.Fprintf(&out, " (%s)", result.Reason)
	}
	fmt.Fprintln(&out)
	counts := result.Counts
	fmt.Fprintf(&out, "Planned: %d | Attempted: %d | Response headers received: %d | Completed response reads: %d\n",
		counts.Planned, counts.Attempted, counts.HeadersReceived, counts.ReadsCompleted)
	fmt.Fprintf(&out, "Concurrency: %d | Peak client in-flight: %d | Max batch dispatch spread: %s\n",
		result.Plan.Concurrency, result.PeakInFlight, result.MaxBatchDispatchSpread)
	fmt.Fprintf(&out, "Initial delay: %s | Between batches: %s\n", result.Plan.InitialDelay, result.Plan.BetweenBatches)
	if result.Plan.Seed != nil {
		fmt.Fprintf(&out, "Schedule seed: %s\n", *result.Plan.Seed)
	}
	for i, entry := range result.Plan.Entries {
		delivery := result.Deliveries[i]
		fmt.Fprintf(&out, "#%d id=%d batch=%d planned_delay=%s", entry.Sequence, entry.ID, entry.Batch, entry.Delay)
		if !delivery.Attempted {
			fmt.Fprintln(&out, " status=not_attempted")
			continue
		}
		fmt.Fprintf(&out, " dispatch=%d dispatch_offset=%s completion=%d completion_offset=%s duration=%s",
			delivery.DispatchOrder, delivery.DispatchOffset, delivery.CompletionOrder, delivery.CompletionOffset, delivery.Duration)
		if delivery.Status == 0 {
			fmt.Fprint(&out, " status=unconfirmed")
		} else {
			fmt.Fprintf(&out, " status=%d", delivery.Status)
		}
		fmt.Fprintf(&out, " read_complete=%t", delivery.ReadComplete)
		if delivery.StatusCheck != "not_evaluated" {
			fmt.Fprintf(&out, " status_check=%s", delivery.StatusCheck)
		}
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
	if counts.Assertions.Matched+counts.Assertions.Mismatched+counts.Assertions.Missing > 0 {
		fmt.Fprintf(&out, "Assertions matched: %d | Mismatched: %d | Missing: %d\n",
			counts.Assertions.Matched, counts.Assertions.Mismatched, counts.Assertions.Missing)
	}
	return out.String()
}

func write(stdout, stderr io.Writer, output string) int {
	if n, err := io.WriteString(stdout, output); err != nil || n != len(output) {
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
