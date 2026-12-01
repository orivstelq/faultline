// Package cli implements the Faultline command line.
package cli

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/orivstelq/faultline/internal/scenario"
)

const version = "0.1.0-dev"

const help = `Faultline validates local HTTP scenarios and previews them without sending requests.

Usage:
  faultline help
  faultline version
  faultline run <scenario> --dry-run

Use faultline run --help for command details.
`

const runHelp = `Usage:
  faultline run <scenario> --dry-run

Validate a versioned YAML scenario and print a redacted preview.
Execution without --dry-run is unavailable.
`

const (
	exitFailure = 1
	exitUsage   = 2
)

// Run writes command output to stdout and diagnostics to stderr.
func Run(args []string, stdout, stderr io.Writer) int {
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
	case "version", "--version":
		if len(args) == 1 {
			return write(stdout, stderr, "faultline "+version+"\n")
		}
	case "run":
		return run(args[1:], stdout, stderr)
	}
	fmt.Fprintln(stderr, "faultline: invalid command or arguments. See faultline --help.")
	return exitUsage
}

func run(args []string, stdout, stderr io.Writer) int {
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
	if !dryRun {
		fmt.Fprintln(stderr, "faultline: HTTP execution engine is not implemented. Use --dry-run.")
		return exitFailure
	}

	f, err := os.Open(path)
	if err != nil {
		fmt.Fprintln(stderr, "faultline: could not open scenario file")
		return exitFailure
	}
	defer f.Close()

	s, err := scenario.Parse(f)
	if err != nil {
		fmt.Fprintln(stderr, "faultline:", err)
		return exitFailure
	}
	return write(stdout, stderr, preview(s))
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
