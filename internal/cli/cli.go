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

Validate a versioned YAML scenario and deliver its requests sequentially.
Use --dry-run to print a redacted preview without connecting.
`

const (
	exitFailure  = 1
	exitUsage    = 2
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
	switch result.Outcome {
	case execute.Completed:
		return 0
	case execute.Canceled:
		return exitCanceled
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
	responses := 0
	for _, delivery := range result.Deliveries {
		if delivery.Status != 0 {
			responses++
		}
	}
	fmt.Fprintf(&out, "Planned: %d | Attempted: %d | Confirmed responses: %d\n",
		result.Planned, len(result.Deliveries), responses)
	for _, delivery := range result.Deliveries {
		fmt.Fprintf(&out, "#%d elapsed=%s duration=%s", delivery.Sequence, delivery.Elapsed, delivery.Duration)
		if delivery.Status == 0 {
			fmt.Fprint(&out, " status=unconfirmed")
		} else {
			fmt.Fprintf(&out, " status=%d", delivery.Status)
		}
		if delivery.Error != "" {
			fmt.Fprintf(&out, " error=%s", delivery.Error)
		}
		fmt.Fprintln(&out)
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
State assertions declared: %d
`, s.Version, s.Target, s.Request.Method, query, len(s.Request.Headers), body,
		e.RequestCount, e.Concurrency, e.InitialDelay, e.BetweenRequests,
		e.Limits.RequestTimeout, e.Limits.OverallTimeout, e.Limits.MaxResponseBytes, len(s.StateAssertions))
}
