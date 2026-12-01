// Package cli implements the Faultline command line.
package cli

import (
	"context"
	"fmt"
	"io"

	"github.com/orivstelq/faultline/internal/buildinfo"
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

func write(stdout, stderr io.Writer, output string) int {
	if n, err := io.WriteString(stdout, output); err != nil || n != len(output) {
		fmt.Fprintln(stderr, "faultline: could not write output")
		return exitFailure
	}
	return 0
}
