// Package eventbus provides an in-process publish/subscribe bus for committed events.
package eventbus

import (
	"sync"

	"github.com/relaya/relaya/src/backend/application"
	"github.com/relaya/relaya/src/backend/domain/event"
)

// Bus delivers domain events to subscribers without owning persistence.
type Bus struct {
	mu                  sync.RWMutex
	subscribers         map[uint64]chan *event.Event
	resourceSubscribers map[uint64]chan application.ResourceEvent
	resourceHistory     []application.ResourceEvent
	historyLimit        int
	nextID              uint64
}

// New constructs an empty event bus.
func New() *Bus {
	return &Bus{subscribers: make(map[uint64]chan *event.Event), resourceSubscribers: make(map[uint64]chan application.ResourceEvent), historyLimit: 1024}
}

// Publish broadcasts an event to all subscribers without blocking the domain writer.
func (b *Bus) Publish(value *event.Event) {
	b.mu.RLock()
	for _, subscriber := range b.subscribers {
		select {
		case subscriber <- value:
		default:
		}
	}
	b.mu.RUnlock()
	if value != nil {
		b.PublishResource(application.ResourceEvent{EventID: string(value.ID), Type: value.Type, ResourceType: "task", ResourceID: string(value.TaskID), Revision: value.Revision, OccurredAt: value.CreatedAt})
	}
}

// PublishResource broadcasts a UI-facing resource invalidation event and keeps a
// bounded replay window for SSE reconnects.
func (b *Bus) PublishResource(value application.ResourceEvent) {
	b.mu.Lock()
	if b.historyLimit < 1 {
		b.historyLimit = 1024
	}
	b.resourceHistory = append(b.resourceHistory, value)
	if len(b.resourceHistory) > b.historyLimit {
		b.resourceHistory = append([]application.ResourceEvent(nil), b.resourceHistory[len(b.resourceHistory)-b.historyLimit:]...)
	}
	for id, subscriber := range b.resourceSubscribers {
		select {
		case subscriber <- value:
		default:
			// A slow SSE client must reconnect and replay from history instead
			// of silently observing a partial event stream.
			delete(b.resourceSubscribers, id)
			close(subscriber)
		}
	}
	b.mu.Unlock()
}

// Subscribe creates a buffered event stream and an unsubscribe function.
func (b *Bus) Subscribe(buffer int) (<-chan *event.Event, func()) {
	if buffer < 1 {
		buffer = 1
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.nextID++
	id := b.nextID
	stream := make(chan *event.Event, buffer)
	b.subscribers[id] = stream
	return stream, func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if current, ok := b.subscribers[id]; ok {
			delete(b.subscribers, id)
			close(current)
		}
	}
}

// SubscribeResources creates an SSE-ready stream. When afterID is present, the
// returned history contains the retained events after that cursor. expired is
// true when the cursor is older than the in-memory replay window.
func (b *Bus) SubscribeResources(afterID string, buffer int) (history []application.ResourceEvent, stream <-chan application.ResourceEvent, unsubscribe func(), expired bool) {
	if buffer < 1 {
		buffer = 1
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if afterID != "" {
		found := -1
		for index := range b.resourceHistory {
			if b.resourceHistory[index].EventID == afterID {
				found = index
				break
			}
		}
		if found < 0 {
			return nil, nil, func() {}, true
		}
		history = append([]application.ResourceEvent(nil), b.resourceHistory[found+1:]...)
	}
	b.nextID++
	id := b.nextID
	channel := make(chan application.ResourceEvent, buffer)
	b.resourceSubscribers[id] = channel
	return history, channel, func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if current, ok := b.resourceSubscribers[id]; ok {
			delete(b.resourceSubscribers, id)
			close(current)
		}
	}, false
}

var _ application.ResourceEventPublisher = (*Bus)(nil)
