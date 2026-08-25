// Package hubprotocol defines the versioned Hub-to-Hub message vocabulary.
package hubprotocol

import (
	"encoding/json"
	"time"

	"github.com/relaya/relaya/src/backend/domain/identity"
	"github.com/relaya/relaya/src/backend/domain/wire"
)

// Version is the first RelayA Hub protocol version.
const Version = "1"

// MessageType identifies a Hub-to-Hub command or event.
type MessageType string

const (
	// MessageHello starts a Hub connection.
	MessageHello MessageType = "hello"
	// MessagePeerSnapshot publishes person and device registry data.
	MessagePeerSnapshot MessageType = "peer.snapshot"
	// MessageAgentSnapshot publishes shared Agent endpoints.
	MessageAgentSnapshot MessageType = "agent.snapshot"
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
	// MessageTaskProgress publishes execution progress.
	MessageTaskProgress MessageType = "task.progress"
	// MessageTaskWaitingInput announces that execution is paused for input.
	MessageTaskWaitingInput MessageType = "task.waiting_input"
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
	// MessageMessageCreate transfers a direct or task-scoped message.
	MessageMessageCreate MessageType = "message.create"
	// MessageAck acknowledges durable processing.
	MessageAck MessageType = "ack"
)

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
