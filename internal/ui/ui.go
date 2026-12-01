// Package ui serves the local, read-only Faultline report inspector.
package ui

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"html"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/orivstelq/faultline/internal/buildinfo"
	"github.com/orivstelq/faultline/internal/report"
)

//go:embed assets/index.html assets/style.css assets/app.js
var assets embed.FS

// Run binds an IPv4 loopback listener and serves until ctx is canceled.
// initial is an optional report already validated by the caller. filename is its display name.
func Run(ctx context.Context, port int, initial *report.Report, filename string, ready func(string) bool) error {
	listener, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return errors.New("could not bind report inspector on loopback")
	}
	defer listener.Close()
	host := listener.Addr().String()
	handler, err := newHandler(host, initial, filename)
	if err != nil {
		return errors.New("could not prepare report inspector")
	}
	server := &http.Server{
		Handler: handler, ReadHeaderTimeout: 2 * time.Second,
		ReadTimeout: 10 * time.Second, WriteTimeout: 15 * time.Second,
		IdleTimeout: 15 * time.Second, MaxHeaderBytes: 16 * 1024,
		ErrorLog: log.New(io.Discard, "", 0),
	}
	if !ready("http://" + host + "/") {
		return errors.New("could not announce report inspector address")
	}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	select {
	case <-done:
		return errors.New("report inspector stopped unexpectedly")
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		err := server.Shutdown(shutdown)
		if err != nil {
			_ = server.Close()
		}
		<-done
		if err != nil {
			return errors.New("report inspector graceful shutdown failed")
		}
		return nil
	}
}

type asset struct {
	body      []byte
	mediaType string
}

func newHandler(host string, initial *report.Report, filename string) (http.Handler, error) {
	files := map[string]asset{
		"/":          {mediaType: "text/html; charset=utf-8"},
		"/style.css": {mediaType: "text/css; charset=utf-8"},
		"/app.js":    {mediaType: "text/javascript; charset=utf-8"},
	}
	for path, file := range files {
		name := "assets" + path
		if path == "/" {
			name += "index.html"
		}
		body, err := assets.ReadFile(name)
		if err != nil {
			return nil, err
		}
		if path == "/" {
			body = []byte(strings.NewReplacer(
				"{{FAULTLINE_VERSION}}", html.EscapeString(buildinfo.Version()),
				"{{STARTUP_FILENAME}}", html.EscapeString(filename),
			).Replace(string(body)))
		}
		file.body = body
		files[path] = file
	}
	var initialJSON []byte
	if initial != nil {
		var err error
		initialJSON, err = json.MarshalIndent(initial, "", "  ")
		if err != nil {
			return nil, err
		}
	}

	origin := "http://" + host
	slots := make(chan struct{}, 2)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		if r.Host != host {
			http.Error(w, "invalid host", http.StatusForbidden)
			return
		}
		if supplied := r.Header.Values("Origin"); len(supplied) > 0 && (len(supplied) != 1 || supplied[0] != origin) {
			http.Error(w, "invalid origin", http.StatusForbidden)
			return
		}
		switch r.Header.Get("Sec-Fetch-Site") {
		case "", "none", "same-origin":
		default:
			http.Error(w, "cross-origin request denied", http.StatusForbidden)
			return
		}
		// Route exact, unescaped origin-form paths. No redirects or disk paths.
		path := r.URL.Path
		if r.RequestURI != path {
			http.NotFound(w, r)
			return
		}
		if path == "/api/validate" {
			if allowMethod(w, r, http.MethodPost) {
				select {
				case slots <- struct{}{}:
					defer func() { <-slots }()
					validate(w, r)
				default:
					http.Error(w, "report inspector is busy", http.StatusServiceUnavailable)
				}
			}
			return
		}
		file, exists := files[path]
		if !exists && path != "/api/report" {
			http.NotFound(w, r)
			return
		}
		if !allowMethod(w, r, http.MethodGet) {
			return
		}
		if r.ContentLength != 0 || len(r.TransferEncoding) != 0 {
			http.Error(w, "unexpected request body", http.StatusBadRequest)
			return
		}
		if path == "/api/report" {
			if initialJSON == nil {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			file = asset{body: initialJSON, mediaType: "application/json"}
		}
		h.Set("Content-Type", file.mediaType)
		_, _ = w.Write(file.body)
	}), nil
}

func allowMethod(w http.ResponseWriter, r *http.Request, method string) bool {
	if r.Method == method {
		return true
	}
	w.Header().Set("Allow", method)
	http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	return false
}

func validate(w http.ResponseWriter, r *http.Request) {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" || r.Header.Get("Content-Encoding") != "" {
		http.Error(w, "expected a JSON report", http.StatusUnsupportedMediaType)
		return
	}
	if r.ContentLength > report.MaxBytes {
		http.Error(w, "report exceeds 2 MiB", http.StatusRequestEntityTooLarge)
		return
	}
	// The extra byte lets the report reader distinguish overflow from EOF.
	r.Body = http.MaxBytesReader(w, r.Body, report.MaxBytes+1)
	value, err := report.Read(r.Context(), r.Body)
	switch {
	case errors.Is(err, report.ErrTooLarge):
		http.Error(w, "report exceeds 2 MiB", http.StatusRequestEntityTooLarge)
	case errors.Is(err, report.ErrIncompatible):
		http.Error(w, "unsupported report schema or planner version", http.StatusUnprocessableEntity)
	case err != nil:
		http.Error(w, "invalid Faultline report", http.StatusBadRequest)
	default:
		w.Header().Set("Content-Type", "application/json")
		encoder := json.NewEncoder(w)
		encoder.SetIndent("", "  ")
		_ = encoder.Encode(value)
	}
}
