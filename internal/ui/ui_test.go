package ui

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/orivstelq/faultline/internal/buildinfo"
	"github.com/orivstelq/faultline/internal/report"
)

const testHost = "127.0.0.1:34567"

func sampleReport(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile("../../docs/report-example.json")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestHandlerRoutesAndSecurity(t *testing.T) {
	handler, err := newHandler(testHost, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name, method, path, host, origin, site string
		code                                   int
		allow, mediaType                       string
	}{
		{name: "home", method: "GET", path: "/", code: 200, mediaType: "text/html"},
		{name: "CSS", method: "GET", path: "/style.css", code: 200, mediaType: "text/css"},
		{name: "JavaScript", method: "GET", path: "/app.js", code: 200, mediaType: "text/javascript"},
		{name: "no startup report", method: "GET", path: "/api/report", code: 204},
		{name: "canonical host only", method: "GET", path: "/", host: "localhost:34567", code: 403},
		{name: "required port", method: "GET", path: "/", host: "127.0.0.1", code: 403},
		{name: "foreign host", method: "GET", path: "/", host: "external.invalid", code: 403},
		{name: "foreign origin", method: "POST", path: "/api/validate", origin: "http://external.invalid", code: 403},
		{name: "opaque origin", method: "GET", path: "/api/report", origin: "null", code: 403},
		{name: "different port", method: "GET", path: "/api/report", site: "same-site", code: 403},
		{name: "direct navigation", method: "GET", path: "/", site: "none", code: 200},
		{name: "traversal", method: "GET", path: "/../go.mod", code: 404},
		{name: "encoded traversal", method: "GET", path: "/%2e%2e/style.css", code: 404},
		{name: "escaped path", method: "GET", path: "/%73tyle.css", code: 404},
		{name: "query", method: "GET", path: "/api/report?file=go.mod", code: 404},
		{name: "absolute form", method: "GET", path: "http://" + testHost + "/", code: 404},
		{name: "unknown filesystem endpoint", method: "GET", path: "/assets/index.html", code: 404},
		{name: "execution endpoint", method: "POST", path: "/api/run", code: 404},
		{name: "unsupported asset method", method: "HEAD", path: "/", code: 405, allow: "GET"},
		{name: "validation method", method: "GET", path: "/api/validate", code: 405, allow: "POST"},
		{name: "no preflight", method: "OPTIONS", path: "/api/validate", code: 405, allow: "POST"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest(tt.method, tt.path, nil)
			r.Host = testHost
			if tt.host != "" {
				r.Host = tt.host
			}
			if tt.origin != "" {
				r.Header.Set("Origin", tt.origin)
			}
			if tt.site != "" {
				r.Header.Set("Sec-Fetch-Site", tt.site)
			}
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			h := w.Header()
			if w.Code != tt.code || h.Get("Allow") != tt.allow {
				t.Fatalf("status %d, allow %q", w.Code, h.Get("Allow"))
			}
			if tt.mediaType != "" && (!strings.HasPrefix(h.Get("Content-Type"), tt.mediaType) || w.Body.Len() == 0) {
				t.Fatal("missing asset or wrong content type")
			}
			if csp := h.Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'none'") ||
				!strings.Contains(csp, "frame-ancestors 'none'") || strings.Contains(csp, "unsafe-") {
				t.Fatalf("unsafe content policy %q", csp)
			}
			if h.Get("Cache-Control") != "no-store" || h.Get("X-Content-Type-Options") != "nosniff" ||
				h.Get("Referrer-Policy") != "no-referrer" || h.Get("Access-Control-Allow-Origin") != "" ||
				h.Get("X-Frame-Options") != "DENY" {
				t.Fatalf("unexpected security headers: %v", h)
			}
		})
	}
}

func TestToolbarMetadataEscapesFilename(t *testing.T) {
	handler, err := newHandler(testHost, nil, `report"><script>.json`)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Host = testHost
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	body := rec.Body.String()
	if rec.Code != http.StatusOK ||
		!strings.Contains(body, `data-startup-name="report&#34;&gt;&lt;script&gt;.json"`) ||
		!strings.Contains(body, `class="mono">`+buildinfo.Version()+`</span>`) ||
		strings.Contains(body, `report"><script>`) {
		t.Fatal("toolbar metadata is missing or not escaped")
	}
}

func TestReportValidation(t *testing.T) {
	sample := sampleReport(t)
	handler, err := newHandler(testHost, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name, mediaType, encoding string
		data                      []byte
		chunked                   bool
		code                      int
	}{
		{name: "valid", mediaType: "application/json", data: sample, code: 200},
		{name: "wrong content type", mediaType: "text/plain", data: sample, code: 415},
		{name: "encoded body", mediaType: "application/json", encoding: "gzip", data: sample, code: 415},
		{name: "invalid", mediaType: "application/json", data: []byte(`{"private-marker":"<img src=x onerror=alert(1)>"}`), code: 400},
		{name: "contradictory", mediaType: "application/json", data: bytes.Replace(sample, []byte(`"verdict": "PASS"`), []byte(`"verdict": "FAIL"`), 1), code: 400},
		{name: "incompatible", mediaType: "application/json", data: bytes.Replace(sample, []byte(`"schema_version": 1`), []byte(`"schema_version": 2`), 1), code: 422},
		{name: "oversized with length", mediaType: "application/json", data: bytes.Repeat([]byte(" "), report.MaxBytes+1), code: 413},
		{name: "oversized stream", mediaType: "application/json", data: bytes.Repeat([]byte(" "), report.MaxBytes+1), chunked: true, code: 413},
		{name: "max size stream", mediaType: "application/json", data: append(bytes.Repeat([]byte(" "), report.MaxBytes-len(sample)), sample...), chunked: true, code: 200},
		{name: "valid adversarial build version", mediaType: "application/json", data: bytes.Replace(sample, []byte(`0.1.0-dev`), []byte(`</script><img src=x onerror=alert(1)>`), 1), code: 200},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var body io.Reader = bytes.NewReader(tt.data)
			if tt.chunked {
				body = io.NopCloser(body)
			}
			r := httptest.NewRequest(http.MethodPost, "/api/validate", body)
			r.Host = testHost
			r.Header.Set("Content-Type", tt.mediaType)
			r.Header.Set("Origin", "http://"+testHost)
			r.Header.Set("Content-Encoding", tt.encoding)
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != tt.code || strings.Contains(w.Body.String(), "private-marker") ||
				strings.Contains(w.Body.String(), "</script>") {
				t.Fatalf("code %d, response %q", w.Code, w.Body.String())
			}
			if w.Code == 200 && (w.Header().Get("Content-Type") != "application/json" || !json.Valid(w.Body.Bytes())) {
				t.Fatal("validated response is not JSON")
			}
			if tt.name == "valid adversarial build version" {
				var r report.Report
				if err := json.Unmarshal(w.Body.Bytes(), &r); err != nil || !strings.Contains(r.FaultlineVersion, "<img") {
					t.Fatal("adversarial data should remain inert text and survive validation")
				}
			}
		})
	}
}

func TestRunLoopbackAndShutdown(t *testing.T) {
	r, err := report.Read(context.Background(), bytes.NewReader(sampleReport(t)))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := make(chan string, 1)
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, 0, &r, "run.json", func(address string) bool {
			started <- address
			return true
		})
	}()
	var address string
	select {
	case address = <-started:
	case err := <-done:
		t.Fatal(err)
	case <-time.After(3 * time.Second):
		t.Fatal("inspector failed to start")
	}
	if !strings.HasPrefix(address, "http://127.0.0.1:") {
		t.Fatalf("unexpected listen address %s", address)
	}
	client := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	resp, err := client.Get(address + "api/report")
	if err != nil {
		t.Fatal(err)
	}
	var initial report.Report
	err = json.NewDecoder(resp.Body).Decode(&initial)
	resp.Body.Close()
	if err != nil || resp.StatusCode != 200 || initial.Verification.Verdict != r.Verification.Verdict {
		t.Fatalf("initial report HTTP %d: %v", resp.StatusCode, err)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("inspector did not shut down")
	}
	host := strings.TrimSuffix(strings.TrimPrefix(address, "http://"), "/")
	if conn, err := net.DialTimeout("tcp", host, time.Second); err == nil {
		conn.Close()
		t.Fatal("listener still open after shutdown")
	}
}

func TestOccupiedPortErrorIsSanitized(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	port := listener.Addr().(*net.TCPAddr).Port
	err = Run(context.Background(), port, nil, "", func(string) bool {
		t.Error("announced occupied port")
		return false
	})
	if fmt.Sprint(err) != "could not bind report inspector on loopback" {
		t.Fatalf("unexpected error: %v", err)
	}
}
