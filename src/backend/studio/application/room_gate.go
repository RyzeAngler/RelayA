package application

import (
	"context"
	"sync"
)

// InMemoryRoomAgentGate is shared by regular turns and atomic new-session work.
// Only one operation can enter a native session at a time; agents stay parallel.
type InMemoryRoomAgentGate struct {
	mu    sync.Mutex
	slots map[string]chan struct{}
}

func NewRoomAgentGate() *InMemoryRoomAgentGate {
	return &InMemoryRoomAgentGate{slots: make(map[string]chan struct{})}
}
func (g *InMemoryRoomAgentGate) Acquire(ctx context.Context, id string) (func(), error) {
	g.mu.Lock()
	slot := g.slots[id]
	if slot == nil {
		slot = make(chan struct{}, 1)
		g.slots[id] = slot
	}
	g.mu.Unlock()
	select {
	case slot <- struct{}{}:
		var once sync.Once
		return func() { once.Do(func() { <-slot }) }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
