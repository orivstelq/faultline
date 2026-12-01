package cli

import (
	"context"
	"flag"
	"fmt"
	"io"

	"github.com/orivstelq/faultline/internal/demo"
)

const demoHelp = `Usage:
  faultline demo [--mode buggy|fixed] [--port PORT]

Serve the synthetic order backend on IPv4 loopback.
Defaults to fixed mode and port 8080. Use port 0 for an available port.
`

func runDemo(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("demo", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	mode := flags.String("mode", string(demo.Fixed), "")
	port := flags.Int("port", 8080, "")
	err := flags.Parse(args)
	if err == flag.ErrHelp {
		return write(stdout, stderr, demoHelp)
	}
	if err != nil || flags.NArg() != 0 || *port < 0 || *port > 65535 ||
		(demo.Mode(*mode) != demo.Buggy && demo.Mode(*mode) != demo.Fixed) {
		fmt.Fprint(stderr, demoHelp)
		return exitUsage
	}
	err = demo.Run(ctx, demo.Mode(*mode), *port, func(origin string) bool {
		_, err := fmt.Fprintf(stdout, "Demo (%s) listening on %s\n", *mode, origin)
		return err == nil
	})
	if err != nil {
		fmt.Fprintln(stderr, "faultline:", err)
		return exitFailure
	}
	return 0
}
