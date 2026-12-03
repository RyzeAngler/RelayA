// Package wire defines the versioned Hub-to-Hub envelope and durable delivery row.
package wire

import (
	"encoding/json"
	"time"

	"github.com/suxuan/suxuan/src/backend/domain/identity"
)

// Envelope is one Hub-to-Hub JSON message.
type Envelope struct {
	Version           string          `json:"version"`
	ID                string          `json:"id"`
	Type              string          `json:"type"`
	FromHubID         identity.HubID  `json:"from_hub_id"`
	ToHubID           identity.HubID  `json:"to_hub_id"`
	TraceID           string          `json:"trace_id,omitempty"`
	AggregateID       string          `json:"aggregate_id,omitempty"`
	AggregateRevision uint64          `json:"aggregate_revision,omitempty"`
	SentAt            time.Time       `json:"sent_at"`
	Payload           json.RawMessage `json:"payload"`
}

// Ack acknowledges durable processing of one envelope.
type Ack struct {
	MessageID         string `json:"message_id"`
	Status            string `json:"status"`
	AggregateRevision uint64 `json:"aggregate_revision,omitempty"`
	ErrorCode         string `json:"error_code,omitempty"`
	Error             string `json:"error,omitempty"`
}

// Status describes durable wire delivery.
type Status string

const (
	// StatusPending means a message is waiting for delivery.
	StatusPending Status = "pending"
	// StatusSent means a message was written to the connection.
	StatusSent Status = "sent"
	// StatusAcknowledged means the peer durably processed it.
	StatusAcknowledged Status = "acknowledged"
	// StatusFailed means delivery exhausted its retry policy.
	StatusFailed Status = "failed"
	// StatusReceived means an inbound message was durably recorded.
	StatusReceived Status = "received"
	// StatusSuperseded means a newer authoritative message replaced this message.
	StatusSuperseded Status = "superseded"
)

const (
	// DirectionOutbound identifies a message queued for delivery to a remote Hub.
	DirectionOutbound = "outbound"
	// DirectionInbound identifies a message received from a remote Hub.
	DirectionInbound = "inbound"
)

const (
	// AckProcessed means the peer applied the message durably.
	AckProcessed = "processed"
	// AckDuplicate means the peer already applied this message ID.
	AckDuplicate = "duplicate"
	// AckRejected means the peer rejected the message as invalid for its state.
	AckRejected = "rejected"
	// AckRetryLater means the peer could not apply the message yet.
	AckRetryLater = "retry_later"
	// AckRevisionGap means the peer needs an earlier task revision.
	AckRevisionGap = "revision_gap"
)

// Message is an outbox or inbox record.
type Message struct {
	ID                string
	PeerHubID         identity.HubID
	StreamKey         string
	Direction         string
	Type              string
	AggregateID       string
	AggregateRevision uint64
	Payload           json.RawMessage
	Status            Status
	Attempts          int
	NextRetryAt       *time.Time
	CreatedAt         time.Time
	AcknowledgedAt    *time.Time
}

// NewOutbound creates a pending outbox message.
func NewOutbound(peerHubID identity.HubID, messageType, aggregateID string, revision uint64, payload json.RawMessage, now time.Time) Message {
	return Message{
		ID:                string(identity.NewMessageID()),
		PeerHubID:         peerHubID,
		StreamKey:         StreamKey(peerHubID, aggregateID),
		Direction:         DirectionOutbound,
		Type:              messageType,
		AggregateID:       aggregateID,
		AggregateRevision: revision,
		Payload:           append(json.RawMessage(nil), payload...),
		Status:            StatusPending,
		CreatedAt:         now.UTC(),
	}
}

// StreamKey groups messages that must be sent in aggregate order to one Hub.
func StreamKey(peerHubID identity.HubID, aggregateID string) string {
	return string(peerHubID) + ":" + aggregateID
}
