// Package eventbus broadcasts committed local Studio service-state changes.
package eventbus

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
	"github.com/suxuan/suxuan/src/backend/studio/domain/studioevent"
)

// Bus reserves a terminal reset slot for each subscriber. Slow viewers reload
// state without changing the lifetime of an already committed service process.
type Bus struct {
	mu          sync.Mutex
	subscribers map[chan studioevent.Event]struct{}
	capacity    int
	logger      *slog.Logger
}

func New(capacity int, logger *slog.Logger) (*Bus, error) {
	if capacity < 1 || logger == nil {
		return nil, errors.New("studio event queue capacity and logger are required")
	}
	return &Bus{subscribers: make(map[chan studioevent.Event]struct{}), capacity: capacity, logger: logger}, nil
}
func (b *Bus) Subscribe() (<-chan studioevent.Event, func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	channel := make(chan studioevent.Event, b.capacity+1)
	b.subscribers[channel] = struct{}{}
	return channel, func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if _, ok := b.subscribers[channel]; ok {
			delete(b.subscribers, channel)
			close(channel)
		}
	}
}
func (b *Bus) PublishBackgroundService(ctx context.Context, service agentruntime.BackgroundService) error {
	return b.publish(ctx, studioevent.Event{RoomEvent: chatroom.RoomEvent{ID: uuid.NewString(), Type: "background_service.updated", OccurredAt: time.Now().UTC()}, Service: &service})
}
func (b *Bus) PublishRoomEvent(ctx context.Context, event chatroom.RoomEvent) error {
	return b.publish(ctx, studioevent.Event{RoomEvent: event})
}
func (b *Bus) publish(ctx context.Context, event studioevent.Event) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for channel := range b.subscribers {
		if len(channel) >= b.capacity {
			channel <- studioevent.Event{RoomEvent: chatroom.RoomEvent{ID: uuid.NewString(), Type: "stream_reset", OccurredAt: time.Now().UTC()}}
			delete(b.subscribers, channel)
			close(channel)
			b.logger.Warn("studio event subscriber overflow; disconnected with stream_reset")
			continue
		}
		channel <- event.Clone()
	}
	return nil
}
