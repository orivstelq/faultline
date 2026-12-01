package scenario

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Validate checks the schema and target policy after decoding.
func (s Scenario) Validate() error {
	if s.Version != 1 {
		return errors.New("scenario version must be 1")
	}
	if !loopbackTarget(string(s.Target)) {
		return errors.New("target must be an HTTP or HTTPS origin with a literal loopback IP")
	}
	switch s.Request.Method {
	case "GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS":
	default:
		return errors.New("request.method must be GET, HEAD, POST, PUT, PATCH, DELETE, or OPTIONS")
	}
	if !originPath(string(s.Request.Path)) {
		return errors.New("request.path must be an origin-relative path with an optional valid query")
	}
	if err := validateHeaders("request.headers", s.Request.Headers); err != nil {
		return err
	}
	if s.Request.ExpectedStatuses != nil && len(s.Request.ExpectedStatuses) == 0 {
		return errors.New("request.expected_statuses must be nonempty when specified")
	}
	statuses := make(map[decimal]bool)
	for _, status := range s.Request.ExpectedStatuses {
		if status < 200 || status > 599 || statuses[status] {
			return errors.New("request.expected_statuses must contain unique HTTP statuses from 200 through 599")
		}
		switch status {
		case 300, 301, 302, 303, 305, 307, 308:
			return errors.New("request.expected_statuses cannot include rejected redirects")
		}
		statuses[status] = true
	}
	if err := s.Execution.validate(); err != nil {
		return err
	}
	if s.Request.EventBodies != nil {
		if s.Request.Body != nil {
			return errors.New("request.body and request.event_bodies are mutually exclusive")
		}
		if len(s.Request.EventBodies) != int(s.Execution.RequestCount) {
			return errors.New("request.event_bodies must have exactly request_count entries")
		}
	}
	if err := s.Execution.validateSchedule(len(s.Request.EventBodies)); err != nil {
		return err
	}
	if s.Verification == nil {
		if len(s.StateAssertions) != 0 {
			return errors.New("state_assertions require verification settings")
		}
		if s.Execution.RequireOverlap || s.Execution.DispatchWindow != nil {
			return errors.New("execution concurrency conditions require state assertions")
		}
		return nil
	}
	if len(s.StateAssertions) == 0 {
		return errors.New("verification requires at least one state assertion")
	}
	if !originPath(string(s.Verification.Path)) {
		return errors.New("verification.path must be an origin-relative path with an optional valid query")
	}
	if err := validateHeaders("verification.headers", s.Verification.Headers); err != nil {
		return err
	}
	seen := make(map[string]struct{}, len(s.StateAssertions))
	for i, assertion := range s.StateAssertions {
		if _, ok := PointerTokens(assertion.Path); !ok {
			return fmt.Errorf("state assertion %d has an invalid JSON Pointer", i+1)
		}
		if _, exists := seen[assertion.Path]; exists {
			return fmt.Errorf("state assertion %d repeats a JSON Pointer", i+1)
		}
		if !validAssertionScalar(assertion.Equals) {
			return fmt.Errorf("state assertion %d has an invalid equals value", i+1)
		}
		seen[assertion.Path] = struct{}{}
	}
	return nil
}

func loopbackTarget(raw string) bool {
	if !visibleASCII(raw) || strings.ContainsAny(raw, "#?\\") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") ||
		u.Opaque != "" || u.User != nil || (u.EscapedPath() != "" && u.EscapedPath() != "/") {
		return false
	}
	host := u.Hostname()
	ip, err := netip.ParseAddr(host)
	if err != nil || !IsLoopbackIP(ip) {
		return false
	}

	authority := host
	if ip.Is6() {
		authority = "[" + host + "]"
	}
	if port := u.Port(); port != "" {
		value, err := strconv.Atoi(port)
		if err != nil || value < 1 || value > 65535 || strconv.Itoa(value) != port {
			return false
		}
		authority = net.JoinHostPort(host, port)
	}
	return u.Host == authority
}

func originPath(raw string) bool {
	if !strings.HasPrefix(raw, "/") || !visibleASCII(raw) || strings.ContainsAny(raw, "#\\") {
		return false
	}
	u, err := url.ParseRequestURI(raw)
	if err != nil || u.RequestURI() != raw || strings.HasPrefix(u.Path, "//") || strings.ContainsRune(u.Path, '\\') {
		return false
	}
	for i := 0; i < len(u.Path); i++ {
		if u.Path[i] < ' ' || u.Path[i] == 0x7f {
			return false
		}
	}
	_, err = url.ParseQuery(u.RawQuery)
	return err == nil
}

func visibleASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] <= ' ' || s[i] >= 0x7f {
			return false
		}
	}
	return true
}

func validateHeaders(field string, headers Headers) error {
	seen := make(map[string]struct{}, len(headers))
	for name, value := range headers {
		if name == "" {
			return fmt.Errorf("%s contains an invalid HTTP header name", field)
		}
		for _, c := range name {
			if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
				(c >= '0' && c <= '9') || strings.ContainsRune("!#$%&'*+-.^`_|~", c) {
				continue
			}
			return fmt.Errorf("%s contains an invalid HTTP header name", field)
		}
		folded := strings.ToLower(name)
		if _, exists := seen[folded]; exists {
			return fmt.Errorf("%s contains a case-insensitive duplicate", field)
		}
		seen[folded] = struct{}{}
		switch folded {
		case "host", "content-length", "connection", "keep-alive", "transfer-encoding", "te", "trailer", "upgrade":
			return fmt.Errorf("%s contains a reserved HTTP header", field)
		}
		if strings.HasPrefix(folded, "proxy-") {
			return fmt.Errorf("%s contains a reserved proxy header", field)
		}
		for i := 0; i < len(value); i++ {
			if (value[i] < ' ' && value[i] != '\t') || value[i] == 0x7f {
				return fmt.Errorf("%s contains an invalid HTTP header value", field)
			}
		}
	}
	return nil
}

func (e Execution) validate() error {
	switch {
	case e.RequestCount < 1 || e.RequestCount > 1000:
		return errors.New("execution.request_count must be between 1 and 1000")
	case e.Concurrency < 1 || e.Concurrency > 32 || e.Concurrency > e.RequestCount:
		return errors.New("execution.concurrency must be between 1 and 32 and at most request_count")
	case e.InitialDelay < 0 || e.InitialDelay > duration(30*time.Second):
		return errors.New("execution.initial_delay must be between 0s and 30s")
	case e.BetweenRequests < 0 || e.BetweenRequests > duration(30*time.Second):
		return errors.New("execution.between_requests must be between 0s and 30s")
	case e.Limits.RequestTimeout <= 0 || e.Limits.RequestTimeout > duration(30*time.Second):
		return errors.New("execution.limits.request_timeout must be greater than 0s and at most 30s")
	case e.Limits.OverallTimeout < e.Limits.RequestTimeout || e.Limits.OverallTimeout > duration(5*time.Minute):
		return errors.New("execution.limits.overall_timeout must be at least request_timeout and at most 5m")
	case e.InitialDelay >= e.Limits.OverallTimeout ||
		(e.RequestCount > e.Concurrency && e.BetweenRequests >= e.Limits.OverallTimeout):
		return errors.New("execution delays before scheduled requests must be less than overall_timeout")
	case e.Limits.MaxResponseBytes < 1 || e.Limits.MaxResponseBytes > 1024*1024:
		return errors.New("execution.limits.max_response_bytes must be between 1 and 1048576")
	case (e.RequireOverlap || e.DispatchWindow != nil) && e.Concurrency == 1:
		return errors.New("execution concurrency conditions require at least two workers")
	case e.DispatchWindow != nil && (*e.DispatchWindow <= 0 || *e.DispatchWindow > e.Limits.OverallTimeout):
		return errors.New("execution.dispatch_window must be positive and at most overall_timeout")
	}
	return nil
}

// IsLoopbackIP applies the same literal IP policy to origins and dial addresses.
func IsLoopbackIP(ip netip.Addr) bool {
	return ip.IsLoopback() && ip.Zone() == "" && !ip.Is4In6()
}
