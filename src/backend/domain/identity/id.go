// Package identity contains strongly typed identifiers shared by RelayA domains.
package identity

import "github.com/google/uuid"

// PersonID identifies a human collaborator.
type PersonID string

// DeviceID identifies a physical device owned by a person.
type DeviceID string

// HubID identifies a RelayA daemon instance associated with a device.
type HubID string

// AgentID identifies a registered provider endpoint.
type AgentID string

// SessionID identifies a provider runtime session.
type SessionID string

// TaskID identifies a collaboration task.
type TaskID string

// AttemptID identifies one execution attempt for a task.
type AttemptID string

// BundleID identifies a context or result bundle.
type BundleID string

// ArtifactID identifies a transferred artifact.
type ArtifactID string

// MessageID identifies a task or direct message.
type MessageID string

// EventID identifies a persisted domain event.
type EventID string

// NewPersonID returns a UUIDv7-backed person identifier.
func NewPersonID() PersonID { return PersonID(uuidString()) }

// NewDeviceID returns a UUIDv7-backed device identifier.
func NewDeviceID() DeviceID { return DeviceID(uuidString()) }

// NewHubID returns a UUIDv7-backed hub identifier.
func NewHubID() HubID { return HubID(uuidString()) }

// NewAgentID returns a UUIDv7-backed agent identifier.
func NewAgentID() AgentID { return AgentID(uuidString()) }

// NewSessionID returns a UUIDv7-backed session identifier.
func NewSessionID() SessionID { return SessionID(uuidString()) }

// NewTaskID returns a UUIDv7-backed task identifier.
func NewTaskID() TaskID { return TaskID(uuidString()) }

// NewAttemptID returns a UUIDv7-backed attempt identifier.
func NewAttemptID() AttemptID { return AttemptID(uuidString()) }

// NewBundleID returns a UUIDv7-backed bundle identifier.
func NewBundleID() BundleID { return BundleID(uuidString()) }

// NewArtifactID returns a UUIDv7-backed artifact identifier.
func NewArtifactID() ArtifactID { return ArtifactID(uuidString()) }

// NewMessageID returns a UUIDv7-backed message identifier.
func NewMessageID() MessageID { return MessageID(uuidString()) }

// NewEventID returns a UUIDv7-backed event identifier.
func NewEventID() EventID { return EventID(uuidString()) }

// NewTraceID returns a stable identifier for one collaboration trace.
func NewTraceID() string { return "trace_" + uuidString() }

func uuidString() string {
	id, err := uuid.NewV7()
	if err != nil {
		// UUIDv7 generation only fails when the system random source fails. UUIDv4
		// keeps the process usable while preserving uniqueness in that exceptional case.
		return uuid.New().String()
	}
	return id.String()
}
