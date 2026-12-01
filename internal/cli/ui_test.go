package cli

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"
)

func TestUIArguments(t *testing.T) {
	for _, tt := range []struct {
		args []string
		code int
		text string
	}{
		{[]string{"help", "ui"}, 0, "faultline ui"},
		{[]string{"ui", "--help"}, 0, "read-only"},
		{[]string{"ui", "--port", "65536"}, 2, "Usage:"},
		{[]string{"ui", "--unknown"}, 2, "Usage:"},
		{[]string{"ui", "report.json"}, 2, "Usage:"},
		{[]string{"ui", "--report", "private-file-path"}, 1, "could not load initial report"},
	} {
		var out, diagnostics bytes.Buffer
		code := Run(tt.args, &out, &diagnostics)
		combined := out.String() + diagnostics.String()
		if code != tt.code || !strings.Contains(combined, tt.text) || strings.Contains(combined, "private-file-path") {
			t.Fatalf("args %v: exit %d, output %q", tt.args, code, combined)
		}
	}
}

func TestUIStartupInstructions(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var out bytes.Buffer
	code := RunContext(ctx, []string{"ui", "--port", "0"}, &out, io.Discard)
	if code != 0 || !strings.Contains(out.String(), "http://127.0.0.1:") || !strings.Contains(out.String(), "Ctrl+C") {
		t.Fatalf("exit %d, output %q", code, out.String())
	}
}
