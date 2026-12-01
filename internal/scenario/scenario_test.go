package scenario

import (
	"strings"
	"testing"
)

const valid = `version: 1
target: http://127.0.0.1:8080
request:
  method: POST
  path: /orders?source=local
  headers:
    Content-Type: application/json
  body: '{"sku":"demo"}'
execution:
  request_count: 2
  concurrency: 1
  initial_delay: 100ms
  between_requests: 250ms
  limits:
    request_timeout: 2s
    overall_timeout: 10s
    max_response_bytes: 65536
verification:
  path: /state
  headers: {X-Check: sample}
state_assertions:
  - path: /order/status
    equals: pending
`

func TestValidScenarios(t *testing.T) {
	tests := []struct {
		name, input string
		check       func(*testing.T, Scenario)
	}{
		{"full", valid, func(t *testing.T, s Scenario) {
			if s.Version != 1 || s.Target != "http://127.0.0.1:8080" ||
				s.Request.Method != "POST" || s.Request.Path != "/orders?source=local" ||
				s.Request.Headers["Content-Type"] != "application/json" || s.Request.Body == nil ||
				*s.Request.Body != `{"sku":"demo"}` || s.Execution.RequestCount != 2 ||
				s.Execution.Concurrency != 1 || s.Execution.InitialDelay.String() != "100ms" ||
				s.Execution.BetweenRequests.String() != "250ms" ||
				s.Execution.Limits.RequestTimeout.String() != "2s" ||
				s.Execution.Limits.OverallTimeout.String() != "10s" ||
				s.Execution.Limits.MaxResponseBytes != 65536 || len(s.StateAssertions) != 1 ||
				s.Verification == nil || s.Verification.Path != "/state" || s.Verification.Headers["X-Check"] != "sample" ||
				s.StateAssertions[0].Path != "/order/status" || s.StateAssertions[0].Equals != "pending" {
				t.Fatal("decoded fields do not match the fixture")
			}
		}},
		{"required fields only", `version: 1
target: https://[::1]/
request: {method: GET, path: /}
execution:
  request_count: 1
  concurrency: 1
  limits: {request_timeout: 1ns, overall_timeout: 1ns, max_response_bytes: 1}
`, func(t *testing.T, s Scenario) {
			if s.Request.Body != nil || s.Request.Headers != nil || s.StateAssertions != nil ||
				s.Execution.InitialDelay != 0 || s.Execution.BetweenRequests != 0 {
				t.Fatal("unexpected values for omitted fields")
			}
		}},
		{"upper limits and empty strings", `version: 1
target: http://127.255.255.255:65535
request: {method: PATCH, path: "/space%20here?x=%3B", headers: {X-Empty: ""}, body: ""}
execution:
  request_count: 1000
  concurrency: 1
  initial_delay: 30s
  between_requests: 30s
  limits: {request_timeout: 30s, overall_timeout: 5m, max_response_bytes: 1048576}
verification: {path: /state}
state_assertions: [{path: /order/status, equals: ""}]
`, func(t *testing.T, s Scenario) {
			if s.Request.Body == nil || *s.Request.Body != "" {
				t.Fatal("explicitly empty body was lost")
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, err := Parse(strings.NewReader(tt.input))
			if err != nil {
				t.Fatal(err)
			}
			tt.check(t, s)
		})
	}
}

func TestRejectInvalidScenarios(t *testing.T) {
	tests := []struct{ name, old, new, message string }{
		{"empty", valid, "", "valid YAML mapping"},
		{"syntax", "version: 1", "version: [", "valid YAML mapping"},
		{"sequence root", valid, "[one, two]", "YAML mapping"},
		{"second document", "equals: pending", "equals: pending\n---\n{}", "exactly one"},
		{"malformed trailing document", "equals: pending", "equals: pending\n---\n[", "exactly one"},
		{"unknown root", "version: 1", "version: 1\nunknown_secret: secret_value", "unknown field"},
		{"unknown request field", "method: POST", "method: POST\n  unknown_secret: secret_value", "unknown field"},
		{"unknown limit", "max_response_bytes: 65536", "max_response_bytes: 65536\n    unknown_secret: secret_value", "unknown field"},
		{"unknown assertion field", "equals: pending", "equals: pending\n    unknown_secret: secret_value", "unknown field"},
		{"duplicate root key", "version: 1", "version: 1\n'version': 1", "duplicate"},
		{"duplicate nested key", "method: POST", "method: POST\n  method: GET", "duplicate"},
		{"unsupported version", "version: 1", "version: 2", "version must be 1"},
		{"missing version", "version: 1\n", "", "version must be 1"},
		{"string version", "version: 1", "version: '1'", "decimal integer"},
		{"hex integer", "request_count: 2", "request_count: 0x2", "decimal integer"},
		{"float integer", "request_count: 2", "request_count: 2.0", "expected a string or decimal integer"},
		{"overflow", "request_count: 2", "request_count: 9999999999999999999999999999", "expected a string or decimal integer"},
		{"boolean method", "method: POST", "method: true", "expected a string or decimal integer"},
		{"unsupported method", "method: POST", "method: CONNECT", "request.method"},
		{"void method", "method: POST", "method: ''", "request.method"},
		{"null body", `body: '{"sku":"demo"}'`, "body: null", "expected a string or decimal integer"},
		{"mapping body", `body: '{"sku":"demo"}'`, "body: {sku: demo}", "expected a string"},
		{"numeric header", "Content-Type: application/json", "Content-Type: 123", "expected a string"},
		{"nonstring header key", "Content-Type: application/json", "123: application/json", "mapping keys"},
		{"header casing duplicate", "Content-Type: application/json", "Content-Type: application/json\n    content-type: text/plain", "case-insensitive duplicate"},
		{"invalid header name", "Content-Type: application/json", "Content Type: application/json", "invalid HTTP header name"},
		{"header injection", "Content-Type: application/json", `Content-Type: "text/plain\r\nInjected: secret_value"`, "invalid HTTP header value"},
		{"host override", "Content-Type: application/json", "hOSt: example.org", "reserved HTTP header"},
		{"framing override", "Content-Type: application/json", "Transfer-Encoding: chunked", "reserved HTTP header"},
		{"proxy header", "Content-Type: application/json", "Proxy-Authorization: secret_value", "reserved proxy header"},
		{"anchor and alias", "method: POST\n  path: /orders?source=local", "method: &ref POST\n  path: *ref", "aliases, anchors"},
		{"anchor alone", "method: POST", "method: &ref POST", "aliases, anchors"},
		{"explicit type tag", "method: POST", "method: !!str POST", "explicit type tags"},
		{"merge key", "method: POST", "method: POST\n  <<: {path: /}", "merge keys"},
		{"no execution", "\nexecution:", "\nunknown_secret:", "unknown field"},
		{"missing count", "  request_count: 2\n", "", "request_count"},
		{"too many requests", "request_count: 2", "request_count: 1001", "request_count"},
		{"zero concurrency", "concurrency: 1", "concurrency: 0", "concurrency"},
		{"concurrency exceeds count", "concurrency: 1", "concurrency: 3", "concurrency"},
		{"concurrency exceeds cap", "request_count: 2\n  concurrency: 1", "request_count: 100\n  concurrency: 33", "concurrency"},
		{"negative delay", "initial_delay: 100ms", "initial_delay: -1ms", "initial_delay"},
		{"excessive delay", "between_requests: 250ms", "between_requests: 31s", "between_requests"},
		{"delay consumes budget", "initial_delay: 100ms", "initial_delay: 10s", "overall_timeout"},
		{"interval consumes budget", "between_requests: 250ms", "between_requests: 10s", "overall_timeout"},
		{"malformed duration", "request_timeout: 2s", "request_timeout: secret_value", "expected a Go duration"},
		{"zero timeout", "request_timeout: 2s", "request_timeout: '0'", "request_timeout"},
		{"excessive request timeout", "request_timeout: 2s", "request_timeout: 31s", "request_timeout"},
		{"inverted timeouts", "overall_timeout: 10s", "overall_timeout: 1s", "overall_timeout"},
		{"excessive overall timeout", "overall_timeout: 10s", "overall_timeout: 301s", "overall_timeout"},
		{"missing response limit", "    max_response_bytes: 65536\n", "", "max_response_bytes"},
		{"excessive response limit", "max_response_bytes: 65536", "max_response_bytes: 1048577", "max_response_bytes"},
		{"implicit null", "equals: pending", "equals:", "explicit null"},
		{"missing assertion expected value", "    equals: pending\n", "", "requires path and equals"},
		{"invalid assertion path", "path: /order/status", "path: ' '", "invalid JSON Pointer"},
		{"deep nesting", "equals: pending", "equals: " + strings.Repeat("[", 17) + "value" + strings.Repeat("]", 17), "nesting"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input := strings.Replace(valid, tt.old, tt.new, 1)
			_, err := Parse(strings.NewReader(input))
			if err == nil || !strings.Contains(err.Error(), tt.message) {
				t.Fatalf("expected error containing %q, got %v", tt.message, err)
			}
			if strings.Contains(err.Error(), "secret_value") || strings.Contains(err.Error(), "unknown_secret") {
				t.Fatalf("diagnostic leaked scenario content: %v", err)
			}
		})
	}
}

func TestInputSize(t *testing.T) {
	for _, tt := range []struct {
		name string
		size int
		ok   bool
	}{
		{"exact limit", MaxBytes, true},
		{"one byte over", MaxBytes + 1, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			input := valid + "#" + strings.Repeat("x", tt.size-len(valid)-1)
			_, err := Parse(strings.NewReader(input))
			if tt.ok && err != nil {
				t.Fatal(err)
			}
			if !tt.ok && (err == nil || !strings.Contains(err.Error(), "exceeds")) {
				t.Fatalf("expected size error, got %v", err)
			}
		})
	}
}

func TestLoopbackTargets(t *testing.T) {
	tests := []struct {
		name, target string
		ok           bool
	}{
		{"IPv4", "http://127.0.0.1", true},
		{"other address in 127/8", "http://127.5.6.7:8888", true},
		{"IPv6", "https://[::1]:443", true},
		{"expanded IPv6", "http://[0:0:0:0:0:0:0:1]/", true},
		{"public DNS", "http://example.org", false},
		{"localhost", "http://localhost", false},
		{"suffix", "http://127.0.0.1.example.org", false},
		{"trailing DNS dot", "http://127.0.0.1.", false},
		{"public IP", "http://8.8.8.8", false},
		{"private IP", "http://192.168.0.1", false},
		{"unspecified IPv4", "http://0.0.0.0", false},
		{"unspecified IPv6", "http://[::]", false},
		{"mapped IPv6", "http://[::ffff:127.0.0.1]", false},
		{"zone", "http://[::1%25lo0]", false},
		{"short IPv4", "http://127.1", false},
		{"single integer IPv4", "http://2130706433", false},
		{"hex IPv4", "http://0x7f.0.0.1", false},
		{"octal IPv4", "http://0177.0.0.1", false},
		{"encoded IPv4", "http://%31%32%37.0.0.1", false},
		{"unbracketed IPv6", "http://::1", false},
		{"bracketed IPv4", "http://[127.0.0.1]", false},
		{"empty port", "http://127.0.0.1:", false},
		{"zero port", "http://127.0.0.1:0", false},
		{"leading zero port", "http://127.0.0.1:080", false},
		{"overflow port", "http://127.0.0.1:65536", false},
		{"opaque URL", "http:127.0.0.1", false},
		{"relative URL", "//127.0.0.1", false},
		{"unsafe scheme", "file://127.0.0.1", false},
		{"userinfo", "http://user:secret_value@127.0.0.1", false},
		{"disguised external authority", "http://127.0.0.1@example.org", false},
		{"backslash", `http://127.0.0.1\@example.org`, false},
		{"authority with path", "http://127.0.0.1/admin", false},
		{"encoded slash", "http://127.0.0.1/%2F", false},
		{"authority with query", "http://127.0.0.1/?secret_value=1", false},
		{"empty query", "http://127.0.0.1?", false},
		{"fragment", "http://127.0.0.1#secret_value", false},
		{"empty fragment", "http://127.0.0.1#", false},
		{"trailing whitespace", "http://127.0.0.1 ", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input := strings.Replace(valid, "http://127.0.0.1:8080", "'"+tt.target+"'", 1)
			_, err := Parse(strings.NewReader(input))
			if (err == nil) != tt.ok {
				t.Fatalf("expected acceptance %t, got %v", tt.ok, err)
			}
			if err != nil && (!strings.Contains(err.Error(), "literal loopback") || strings.Contains(err.Error(), "secret_value")) {
				t.Fatalf("unexpected target error: %v", err)
			}
		})
	}
}

func TestRejectUnsafePaths(t *testing.T) {
	tests := []struct{ name, path string }{
		{"absolute", "http://example.org/"},
		{"relative", "orders"},
		{"network-path reference", "//example.org/"},
		{"encoded double slash", "/%2Fexample.org"},
		{"raw backslash", `/\example.org`},
		{"encoded backslash", "/%5cexample.org"},
		{"encoded newline", "/%0aorders"},
		{"fragment", "/orders#fragment"},
		{"space", "/two words"},
		{"bad path escape", "/bad%"},
		{"bad query escape", "/orders?x=%ZZ"},
		{"unescaped query separator", "/orders?x=1;y=2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input := strings.Replace(valid, "/orders?source=local", "'"+tt.path+"'", 1)
			_, err := Parse(strings.NewReader(input))
			if err == nil || !strings.Contains(err.Error(), "request.path") {
				t.Fatalf("expected request path error, got %v", err)
			}
		})
	}
}
