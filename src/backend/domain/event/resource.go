package event

import "time"

// ResourceEvent describes a UI-facing resource invalidation or state update
// emitted on the in-process event bus and streamed over SSE.
type ResourceEvent struct {
	EventID      string    `json:"event_id"`
	Type         string    `json:"type"`
	ResourceType string    `json:"resource_type"`
	ResourceID   string    `json:"resource_id"`
	Revision     uint64    `json:"revision"`
	OccurredAt   time.Time `json:"occurred_at"`
}
