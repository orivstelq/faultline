package execute

import (
	"bytes"
	"context"
	"net/http"
	"net/url"
	"time"

	"github.com/orivstelq/faultline/internal/scenario"
)

type Verdict string

const (
	Pass         Verdict = "PASS"
	Fail         Verdict = "FAIL"
	Inconclusive Verdict = "INCONCLUSIVE"
	NotEvaluated Verdict = "NOT_EVALUATED"
)

type VerificationResult struct {
	Verdict Verdict
	Reason  string
	Response
	Matched, Mismatched, Missing int
}

func verify(parent, runCtx context.Context, transport *http.Transport, origin url.URL, s scenario.Scenario) VerificationResult {
	ctx, cancel := context.WithTimeout(runCtx, time.Duration(s.Execution.Limits.RequestTimeout))
	defer cancel()

	result := VerificationResult{Verdict: Inconclusive}
	if result.Reason = verificationTimeout(parent, runCtx, ctx); result.Reason != "" {
		return result
	}

	settings := s.Verification
	var evidence bytes.Buffer
	result.Response, result.Reason = exchange(ctx, transport, http.MethodGet,
		sameOriginURL(origin, string(settings.Path)), configuredHeaders(settings.Headers), "",
		int64(s.Execution.Limits.MaxResponseBytes), &evidence)
	if reason := verificationTimeout(parent, runCtx, ctx); reason != "" {
		result.Reason = reason
	}
	if result.Reason != "" {
		return result
	}
	if result.Status < 200 || result.Status >= 300 {
		result.Reason = "verification_http_status"
		return result
	}

	document, valid := parseEvidence(ctx, evidence.Bytes())
	if valid {
		for _, assertion := range s.StateAssertions {
			if ctx.Err() != nil {
				break
			}
			tokens, _ := scenario.PointerTokens(assertion.Path)
			actual, found := resolvePointer(document, tokens)
			switch {
			case !found:
				result.Missing++
			case scalarEqual(assertion.Equals, actual):
				result.Matched++
			default:
				result.Mismatched++
			}
		}
	}
	if result.Reason = verificationTimeout(parent, runCtx, ctx); result.Reason != "" {
		return result
	}
	switch {
	case !valid:
		result.Reason = "invalid_json"
	case result.Missing > 0:
		result.Reason = "missing_evidence"
	case result.Mismatched > 0:
		result.Verdict = Fail
	default:
		result.Verdict = Pass
	}
	return result
}

func verificationTimeout(parent, runCtx, requestCtx context.Context) string {
	switch {
	case parent.Err() == context.Canceled:
		return "canceled"
	case runCtx.Err() != nil:
		return "overall_timeout"
	case requestCtx.Err() != nil:
		return "request_timeout"
	default:
		return ""
	}
}
