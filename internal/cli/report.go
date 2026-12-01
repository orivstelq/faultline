package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"strings"

	"github.com/orivstelq/faultline/internal/execute"
	"github.com/orivstelq/faultline/internal/report"
	"github.com/orivstelq/faultline/internal/scenario"
)

func scenarioHelp(command string) string {
	switch command {
	case "run":
		return runHelp
	case "plan":
		return "Usage: faultline plan <scenario> [--format text|json] [--report FILE]\n\nCompute the schedule without connecting. Defaults to JSON output.\n"
	case "replay":
		return "Usage: faultline replay <scenario> --from REPORT [--format text|json] [--report FILE]\n\nCheck the report against the scenario's schedule before running it.\n"
	default:
		return ""
	}
}

type scenarioArgs struct {
	path, format, output, from string
	dryRun                     bool
}

func parseScenarioArgs(command string, args []string) (scenarioArgs, bool) {
	var options scenarioArgs
	for i := 0; i < len(args); i++ {
		arg := args[i]
		var value *string
		switch arg {
		case "--format":
			value = &options.format
		case "--report":
			value = &options.output
		case "--from":
			if command != "replay" {
				return options, false
			}
			value = &options.from
		case "--dry-run":
			if command != "run" || options.dryRun {
				return options, false
			}
			options.dryRun = true
		default:
			if arg == "" || strings.HasPrefix(arg, "-") || options.path != "" {
				return options, false
			}
			options.path = arg
		}
		if value != nil {
			i++
			if *value != "" || i == len(args) || args[i] == "" || strings.HasPrefix(args[i], "-") {
				return options, false
			}
			*value = args[i]
		}
	}
	if options.format == "" {
		options.format = "text"
		if command == "plan" {
			options.format = "json"
		}
	}
	return options, options.path != "" && (command != "replay" || options.from != "") &&
		(options.format == "text" || options.format == "json")
}

func runScenario(ctx context.Context, command string, args []string, stdout, stderr io.Writer) int {
	usage := scenarioHelp(command)
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		return write(stdout, stderr, usage)
	}
	options, ok := parseScenarioArgs(command, args)
	if !ok {
		fmt.Fprint(stderr, usage)
		return exitUsage
	}
	s, err := scenario.Load(options.path)
	if err != nil {
		return diagnostic(stderr, err)
	}
	var plan execute.Plan
	if command != "run" || options.dryRun {
		plan, err = execute.BuildPlan(s)
		if err != nil {
			return diagnostic(stderr, err)
		}
	}
	if command == "replay" {
		saved, err := report.Load(ctx, options.from)
		if err != nil {
			return diagnostic(stderr, err)
		}
		if !reflect.DeepEqual(saved.Plan, report.PlanMetadata(s, plan)) {
			return diagnostic(stderr, "replay report does not match scenario planning inputs")
		}
	}
	var output *report.Output
	if options.output != "" {
		output, err = report.Prepare(options.output)
		if err != nil {
			return diagnostic(stderr, err)
		}
		defer output.Close()
	}
	var r report.Report
	if command == "plan" || options.dryRun {
		r = report.Planned(s, plan)
	} else {
		result, err := execute.Run(ctx, s)
		if err != nil {
			return diagnostic(stderr, err)
		}
		r = report.New(s, result)
	}
	var payload []byte
	if options.format == "json" || output != nil {
		payload, err = json.Marshal(r)
		if err != nil {
			return diagnostic(stderr, "could not encode report")
		}
		payload = append(payload, '\n')
	}
	failed := false
	if output != nil {
		if err := output.Publish(payload); err != nil {
			diagnostic(stderr, err)
			failed = true
		}
	}
	var display string
	switch {
	case options.format == "json":
		display = string(payload)
	case options.dryRun:
		display = preview(s, r)
	default:
		display = summary(r)
	}
	if write(stdout, stderr, display) != 0 || failed {
		return exitFailure
	}
	return r.ExitCode
}

func diagnostic(stderr io.Writer, message any) int {
	fmt.Fprintln(stderr, "faultline:", message)
	return exitFailure
}
