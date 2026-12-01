package scenario

import (
	"strings"
	"testing"
)

func TestScheduleConfig(t *testing.T) {
	tests := []struct {
		name, request, execution, reason string
		withoutAssertions                bool
	}{
		{"bounded workers and fixed delays", "", "  concurrency: 2\n  schedule: {delays: [0s, 5ms]}\n", "", false},
		{"distinct bodies and max seed", "  event_bodies: ['private-one', 'private-two']\n", "  concurrency: 2\n  schedule: {order: shuffle, seed: 18446744073709551615}\n", "", false},
		{"conditions", "", "  concurrency: 2\n  require_overlap: true\n  dispatch_window: 25ms\n", "", false},
		{"condition without assertions", "", "  concurrency: 2\n  require_overlap: true\n", "require state assertions", true},
		{"overlap with one worker", "", "  concurrency: 1\n  require_overlap: true\n", "at least two workers", false},
		{"zero window", "", "  concurrency: 2\n  dispatch_window: 0s\n", "positive", false},
		{"window exceeds budget", "", "  concurrency: 2\n  dispatch_window: 11s\n", "at most overall_timeout", false},
		{"quoted boolean", "", "  concurrency: 2\n  require_overlap: 'true'\n", "must be a boolean", false},
		{"YAML coercion", "", "  concurrency: 2\n  require_overlap: yes\n", "must be a boolean", false},
		{"bodies conflict", "  body: private-one\n  event_bodies: ['private-one', 'private-two']\n", "  concurrency: 2\n", "mutually exclusive", false},
		{"short body list", "  event_bodies: ['private-one']\n", "  concurrency: 2\n", "exactly request_count", false},
		{"empty body list", "  event_bodies: []\n", "  concurrency: 2\n", "exactly request_count", false},
		{"non-string body", "  event_bodies: [42, 'private-two']\n", "  concurrency: 2\n", "expected a string", false},
		{"shuffle repeated body", "  body: private-value\n", "  concurrency: 2\n  schedule: {order: shuffle, seed: 1}\n", "requires at least two", false},
		{"invalid order", "", "  concurrency: 2\n  schedule: {order: private-order}\n", "listed or shuffle", false},
		{"missing seed", "", "  concurrency: 2\n  schedule: {max_jitter: 5ms}\n", "seed is required", false},
		{"unused seed", "", "  concurrency: 2\n  schedule: {seed: 1}\n", "only valid with either", false},
		{"negative seed", "", "  concurrency: 2\n  schedule: {max_jitter: 5ms, seed: -1}\n", "unsigned decimal", false},
		{"conflicting delay settings", "", "  concurrency: 2\n  schedule: {max_jitter: 5ms, seed: 1, delays: [0s, 1ms]}\n", "mutually exclusive", false},
		{"short delays", "", "  concurrency: 2\n  schedule: {delays: [3ms]}\n", "exactly request_count", false},
		{"negative delay", "", "  concurrency: 2\n  schedule: {delays: [0s, -1ms]}\n", "between 0s", false},
		{"delay exceeds budget", "", "  concurrency: 2\n  schedule: {delays: [10s, 0s]}\n", "less than overall_timeout", false},
		{"zero jitter", "", "  concurrency: 2\n  schedule: {max_jitter: 0s, seed: 0}\n", "positive", false},
		{"unknown schedule field", "", "  concurrency: 2\n  schedule: {private-field: 9}\n", "unknown field", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input := strings.Replace(valid, "  body: '{\"sku\":\"demo\"}'\n", tt.request, 1)
			input = strings.Replace(input, "  concurrency: 1\n", tt.execution, 1)
			if tt.withoutAssertions {
				input, _, _ = strings.Cut(input, "verification:")
			}
			_, err := Parse(strings.NewReader(input))
			if tt.reason == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tt.reason) || strings.Contains(err.Error(), "private-") {
				t.Fatalf("expected sanitized error containing %q, got %v", tt.reason, err)
			}
		})
	}
}
