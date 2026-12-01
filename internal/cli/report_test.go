package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orivstelq/faultline/internal/report"
)

func jsonCommand(t *testing.T, ctx context.Context, want int, args ...string) ([]byte, report.Report) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := RunContext(ctx, args, &stdout, &stderr)
	var r report.Report
	if code != want || stderr.Len() != 0 || json.Unmarshal(stdout.Bytes(), &r) != nil || r.ExitCode != code {
		t.Fatalf("exit %d, stderr %q, stdout %s", code, &stderr, &stdout)
	}
	if strings.Contains(stdout.String(), "private-") {
		t.Fatal("report exposed sensitive data")
	}
	return stdout.Bytes(), r
}

func editScenario(t *testing.T, path string, edit func(string) string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(edit(string(data))), 0o600); err != nil {
		t.Fatal(err)
	}
}

func reportDestination(t *testing.T, scenario, name string) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(filepath.Dir(scenario))
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, name)
}

func TestPlanAndReplay(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method == "GET" {
			fmt.Fprint(w, `{"private-assertion-key":"private-assertion-value"}`)
		} else {
			w.WriteHeader(201)
		}
	}))
	defer server.Close()
	path := scenarioFile(t, server.URL, true)
	editScenario(t, path, func(s string) string {
		return strings.Replace(s, "  concurrency: 1", "  concurrency: 2\n  schedule: {seed: 18446744073709551615, max_jitter: 5ns}", 1)
	})
	output := reportDestination(t, path, "plan.json")
	args := []string{"plan", path}
	if runtime.GOOS != "windows" {
		args = append(args, "--report", output)
	}
	data, planned := jsonCommand(t, context.Background(), 0, args...)
	if runtime.GOOS == "windows" {
		if err := os.WriteFile(output, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if requests.Load() != 0 || planned.Outcome != "planned" || planned.Counts.Attempted != 0 ||
		planned.Plan.Seed == nil || *planned.Plan.Seed != "18446744073709551615" ||
		!bytes.Contains(data, []byte(`"delay_ns":`)) || planned.Verification.Assertions[0].Outcome != "not_evaluated" {
		t.Fatalf("unexpected plan: %s, requests: %d", data, requests.Load())
	}
	_, replay := jsonCommand(t, context.Background(), 0, "replay", path, "--from", output, "--format", "json")
	if !reflect.DeepEqual(planned.Plan, replay.Plan) || requests.Load() != 3 {
		t.Fatal("replay did not execute the regenerated plan")
	}
	for _, delivery := range replay.Deliveries {
		if delivery.Duration <= 0 || delivery.Duration != delivery.CompletionOffset-delivery.DispatchOffset {
			t.Fatal("invalid nanosecond timing")
		}
	}
	editScenario(t, path, func(s string) string { return strings.Replace(s, "5ns", "6ns", 1) })
	var out, stderr bytes.Buffer
	if code := Run([]string{"replay", path, "--from", output}, &out, &stderr); code != 1 ||
		out.Len() != 0 || !strings.Contains(stderr.String(), "planning inputs") || requests.Load() != 3 {
		t.Fatalf("mismatched replay: code %d, stderr %q", code, &stderr)
	}
}

func TestJSONAssertionsAndStatusMismatch(t *testing.T) {
	var matching atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			w.WriteHeader(503)
			fmt.Fprint(w, "private-delivery-response-body")
		} else if matching.Load() {
			fmt.Fprint(w, `{"private-assertion-key":"private-assertion-value","private-mismatch-key":true,"private-missing-key":null}`)
		} else {
			fmt.Fprint(w, `{"private-assertion-key":"private-assertion-value","private-mismatch-key":"private-observed-value"}`)
		}
	}))
	defer server.Close()
	path := scenarioFile(t, server.URL, true)
	editScenario(t, path, func(s string) string {
		return s + "  - {path: /private-mismatch-key, equals: true}\n  - {path: /private-missing-key, equals: null}\n"
	})
	_, r := jsonCommand(t, context.Background(), 1, "run", path, "--format", "json")
	want := []report.Assertion{{ID: 1, Outcome: "matched"}, {ID: 2, Outcome: "mismatch"}, {ID: 3, Outcome: "missing"}}
	if !reflect.DeepEqual(r.Verification.Assertions, want) || r.Verification.Reason != "missing_evidence" {
		t.Fatalf("incorrect assertion results: %+v", r.Verification)
	}
	editScenario(t, path, func(s string) string {
		return strings.Replace(s, "request:\n", "request:\n  expected_statuses: [200, 201]\n", 1)
	})
	matching.Store(true)
	_, r = jsonCommand(t, context.Background(), 3, "run", path, "--format", "json")
	if r.Verification.Verdict != "FAIL" || r.Verification.Reason != "delivery_status_mismatch" ||
		r.Counts.StatusMismatches != 2 || r.Counts.Assertions.Matched != 3 {
		t.Fatalf("matching state masked a delivery mismatch: %+v", r)
	}
}

func TestJSONPartialAndCanceled(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", "/private-redirect?token=private-query-secret")
		w.WriteHeader(307)
	}))
	defer server.Close()
	path := scenarioFile(t, server.URL, true)
	_, partial := jsonCommand(t, context.Background(), 1, "run", path, "--format", "json")
	if partial.Outcome != "failed" || partial.Counts.Attempted != 1 || partial.Counts.HeadersReceived != 1 ||
		partial.Counts.ReadsCompleted != 0 || partial.Deliveries[1].Attempted || partial.Verification.Assertions[0].Outcome != "not_evaluated" {
		t.Fatalf("bad partial result: %+v", partial)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	output := reportDestination(t, path, "cancel.json")
	args := []string{"run", path, "--format", "json"}
	if runtime.GOOS != "windows" {
		args = append(args, "--report", output)
	}
	data, canceled := jsonCommand(t, ctx, 130, args...)
	if canceled.Outcome != "canceled" || canceled.Counts.Attempted != 0 {
		t.Fatalf("bad canceled result: %+v", canceled)
	}
	if runtime.GOOS != "windows" {
		saved, err := os.ReadFile(output)
		if err != nil || !bytes.Equal(saved, data) {
			t.Fatalf("could not read saved canceled result: %v", err)
		}
	}
}

type shortWriter struct{}

func (shortWriter) Write([]byte) (int, error) { return 0, nil }

func TestJSONOutputFailureStillPublishesFile(t *testing.T) {
	path := scenarioFile(t, "http://127.0.0.1:1", false)
	output := reportDestination(t, path, "saved.json")
	var stderr bytes.Buffer
	if runtime.GOOS == "windows" {
		code := Run([]string{"plan", path, "--report", output}, io.Discard, &stderr)
		if code != 1 || !strings.Contains(stderr.String(), "unsupported on Windows") {
			t.Fatalf("unsafe publication was not refused: %d, %s", code, &stderr)
		}
		if _, err := os.Lstat(output); !os.IsNotExist(err) {
			t.Fatal("publication created a file")
		}
		return
	}
	if code := Run([]string{"plan", path, "--report", output}, shortWriter{}, &stderr); code != 1 ||
		!strings.Contains(stderr.String(), "could not write output") {
		t.Fatalf("exit %d, stderr %q", code, &stderr)
	}
	data, err := os.ReadFile(output)
	if err != nil || !json.Valid(data) {
		t.Fatalf("expected valid saved report: %v", err)
	}
	if code := Run([]string{"plan", path, "--report", output}, io.Discard, io.Discard); code != 1 {
		t.Fatalf("overwriting report returned %d", code)
	}
}

func TestInFlightCancellationReport(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		cancel()
		select {
		case <-r.Context().Done():
		case <-time.After(time.Second):
			t.Error("transport did not cancel the in-flight request")
		}
	}))
	defer server.Close()
	path := scenarioFile(t, server.URL, true)
	_, r := jsonCommand(t, ctx, 130, "run", path, "--format", "json")
	if r.Outcome != "canceled" || r.Counts.Attempted != 1 || r.Deliveries[0].Error != "canceled" ||
		r.Deliveries[1].Attempted || r.Verification.Verdict != "INCONCLUSIVE" {
		t.Fatalf("bad in-flight cancellation: %+v", r)
	}
}
