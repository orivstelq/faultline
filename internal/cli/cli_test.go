package cli

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orivstelq/faultline/internal/buildinfo"
)

func scenarioFile(t *testing.T, target string, withAssertions bool) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "scenario.yaml")
	input := fmt.Sprintf(`version: 1
target: %s
request:
  method: POST
  path: /private-path?private-query-key=private-query-value
  headers:
    Authorization: Bearer private-token
    Cookie: private-cookie
    Private-Header-Name: private-header-value
  body: '{"private-body-key":"private-body-value"}'
execution:
  request_count: 2
  concurrency: 1
  limits: {request_timeout: 10s, overall_timeout: 30s, max_response_bytes: 512}
`, target)
	if withAssertions {
		input += `verification:
  path: /private-verification-path?private-verification-query=private-verification-value
  headers:
    Authorization: Bearer private-verification-token
state_assertions:
  - path: /private-assertion-key
    equals: private-assertion-value
`
	}
	if err := os.WriteFile(path, []byte(input), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestCLI(t *testing.T) {
	path := scenarioFile(t, "http://127.0.0.1:8080", true)
	unsafePath := scenarioFile(t, "http://user:private-password@127.0.0.1:8080", false)
	missingPath := filepath.Join(t.TempDir(), "missing.yaml")
	tests := []struct {
		name           string
		args           []string
		code           int
		stdout, stderr string
	}{
		{"default help", nil, 0, "Usage:", ""},
		{"help command", []string{"help"}, 0, "Usage:", ""},
		{"help flag", []string{"--help"}, 0, "Usage:", ""},
		{"run help", []string{"run", "--help"}, 0, "Deliver a versioned YAML scenario", ""},
		{"help for run", []string{"help", "run"}, 0, "Deliver a versioned YAML scenario", ""},
		{"version command", []string{"version"}, 0, "faultline " + buildinfo.Version() + "\n", ""},
		{"version flag", []string{"--version"}, 0, "faultline " + buildinfo.Version() + "\n", ""},
		{"unknown command", []string{"private-argument"}, 2, "", "invalid command"},
		{"extra version argument", []string{"version", "private-argument"}, 2, "", "invalid command"},
		{"missing scenario", []string{"run", "--dry-run"}, 2, "", "Usage:"},
		{"unknown run flag", []string{"run", path, "--private-argument"}, 2, "", "Usage:"},
		{"duplicate flag", []string{"run", path, "--dry-run", "--dry-run"}, 2, "", "Usage:"},
		{"extra scenario", []string{"run", path, "private-argument", "--dry-run"}, 2, "", "Usage:"},
		{"demo help", []string{"demo", "--help"}, 0, "Serve the synthetic order backend", ""},
		{"demo invalid mode", []string{"demo", "--mode", "private-mode"}, 2, "", "Usage:"},
		{"demo invalid port", []string{"demo", "--port", "65536"}, 2, "", "Usage:"},
		{"valid dry run", []string{"run", path, "--dry-run"}, 0, "outcome=planned exit_code=0", ""},
		{"flag before path", []string{"run", "--dry-run", path}, 0, "outcome=planned exit_code=0", ""},
		{"unsafe target", []string{"run", unsafePath, "--dry-run"}, 1, "", "literal loopback IP"},
		{"unsafe target during execution", []string{"run", unsafePath}, 1, "", "literal loopback IP"},
		{"missing file", []string{"run", missingPath, "--dry-run"}, 1, "", "could not open scenario file"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			code := Run(tt.args, &out, &errOut)
			if code != tt.code || !matchesOutput(out.String(), tt.stdout) || !matchesOutput(errOut.String(), tt.stderr) {
				t.Fatalf("exit %d, stdout %q, stderr %q", code, out.String(), errOut.String())
			}
			if strings.Contains(out.String()+errOut.String(), "private-") {
				t.Fatal("output exposed a private scenario or argument value")
			}
		})
	}
}

func matchesOutput(got, want string) bool {
	if want == "" {
		return got == ""
	}
	return strings.Contains(got, want)
}

func TestDryRunRedactsWithoutConnecting(t *testing.T) {
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	target := "http://" + listener.Addr().String()
	path := scenarioFile(t, target, true)
	var out, errOut bytes.Buffer
	code := Run([]string{"run", path, "--dry-run"}, &out, &errOut)
	if code != 0 || errOut.Len() != 0 {
		t.Fatalf("exit %d, stderr %q", code, errOut.String())
	}
	for _, want := range []string{
		"method=POST headers=3 query=redacted body=redacted", "planned=2 attempted=0",
		"concurrency=1 seed=-", "request_timeout_ns=10000000000",
		"verdict=NOT_EVALUATED configured=true assertions=1",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("preview missing %q", want)
		}
	}
	for _, secret := range []string{target, "private-", "Authorization", "Bearer", "Cookie", "Private-Header-Name"} {
		if strings.Contains(out.String(), secret) {
			t.Errorf("preview leaked %q", secret)
		}
	}

	if err := listener.SetDeadline(time.Now().Add(25 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	conn, err := listener.AcceptTCP()
	if err == nil {
		conn.Close()
		t.Fatal("dry-run connected to the target")
	}
	if netErr, ok := err.(net.Error); !ok || !netErr.Timeout() {
		t.Fatalf("expected unused listener to time out, got %v", err)
	}
}

func TestExecutionOutput(t *testing.T) {
	tests := []struct {
		name, outcome, counts, status, read, errorCode string
		code                                           int
		handler                                        http.HandlerFunc
	}{
		{"success", "completed", "attempted=2 headers_received=2", "201", "true", "-", 0,
			func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Private-Response-Header", "private-response-header-value")
				w.WriteHeader(http.StatusCreated)
				fmt.Fprint(w, "private-response-body")
			}},
		{"response body limit", "failed", "attempted=1 headers_received=1", "200", "false", "response_body_limit", 1,
			func(w http.ResponseWriter, _ *http.Request) {
				fmt.Fprint(w, "private-response-body"+strings.Repeat("x", 512))
			}},
		{"raw error", "failed", "attempted=1 headers_received=0", "-", "false", "transport_error", 1,
			func(w http.ResponseWriter, _ *http.Request) {
				conn, rw, err := w.(http.Hijacker).Hijack()
				if err != nil {
					return
				}
				defer conn.Close()
				fmt.Fprint(rw, "HTTP/1.1 private-status\r\n\r\n")
				_ = rw.Flush()
			}},
		{"canceled", "canceled", "attempted=0 headers_received=0", "-", "-", "-", 130,
			func(http.ResponseWriter, *http.Request) { t.Error("canceled run reached the target") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(tt.handler)
			defer server.Close()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tt.code == 130 {
				cancel()
			}
			var out, errOut bytes.Buffer
			code := RunContext(ctx, []string{"run", scenarioFile(t, server.URL, false)}, &out, &errOut)
			if code != tt.code || errOut.Len() != 0 {
				t.Fatalf("exit %d, stderr %q", code, errOut.String())
			}
			for _, want := range []string{"outcome=" + tt.outcome, tt.counts, "verdict=NOT_EVALUATED", fmt.Sprintf("exit_code=%d", tt.code)} {
				if !strings.Contains(out.String(), want) {
					t.Errorf("summary did not contain %q: %s", want, out.String())
				}
			}
			_, table, _ := strings.Cut(out.String(), "\n\n")
			_, data, _ := strings.Cut(table, "\n")
			first, _, _ := strings.Cut(data, "\n")
			fields := strings.Fields(first)
			if len(fields) != 13 || fields[9] != tt.status || fields[10] != tt.read || fields[12] != tt.errorCode {
				t.Errorf("unexpected delivery status row %q", first)
			}
			for _, hidden := range []string{"private-", "Private-Response-Header", "Authorization", "Cookie", "verified"} {
				if strings.Contains(out.String(), hidden) {
					t.Errorf("summary exposed %q", hidden)
				}
			}
		})
	}
}

func TestVerificationExitCodes(t *testing.T) {
	tests := []struct {
		name, evidence, outcome, verdict string
		code                             int
		cancelGet, failDelivery          bool
	}{
		{"match", `{"private-assertion-key":"private-assertion-value"}`, "completed", "PASS", 0, false, false},
		{"mismatch", `{"private-assertion-key":"private-actual-value"}`, "completed", "FAIL", 3, false, false},
		{"missing", `{}`, "completed", "INCONCLUSIVE reason=missing_evidence", 1, false, false},
		{"invalid evidence", `{"private-invalid":`, "completed", "INCONCLUSIVE reason=invalid_json", 1, false, false},
		{"incomplete delivery", "", "failed", "INCONCLUSIVE reason=delivery_incomplete", 1, false, true},
		{"canceled verification", "", "completed", "INCONCLUSIVE reason=canceled", 130, true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost {
					if tt.failDelivery {
						fmt.Fprint(w, strings.Repeat("x", 513))
					} else {
						w.WriteHeader(http.StatusServiceUnavailable)
					}
					return
				}
				if tt.failDelivery {
					t.Error("incomplete delivery unexpectedly triggered verification")
				}
				w.Header().Set("Private-State-Header", "private-header")
				if tt.cancelGet {
					cancel()
					return
				}
				fmt.Fprint(w, tt.evidence)
			}))
			defer server.Close()
			var out, errOut bytes.Buffer
			code := RunContext(ctx, []string{"run", scenarioFile(t, server.URL, true)}, &out, &errOut)
			if code != tt.code || errOut.Len() != 0 ||
				!strings.Contains(out.String(), "outcome="+tt.outcome) ||
				!strings.Contains(out.String(), "verdict="+tt.verdict) {
				t.Fatalf("expected exit %d and %s/%s, got %d, stdout %q, stderr %q",
					tt.code, tt.outcome, tt.verdict, code, out.String(), errOut.String())
			}
			for _, hidden := range []string{"private-", "Private-State-Header", "Authorization", "Bearer", server.URL} {
				if strings.Contains(out.String()+errOut.String(), hidden) {
					t.Errorf("verification output exposed %q", hidden)
				}
			}
		})
	}
}

func TestScheduledOutputRedactsBodies(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	path := scenarioFile(t, server.URL, false)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	config := strings.NewReplacer(
		`  body: '{"private-body-key":"private-body-value"}'`,
		`  event_bodies: [private-first-event, private-second-event]`,
		"  concurrency: 1\n", "  concurrency: 2\n  schedule: {order: shuffle, seed: 42}\n",
	).Replace(string(raw))
	if err := os.WriteFile(path, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		flags    []string
		want     []string
		requests int32
	}{
		{[]string{"--dry-run"}, []string{"body=redacted event_bodies=2"}, 0},
		{nil, []string{"delay_ns", "dispatch_ns", "complete_ns", "attempted=2"}, 2},
	} {
		var out, stderr bytes.Buffer
		if code := Run(append([]string{"run", path}, tt.flags...), &out, &stderr); code != 0 || stderr.Len() != 0 {
			t.Fatalf("exit %d, stderr %q", code, stderr.String())
		}
		if requests.Load() != tt.requests || strings.Contains(out.String(), "private-") {
			t.Fatal("incorrect request count or disclosure of private values")
		}
		for _, want := range append(tt.want, "seed=42") {
			if !strings.Contains(out.String(), want) {
				t.Errorf("output is missing %q", want)
			}
		}
	}
}

func TestTextPlanUsesRedactedASCIIRecords(t *testing.T) {
	path := scenarioFile(t, "http://127.0.0.1:8080", true)
	var stdout, stderr bytes.Buffer
	if code := Run([]string{"plan", path, "--format", "text"}, &stdout, &stderr); code != 0 || stderr.Len() != 0 {
		t.Fatalf("exit %d, stderr %q", code, &stderr)
	}
	text := stdout.String()
	for _, want := range []string{
		"outcome=planned exit_code=0", "planned=2 attempted=0", "verdict=NOT_EVALUATED",
		"matched=0 mismatch=0 missing=0 not_evaluated=1", "initial_delay_ns=0", "duration_ns",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("plan is missing %q", want)
		}
	}
	if strings.Contains(text, "http://") || strings.Contains(text, "private-") {
		t.Error("plan exposed scenario data")
	}
	for _, r := range text {
		if r != '\n' && (r < ' ' || r > '~') {
			t.Fatalf("non-portable character %q in plan", r)
		}
	}
}
