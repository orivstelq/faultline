package scenario

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestAssertionScalars(t *testing.T) {
	tests := []struct {
		raw  string
		want any
	}{
		{`"1"`, "1"},
		{`""`, ""},
		{`"true"`, "true"},
		{`"null"`, "null"},
		{`1`, json.Number("1")},
		{`-0.50e+3`, json.Number("-0.50e+3")},
		{`9007199254740993123456789`, json.Number("9007199254740993123456789")},
		{`1e9999999999999999999999999`, json.Number("1e9999999999999999999999999")},
		{`true`, true},
		{`false`, false},
		{`null`, nil},
	}
	for _, tt := range tests {
		t.Run(tt.raw, func(t *testing.T) {
			s, err := Parse(strings.NewReader(strings.Replace(valid, "equals: pending", "equals: "+tt.raw, 1)))
			if err != nil {
				t.Fatal(err)
			}
			if got := s.StateAssertions[0].Equals; got != tt.want {
				t.Errorf("equals is %#v (%T), want %#v (%T)", got, got, tt.want, tt.want)
			}
		})
	}
}

func TestVerificationConfigRejection(t *testing.T) {
	tests := []struct{ name, old, new, reason string }{
		{"assertions only", "verification:\n  path: /state\n  headers: {X-Check: sample}\n", "", "require verification"},
		{"endpoint only", "  - path: /order/status\n    equals: pending", "  []", "at least one state assertion"},
		{"null endpoint", "verification:\n  path: /state\n  headers: {X-Check: sample}", "verification: null", "expected a string or decimal integer"},
		{"absolute endpoint", "path: /state", "path: http://127.0.0.1:9999/private-state", "verification.path"},
		{"network-path endpoint", "path: /state", "path: //example.org/private-state", "verification.path"},
		{"encoded network-path endpoint", "path: /state", "path: /%2Fexample.org/private-state", "verification.path"},
		{"fragment endpoint", "path: /state", "path: /state#private-fragment", "verification.path"},
		{"rewritten endpoint", "path: /state", "path: /private-{state}", "verification.path"},
		{"method override", "path: /state", "path: /state\n  method: POST", "unknown field"},
		{"override host", "X-Check: sample", "Host: private-host", "verification.headers"},
		{"proxy header", "X-Check: sample", "Proxy-Authorization: private-token", "verification.headers"},
		{"duplicate folded headers", "X-Check: sample", "X-Check: sample, x-check: private-field", "case-insensitive duplicate"},
		{"injected header", "X-Check: sample", `X-Check: "first\r\nprivate-data"`, "invalid HTTP header value"},
		{"null header unchanged", "X-Check: sample", "equals: null", "expected a string or decimal integer"},
		{"legacy key", "path: /order/status", "key: private-old", "unknown field"},
		{"invalid pointer escape", "path: /order/status", "path: /private-~2", "invalid JSON Pointer"},
		{"duplicate pointer", "equals: pending", "equals: pending\n  - path: /order/status\n    equals: 1", "repeats a JSON Pointer"},
		{"array equals", "equals: pending", "equals: [private-value]", "equals requires"},
		{"mapping equals", "equals: pending", "equals: {private-key: value}", "equals requires"},
		{"YAML hex number", "equals: pending", "equals: 0x11", "equals requires"},
		{"nonfinite number", "equals: pending", "equals: .inf", "equals requires"},
		{"YAML timestamp", "equals: pending", "equals: 2020-01-01", "equals requires"},
		{"null assertion", "- path: /order/status\n    equals: pending", "- null", "expected a string or decimal integer"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse(strings.NewReader(strings.Replace(valid, tt.old, tt.new, 1)))
			if err == nil || !strings.Contains(err.Error(), tt.reason) || strings.Contains(err.Error(), "private-") {
				t.Fatalf("expected sanitized error containing %q, got %v", tt.reason, err)
			}
		})
	}
}

func TestPointerTokens(t *testing.T) {
	for _, tt := range []struct {
		pointer string
		tokens  []string
		ok      bool
	}{
		{"", nil, true},
		{"/", []string{""}, true},
		{"/a~1b/~0/~01//0", []string{"a/b", "~", "~1", "", "0"}, true},
		{"/a/%2F", []string{"a", "%2F"}, true},
		{"#/fragment", nil, false},
		{"relative", nil, false},
		{"/~2", nil, false},
		{"/~", nil, false},
	} {
		got, ok := PointerTokens(tt.pointer)
		if ok != tt.ok || !reflect.DeepEqual(got, tt.tokens) {
			t.Errorf("PointerTokens(%q) = %q, %t, want %q, %t", tt.pointer, got, ok, tt.tokens, tt.ok)
		}
	}
}
