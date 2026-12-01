// Package demo serves an isolated, in-memory order-event example.
package demo

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Mode string

const (
	Buggy     Mode = "buggy"
	Fixed     Mode = "fixed"
	RaceBuggy Mode = "race-buggy"
	RaceFixed Mode = "race-fixed"
)

const maxEventIDs = 10_000

type backend struct {
	mu    sync.Mutex
	mode  Mode
	seen  map[string]struct{}
	state state
	gate  pairGate
}

type state struct {
	Orders         uint64 `json:"orders"`
	EventsReceived uint64 `json:"events_received"`
}

func NewHandler(mode Mode) http.Handler {
	b := &backend{mode: mode, seen: make(map[string]struct{})}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /order-events", b.deliver)
	mux.HandleFunc("GET /state", b.inspect)
	return mux
}

func (b *backend) deliver(w http.ResponseWriter, r *http.Request) {
	var event struct {
		ID string `json:"event_id"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	defer r.Body.Close()
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&event); err != nil ||
		len(event.ID) > 128 || strings.TrimSpace(event.ID) == "" ||
		decoder.Decode(new(json.RawMessage)) != io.EOF {
		http.Error(w, "invalid order event", http.StatusBadRequest)
		return
	}

	status := b.accept(r.Context(), event.ID, r.Header.Get("X-Faultline-Demo-Barrier") == "2")
	w.WriteHeader(status)
}

func (b *backend) accept(ctx context.Context, id string, synchronize bool) int {
	if b.mode == RaceBuggy {
		b.mu.Lock()
		_, duplicate := b.seen[id]
		b.mu.Unlock()

		if synchronize && !b.gate.wait(ctx, id) {
			return http.StatusServiceUnavailable
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		// The earlier lookup can be stale even though both accesses use a lock.
		return b.recordChecked(id, duplicate)
	}
	if b.mode == RaceFixed && synchronize && !b.gate.wait(ctx, id) {
		return http.StatusServiceUnavailable
	}
	return b.record(id)
}

func (b *backend) record(id string) int {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.mode == Buggy {
		b.state.EventsReceived++
		b.state.Orders++
		return http.StatusCreated
	}
	_, duplicate := b.seen[id]
	return b.recordChecked(id, duplicate)
}

func (b *backend) recordChecked(id string, duplicate bool) int {
	_, stored := b.seen[id]
	switch {
	case duplicate:
		b.state.EventsReceived++
		return http.StatusOK
	case !stored && len(b.seen) >= maxEventIDs:
		return http.StatusServiceUnavailable
	default:
		b.seen[id] = struct{}{}
		b.state.EventsReceived++
		b.state.Orders++
		return http.StatusCreated
	}
}

func (b *backend) inspect(w http.ResponseWriter, _ *http.Request) {
	b.mu.Lock()
	snapshot := b.state
	b.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(snapshot)
}

// Run binds the demo to IPv4 loopback and gives active requests time to finish
// when the context is canceled.
func Run(ctx context.Context, mode Mode, port int, ready func(string) bool) error {
	listener, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return errors.New("could not bind demo on loopback")
	}
	defer listener.Close()

	if !ready("http://" + listener.Addr().String()) {
		return errors.New("could not announce demo address")
	}
	server := &http.Server{
		Handler:           NewHandler(mode),
		ReadHeaderTimeout: 2 * time.Second,
		ReadTimeout:       5 * time.Second,
		WriteTimeout:      5 * time.Second,
		IdleTimeout:       10 * time.Second,
		MaxHeaderBytes:    16 * 1024,
		ErrorLog:          log.New(io.Discard, "", 0),
	}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	select {
	case <-done:
		return errors.New("demo server stopped unexpectedly")
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		err := server.Shutdown(shutdown)
		if err != nil {
			_ = server.Close()
		}
		<-done
		if err != nil {
			return errors.New("demo graceful shutdown timed out or failed")
		}
		return nil
	}
}
