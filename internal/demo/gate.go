package demo

import (
	"context"
	"sync"
	"time"
)

// pairGate holds at most one pending arrival. Only a second request for the
// same event can release it.
type pairGate struct {
	mu      sync.Mutex
	pending *arrival
}

type arrival struct {
	id       string
	released chan struct{}
	ctx      context.Context
}

func (g *pairGate) wait(parent context.Context, id string) bool {
	ctx, cancel := context.WithTimeout(parent, time.Second)
	defer cancel()

	g.mu.Lock()
	if ctx.Err() != nil {
		g.mu.Unlock()
		return false
	}
	if g.pending != nil && g.pending.ctx.Err() != nil {
		g.pending = nil
	}
	if waiting := g.pending; waiting != nil {
		if waiting.id != id {
			g.mu.Unlock()
			return false
		}
		g.pending = nil
		close(waiting.released)
		g.mu.Unlock()
		return true
	}
	waiting := &arrival{id: id, released: make(chan struct{}), ctx: ctx}
	g.pending = waiting
	g.mu.Unlock()

	select {
	case <-waiting.released:
		return ctx.Err() == nil
	case <-ctx.Done():
		g.mu.Lock()
		if g.pending == waiting {
			g.pending = nil
		}
		g.mu.Unlock()
		return false
	}
}
