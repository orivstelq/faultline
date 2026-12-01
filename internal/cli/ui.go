package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"github.com/orivstelq/faultline/internal/report"
	"github.com/orivstelq/faultline/internal/ui"
)

const uiHelp = `Usage:
  faultline ui [--report FILE] [--port PORT] [--open]

Inspect JSON reports in a read-only browser UI bound to 127.0.0.1.
Use the printed URL, then choose or drop a report. Port 0 picks a free port.
Use --open to ask your system to open the printed URL. Ctrl+C stops the UI.
`

func runUI(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("ui", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	path := flags.String("report", "", "")
	port := flags.Int("port", 0, "")
	open := flags.Bool("open", false, "")
	err := flags.Parse(args)
	if errors.Is(err, flag.ErrHelp) {
		return write(stdout, stderr, uiHelp)
	}
	if err != nil || flags.NArg() != 0 || *port < 0 || *port > 65535 {
		fmt.Fprint(stderr, uiHelp)
		return exitUsage
	}

	var initial *report.Report
	var filename string
	if *path != "" {
		r, err := report.Load(ctx, *path)
		if err != nil {
			if errors.Is(err, report.ErrIncompatible) {
				return diagnostic(stderr, "unsupported report schema or planner version")
			}
			return diagnostic(stderr, "could not load initial report")
		}
		initial = &r
		filename = filepath.Base(*path)
	}

	// The listener is bound before the callback. The optional opener runs
	// alongside serving and never determines the command's exit status.
	var browserDone chan struct{}
	err = ui.Run(ctx, *port, initial, filename, func(address string) bool {
		if write(stdout, stderr, "Faultline report inspector: "+address+"\nOpen this address in a local browser. Press Ctrl+C to stop.\n") != 0 {
			return false
		}
		if *open {
			browserDone = make(chan struct{})
			go func() {
				defer close(browserDone)
				openBrowser(ctx, address, stderr)
			}()
		}
		return true
	})
	if browserDone != nil {
		<-browserDone
	}
	if err != nil {
		return diagnostic(stderr, err)
	}
	return 0
}

func openBrowser(parent context.Context, address string, stderr io.Writer) {
	ctx, cancel := context.WithTimeout(parent, 4*time.Second)
	defer cancel()
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.CommandContext(ctx, "open", address)
	case "windows":
		cmd = exec.CommandContext(ctx, "rundll32.exe", "url.dll,FileProtocolHandler", address)
	default:
		cmd = exec.CommandContext(ctx, "xdg-open", address)
	}
	err := cmd.Run()
	if err != nil && parent.Err() == nil {
		fmt.Fprintln(stderr, "faultline: could not open a browser. Use the printed address.")
	}
}
