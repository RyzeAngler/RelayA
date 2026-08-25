// Package event defines persisted task trace events.
package event

import (
	"encoding/json"
	"time"

	"github.com/relaya/relaya/src/backend/domain/identity"
)

// Event is an immutable fact emitted by the task aggregate.
type Event struct {
	ID        identity.EventID
	TaskID    identity.TaskID
	TraceID   string
	Revision  uint64
	Type      string
	ActorType string
	ActorID   string
	Payload   json.RawMessage
	CreatedAt time.Time
}

// New creates a task event with a fresh event identifier.
func New(taskID identity.TaskID, traceID string, revision uint64, eventType, actorType, actorID string, payload json.RawMessage, now time.Time) *Event {
	return &Event{
		ID:        identity.NewEventID(),
		TaskID:    taskID,
		TraceID:   traceID,
		Revision:  revision,
		Type:      eventType,
		ActorType: actorType,
		ActorID:   actorID,
		Payload:   append(json.RawMessage(nil), payload...),
		CreatedAt: now.UTC(),
	}
}
