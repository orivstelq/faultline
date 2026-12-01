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

const help = `Faultline runs sequential HTTP scenarios against literal loopback targets.

Usage:
  faultline help
  faultline version
  faultline run <scenario> [--dry-run]
  faultline demo [--mode buggy|fixed] [--port PORT]

Use faultline run --help for command details.
`

const runHelp = `Usage:
  faultline run <scenario> [--dry-run]

Deliver a versioned YAML scenario sequentially and verify any declared state assertions.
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
		result.Planned, len(result.Deliveries), headers, reads)
	for _, delivery := range result.Deliveries {
		fmt.Fprintf(&out, "#%d elapsed=%s duration=%s", delivery.Sequence, delivery.Elapsed, delivery.Duration)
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
	verification := "none"
	if s.Verification != nil {
		verification = "GET (path, query, and headers redacted)"
	}
	e := s.Execution
	return fmt.Sprintf(`Dry run (no requests sent)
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
}
