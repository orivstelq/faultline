package report

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orivstelq/faultline/internal/buildinfo"
	"github.com/orivstelq/faultline/internal/execute"
	"github.com/orivstelq/faultline/internal/scenario"
)

func TestReportImport(t *testing.T) {
	s, err := scenario.Parse(strings.NewReader(`version: 1
target: http://127.0.0.1
request: {method: GET, path: /}
execution:
  request_count: 1
  concurrency: 1
  schedule: {seed: 18446744073709551615, max_jitter: 2ns}
  limits: {request_timeout: 1s, overall_timeout: 2s, max_response_bytes: 1}
`))
	if err != nil {
		t.Fatal(err)
	}
	p, err := execute.BuildPlan(s)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(Planned(s, p))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	otherBuild := strings.Replace(string(data), buildinfo.Version(), "9.8.7", 1)
	if _, err := decode(ctx, []byte(otherBuild)); err != nil {
		t.Fatalf("compatible versions with a different CLI build: %v", err)
	}
	if _, err := decode(ctx, data); err != nil {
		t.Fatal(err)
	}
	for _, changes := range [][2]string{
		{`"schema_version":1`, `"schema_version":2`},
		{`"planner_version":1`, `"planner_version":2`},
		{`"faultline_version":"` + buildinfo.Version() + `"`, `"faultline_version":""`},
		{`"schema_version":1`, `"schema_version":1,"\u0073chema_version":1`},
		{`"exit_code":0,`, ""},
		{`"exit_code":0`, `"Exit_code":0`},
		{`"exit_code":0`, `"exit_code":null`},
		{`"exit_code":0`, `"exit_code":0,"private-key":"private-value"`},
		{`"exit_code":0`, `"exit_code":1`},
		{`"seed":"18446744073709551615"`, `"seed":18446744073709551615`},
		{`"seed":"18446744073709551615"`, `"seed":"18446744073709551616"`},
		{`"jit`, `"\ud800`},
		{`"concurrency":1`, `"concurrency":0`},
		{`"batch":1`, `"batch":2`},
		{`"planned":1`, `"planned":0`},
		{`"attempted":false`, `"attempted":true`},
		{`"assertions":[]`, `"assertions":null`},
		{`"error_code":""`, `"error_code":[]`},
	} {
		changed := strings.Replace(string(data), changes[0], changes[1], 1)
		if changed == string(data) {
			t.Fatalf("test could not find %s", changes[0])
		}
		if _, err := decode(ctx, []byte(changed)); err == nil || strings.Contains(err.Error(), "private-") {
			t.Fatalf("unexpected import result for %s: %v", changes[1], err)
		}
	}
	for _, malformed := range []string{string(data) + "{}", strings.Repeat("[", 10) + strings.Repeat("]", 10)} {
		if _, err := decode(ctx, []byte(malformed)); err == nil {
			t.Fatal("accepted malformed JSON")
		}
	}
	path := filepath.Join(t.TempDir(), "oversized")
	if err := os.WriteFile(path, append(data, []byte(strings.Repeat(" ", MaxBytes))...), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(ctx, path); err == nil {
		t.Fatal("accepted oversized file")
	}
}

func exampleReport(t *testing.T) Report {
	t.Helper()
	// Resolve the trusted repository fixture before invoking the CLI's
	// Windows policy, which refuses raw parent components.
	path, err := filepath.Abs("../../docs/report-example.json")
	if err != nil {
		t.Fatal(err)
	}
	r, err := Load(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestPublishedExampleImports(t *testing.T) { exampleReport(t) }
