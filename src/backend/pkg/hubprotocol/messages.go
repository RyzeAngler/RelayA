// Package hubprotocol defines the versioned Hub-to-Hub message vocabulary.
package hubprotocol

import (
	"encoding/json"
	"time"

	"github.com/suxuan/suxuan/src/backend/domain/identity"
	"github.com/suxuan/suxuan/src/backend/domain/wire"
)

// Version is the first Suxuan Hub protocol version.
const Version = "1"

// MessageType identifies a Hub-to-Hub command or event.
type MessageType string

const (
	// MessageHello starts a Hub connection.
	MessageHello MessageType = "hello"
	// MessagePeerSnapshot publishes person and device registry data.
	MessagePeerSnapshot MessageType = "peer.snapshot"
	// MessageHeartbeat keeps a peer presence record alive.
	MessageHeartbeat MessageType = "heartbeat"
	// MessageTaskCreate creates a task on the target Hub.
	MessageTaskCreate MessageType = "task.create"
	// MessageTaskAccept accepts a pending task.
	MessageTaskAccept MessageType = "task.accept"
	// MessageTaskReject rejects a pending task.
	MessageTaskReject MessageType = "task.reject"
	// MessageTaskStart announces execution start.
	MessageTaskStart MessageType = "task.start"
	// MessageTaskResult publishes the final result.
	MessageTaskResult MessageType = "task.result"
	// MessageTaskCancelRequest requests task cancellation.
	MessageTaskCancelRequest MessageType = "task.cancel.request"
	// MessageTaskCancelled confirms cancellation.
	MessageTaskCancelled MessageType = "task.cancelled"
	// MessageTaskFailed publishes an execution failure.
	MessageTaskFailed MessageType = "task.failed"
	// MessageTaskSnapshot reconciles a task after a revision gap.
	MessageTaskSnapshot MessageType = "task.snapshot"
	// MessageFileOffer introduces an artifact file transfer.
	MessageFileOffer MessageType = "file.offer"
	// MessageFileChunk carries one offset-aligned artifact chunk.
	MessageFileChunk MessageType = "file.chunk"
	// MessageFileComplete finishes and verifies an artifact file transfer.
	MessageFileComplete MessageType = "file.complete"
	// MessageAck acknowledges durable processing.
	MessageAck MessageType = "ack"
)

// IsFileMessage reports whether the message belongs to the artifact file protocol.
func (t MessageType) IsFileMessage() bool {
	switch t {
	case MessageFileOffer, MessageFileChunk, MessageFileComplete:
		return true
	default:
		return false
	}
}

// IsTaskMessage reports whether the message belongs to the task collaboration protocol.
func (t MessageType) IsTaskMessage() bool {
	switch t {
	case MessageTaskCreate, MessageTaskAccept, MessageTaskReject, MessageTaskStart,
		MessageTaskResult, MessageTaskCancelRequest, MessageTaskCancelled,
		MessageTaskFailed, MessageTaskSnapshot:
		return true
	default:
		return false
	}
}

// NewEnvelope creates a versioned Hub protocol envelope.
func NewEnvelope(from, to identity.HubID, messageType MessageType, aggregateID, traceID string, revision uint64, payload any, now time.Time) (wire.Envelope, error) {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return wire.Envelope{}, err
	}

	return wire.Envelope{
		Version:           Version,
		ID:                string(identity.NewMessageID()),
		Type:              string(messageType),
		FromHubID:         from,
		ToHubID:           to,
		TraceID:           traceID,
		AggregateID:       aggregateID,
		AggregateRevision: revision,
		SentAt:            now.UTC(),
		Payload:           encoded,
	}, nil
}
