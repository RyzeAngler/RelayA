package application

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math/rand"
	"time"

	"github.com/relaya/relaya/src/backend/domain/identity"
	"github.com/relaya/relaya/src/backend/domain/wire"
	"github.com/relaya/relaya/src/backend/pkg/hubprotocol"
)

const (
	wirePollInterval = 500 * time.Millisecond
	wireSendTimeout  = 3 * time.Second
	wireBatchSize    = 64
)

// WireDeliveryService connects durable outbox rows with an authenticated Hub
// transport. It is intentionally independent from the LAN implementation so
// another transport can be tested or introduced without changing task logic.
type WireDeliveryService struct {
	tx            TransactionManager
	tasks         WireTaskApplier
	transport     WireTransport
	files         ArtifactTransfer
	localHubID    identity.HubID
	localPersonID identity.PersonID
	localDeviceID identity.DeviceID
	clock         Clock
	logger        *slog.Logger
}

// NewWireDeliveryService constructs the Hub-to-Hub delivery worker.
func NewWireDeliveryService(tx TransactionManager, tasks WireTaskApplier, transport WireTransport, files ArtifactTransfer, localHubID identity.HubID, localPersonID identity.PersonID, localDeviceID identity.DeviceID, clock Clock, logger *slog.Logger) (*WireDeliveryService, error) {
	if tx == nil || tasks == nil || transport == nil || files == nil {
		return nil, fmt.Errorf("wire delivery service dependencies are required")
	}
	if clock == nil {
		clock = SystemClock{}
	}
	return &WireDeliveryService{tx: tx, tasks: tasks, transport: transport, files: files, localHubID: localHubID, localPersonID: localPersonID, localDeviceID: localDeviceID, clock: clock, logger: logger}, nil
}

// Run processes inbound envelopes and retries pending outbox rows until the
// Hub shuts down. A transient transport failure leaves the row pending; a
// durable peer acknowledgement is the only event that completes delivery.
func (s *WireDeliveryService) Run(ctx context.Context) error {
	if s == nil {
		return fmt.Errorf("wire delivery service dependencies are required")
	}
	messages := s.transport.Messages()
	ticker := time.NewTicker(wirePollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case envelope, ok := <-messages:
			if !ok {
				messages = nil
				continue
			}
			if err := s.handleInbound(ctx, envelope); err != nil {
				s.logError("handle inbound Hub envelope", err, "message_id", envelope.ID, "type", envelope.Type)
			}
		case <-ticker.C:
			if err := s.dispatchDue(ctx); err != nil {
				s.logError("dispatch Hub outbox", err)
			}
		}
	}
}

func (s *WireDeliveryService) dispatchDue(ctx context.Context) error {
	now := s.clock.Now()
	messages, err := s.tx.Repositories().Wire.ListDue(ctx, now, wireBatchSize)
	if err != nil {
		return err
	}
	for _, message := range messages {
		messageType := hubprotocol.MessageType(message.Type)
		if messageType == hubprotocol.MessageTaskCreate || messageType == hubprotocol.MessageTaskResult || messageType == hubprotocol.MessageTaskSnapshot {
			if err := s.files.EnqueueForTask(ctx, message.PeerHubID, identity.TaskID(message.AggregateID), message.Payload); err != nil {
				return fmt.Errorf("enqueue artifacts for task %s: %w", message.AggregateID, err)
			}
		}
		if messageType == hubprotocol.MessageTaskResult || messageType == hubprotocol.MessageTaskSnapshot {
			ready, readinessErr := s.files.ResultDeliveryReady(ctx, message.PeerHubID, message.Payload)
			if readinessErr != nil {
				return fmt.Errorf("check result artifacts for task %s: %w", message.AggregateID, readinessErr)
			}
			if !ready {
				nextRetry := now.Add(wirePollInterval)
				if err := s.tx.Repositories().Wire.MarkRetry(ctx, message.ID, message.Attempts, &nextRetry, wire.StatusPending); err != nil {
					return fmt.Errorf("defer task %s until result artifacts are delivered: %w", message.AggregateID, err)
				}
				continue
			}
		}
		attempt := message.Attempts + 1
		nextRetry := now.Add(retryDelay(attempt))
		if err := s.tx.Repositories().Wire.MarkSent(ctx, message.ID, attempt, nextRetry); err != nil {
			return fmt.Errorf("mark wire message %s sent: %w", message.ID, err)
		}
		envelope := wire.Envelope{Version: hubprotocol.Version, ID: message.ID, Type: message.Type, FromHubID: s.localHubID, ToHubID: message.PeerHubID, AggregateID: message.AggregateID, AggregateRevision: message.AggregateRevision, SentAt: now.UTC(), Payload: append([]byte(nil), message.Payload...)}
		sendCtx, cancel := context.WithTimeout(ctx, wireSendTimeout)
		sendErr := s.transport.Send(sendCtx, message.PeerHubID, envelope)
		cancel()
		if sendErr == nil {
			continue
		}
		status := wire.StatusPending
		var retryAt *time.Time
		retryAt = &nextRetry
		if retryErr := s.tx.Repositories().Wire.MarkRetry(ctx, message.ID, attempt, retryAt, status); retryErr != nil {
			return fmt.Errorf("record wire message %s retry after %v: %w", message.ID, sendErr, retryErr)
		}
		s.logError("send Hub envelope", sendErr, "message_id", message.ID, "peer_hub_id", message.PeerHubID, "attempt", attempt)
	}
	return nil
}

func (s *WireDeliveryService) handleInbound(ctx context.Context, envelope wire.Envelope) error {
	if envelope.ToHubID != s.localHubID || envelope.FromHubID == s.localHubID {
		return fmt.Errorf("invalid Hub envelope route from=%s to=%s", envelope.FromHubID, envelope.ToHubID)
	}
	if envelope.Version != hubprotocol.Version || envelope.ID == "" || envelope.Type == "" {
		return fmt.Errorf("invalid Hub envelope version or identity")
	}
	messageType := hubprotocol.MessageType(envelope.Type)
	if messageType == hubprotocol.MessageAck {
		return s.handleAcknowledgement(ctx, envelope)
	}
	var acknowledgement wire.Ack
	var err error
	switch {
	case messageType.IsFileMessage():
		acknowledgement, err = s.files.ApplyInbound(ctx, envelope)
	default:
		acknowledgement, err = s.tasks.ApplyInboundTask(ctx, envelope, s.localPersonID, s.localDeviceID)
	}
	if err != nil {
		acknowledgement = wire.Ack{MessageID: envelope.ID, Status: wire.AckRetryLater, ErrorCode: "INBOUND_PROCESSING_FAILED", Error: err.Error()}
	}
	return s.sendAcknowledgement(ctx, envelope, acknowledgement)
}

func (s *WireDeliveryService) handleAcknowledgement(ctx context.Context, envelope wire.Envelope) error {
	var acknowledgement wire.Ack
	if err := json.Unmarshal(envelope.Payload, &acknowledgement); err != nil {
		return fmt.Errorf("decode acknowledgement: %w", err)
	}
	if acknowledgement.MessageID == "" {
		return fmt.Errorf("acknowledgement message_id is required")
	}
	message, err := s.tx.Repositories().Wire.Get(ctx, acknowledgement.MessageID)
	if err != nil {
		return err
	}
	messageType := hubprotocol.MessageType(message.Type)
	if message.Direction != wire.DirectionOutbound || message.PeerHubID != envelope.FromHubID || messageType == hubprotocol.MessageAck {
		return fmt.Errorf("acknowledgement %s does not belong to peer %s", acknowledgement.MessageID, envelope.FromHubID)
	}
	now := s.clock.Now()
	switch acknowledgement.Status {
	case wire.AckProcessed, wire.AckDuplicate:
		if err := s.tx.Repositories().Wire.MarkAcknowledged(ctx, message.ID, now); err != nil {
			return err
		}
	case wire.AckRetryLater, wire.AckRevisionGap:
		if acknowledgement.Status == wire.AckRevisionGap && messageType.IsTaskMessage() && messageType != hubprotocol.MessageTaskSnapshot {
			if err := s.recoverTaskStream(ctx, message); err != nil {
				return err
			}
			break
		}
		nextRetry := now.Add(retryDelay(message.Attempts + 1))
		if err := s.tx.Repositories().Wire.MarkRetry(ctx, message.ID, message.Attempts, &nextRetry, wire.StatusPending); err != nil {
			return err
		}
	case wire.AckRejected:
		if err := s.tx.Repositories().Wire.MarkRetry(ctx, message.ID, message.Attempts, nil, wire.StatusFailed); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unsupported acknowledgement status %q", acknowledgement.Status)
	}
	if (acknowledgement.Status == wire.AckProcessed || acknowledgement.Status == wire.AckDuplicate) && messageType == hubprotocol.MessageTaskCreate {
		if err := s.tasks.MarkDelivered(ctx, identity.TaskID(message.AggregateID), acknowledgement.AggregateRevision, string(envelope.FromHubID)); err != nil {
			return fmt.Errorf("mark task %s delivered: %w", message.AggregateID, err)
		}
	}
	return nil
}

func (s *WireDeliveryService) recoverTaskStream(ctx context.Context, rejected wire.Message) error {
	return s.tx.WithinTx(ctx, func(repos Repositories) error {
		taskID := identity.TaskID(rejected.AggregateID)
		payload, err := buildTaskSnapshot(ctx, repos, taskID)
		if err != nil {
			return err
		}
		encoded, err := json.Marshal(payload)
		if err != nil {
			return fmt.Errorf("encode task %s snapshot: %w", taskID, err)
		}

		messages, err := repos.Wire.ListByAggregate(ctx, rejected.AggregateID)
		if err != nil {
			return fmt.Errorf("load task messages for snapshot %s: %w", rejected.AggregateID, err)
		}
		keepMessageID := ""
		for _, candidate := range messages {
			if candidate.Direction != wire.DirectionOutbound || candidate.PeerHubID != rejected.PeerHubID || candidate.Type != string(hubprotocol.MessageTaskSnapshot) || candidate.AggregateRevision != payload.Task.Revision {
				continue
			}
			switch candidate.Status {
			case wire.StatusPending, wire.StatusSent, wire.StatusAcknowledged:
				keepMessageID = candidate.ID
			}
			if keepMessageID != "" {
				break
			}
		}
		if keepMessageID == "" {
			snapshot := wire.NewOutbound(rejected.PeerHubID, string(hubprotocol.MessageTaskSnapshot), rejected.AggregateID, payload.Task.Revision, encoded, s.clock.Now())
			if err := repos.Wire.Insert(ctx, snapshot); err != nil {
				return fmt.Errorf("insert task %s snapshot: %w", taskID, err)
			}
			keepMessageID = snapshot.ID
		}
		if err := repos.Wire.SupersedeStream(ctx, rejected.PeerHubID, rejected.AggregateID, keepMessageID); err != nil {
			return fmt.Errorf("supersede task %s wire stream: %w", taskID, err)
		}
		return nil
	})
}

func (s *WireDeliveryService) sendAcknowledgement(ctx context.Context, original wire.Envelope, acknowledgement wire.Ack) error {
	payload, err := json.Marshal(acknowledgement)
	if err != nil {
		return err
	}
	envelope := wire.Envelope{Version: hubprotocol.Version, ID: string(identity.NewMessageID()), Type: string(hubprotocol.MessageAck), FromHubID: s.localHubID, ToHubID: original.FromHubID, AggregateID: original.AggregateID, AggregateRevision: acknowledgement.AggregateRevision, SentAt: s.clock.Now().UTC(), Payload: payload}
	sendCtx, cancel := context.WithTimeout(ctx, wireSendTimeout)
	defer cancel()
	return s.transport.Send(sendCtx, original.FromHubID, envelope)
}

func (s *WireDeliveryService) logError(message string, err error, args ...any) {
	if s.logger != nil {
		s.logger.Error(message, append(args, "error", err)...)
	}
}

func retryDelay(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	delay := time.Second
	for index := 1; index < attempt && delay < 30*time.Second; index++ {
		delay *= 2
	}
	maxDelay := 30 * time.Second
	if delay >= maxDelay {
		return maxDelay
	}
	jitterMax := 500 * time.Millisecond
	if remaining := maxDelay - delay; remaining < jitterMax {
		jitterMax = remaining
	}
	return delay + time.Duration(rand.Int63n(int64(jitterMax)+1))
}
