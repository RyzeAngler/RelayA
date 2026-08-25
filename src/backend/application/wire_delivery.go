package application

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/relaya/relaya/src/backend/domain/identity"
	"github.com/relaya/relaya/src/backend/domain/wire"
)

const (
	wirePollInterval = 500 * time.Millisecond
	wireSendTimeout  = 3 * time.Second
	wireRetryLimit   = 10
	wireBatchSize    = 64
)

// WireDeliveryService connects durable outbox rows with an authenticated Hub
// transport. It is intentionally independent from the LAN implementation so
// another transport can be tested or introduced without changing task logic.
type WireDeliveryService struct {
	tx            TransactionManager
	tasks         *TaskService
	transport     WireTransport
	files         ArtifactTransfer
	localHubID    identity.HubID
	localPersonID identity.PersonID
	localDeviceID identity.DeviceID
	clock         Clock
	logger        *slog.Logger
}

// SetArtifactTransfer attaches the optional file transfer capability without
// widening the MCP or LAN interfaces.
func (s *WireDeliveryService) SetArtifactTransfer(files ArtifactTransfer) {
	if s != nil {
		s.files = files
	}
}

// NewWireDeliveryService constructs the Hub-to-Hub delivery worker.
func NewWireDeliveryService(tx TransactionManager, tasks *TaskService, transport WireTransport, localHubID identity.HubID, localPersonID identity.PersonID, localDeviceID identity.DeviceID, clock Clock, logger *slog.Logger) *WireDeliveryService {
	if clock == nil {
		clock = SystemClock{}
	}
	return &WireDeliveryService{tx: tx, tasks: tasks, transport: transport, localHubID: localHubID, localPersonID: localPersonID, localDeviceID: localDeviceID, clock: clock, logger: logger}
}

// Run processes inbound envelopes and retries pending outbox rows until the
// Hub shuts down. A transient transport failure leaves the row pending; a
// durable peer acknowledgement is the only event that completes delivery.
func (s *WireDeliveryService) Run(ctx context.Context) error {
	if s == nil || s.tx == nil || s.tasks == nil || s.transport == nil {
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
		if message.Type == "task.create" && s.files != nil {
			if err := s.files.EnqueueForTask(ctx, message.PeerHubID, identity.TaskID(message.AggregateID), message.Payload); err != nil {
				return fmt.Errorf("enqueue artifacts for task %s: %w", message.AggregateID, err)
			}
		}
		if message.Attempts >= wireRetryLimit {
			if err := s.tx.Repositories().Wire.MarkRetry(ctx, message.ID, message.Attempts, nil, wire.StatusFailed); err != nil {
				return fmt.Errorf("mark exhausted wire message %s failed: %w", message.ID, err)
			}
			continue
		}
		attempt := message.Attempts + 1
		nextRetry := now.Add(retryDelay(attempt))
		if err := s.tx.Repositories().Wire.MarkSent(ctx, message.ID, attempt, nextRetry); err != nil {
			return fmt.Errorf("mark wire message %s sent: %w", message.ID, err)
		}
		envelope := wire.Envelope{Version: "1", ID: message.ID, Type: message.Type, FromHubID: s.localHubID, ToHubID: message.PeerHubID, AggregateID: message.AggregateID, AggregateRevision: message.AggregateRevision, SentAt: now.UTC(), Payload: append([]byte(nil), message.Payload...)}
		sendCtx, cancel := context.WithTimeout(ctx, wireSendTimeout)
		sendErr := s.transport.Send(sendCtx, message.PeerHubID, envelope)
		cancel()
		if sendErr == nil {
			continue
		}
		status := wire.StatusPending
		var retryAt *time.Time
		if attempt >= wireRetryLimit {
			status = wire.StatusFailed
		} else {
			retryAt = &nextRetry
		}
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
	if envelope.Type == "ack" {
		return s.handleAcknowledgement(ctx, envelope)
	}
	var acknowledgement wire.Ack
	var err error
	if strings.HasPrefix(envelope.Type, "file.") {
		if s.files == nil {
			return fmt.Errorf("file envelope received but file transfer is not configured")
		}
		acknowledgement, err = s.files.ApplyInbound(ctx, envelope)
	} else {
		acknowledgement, err = s.tasks.ApplyInboundTask(ctx, envelope, s.localPersonID, s.localDeviceID)
	}
	if err != nil {
		acknowledgement = wire.Ack{MessageID: envelope.ID, Status: wire.AckFailed, AggregateRevision: envelope.AggregateRevision, ErrorCode: "INBOUND_PROCESSING_FAILED", Error: err.Error()}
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
	now := s.clock.Now()
	if acknowledgement.Status != wire.AckProcessed && acknowledgement.Status != wire.AckDuplicate {
		return s.tx.Repositories().Wire.MarkRetry(ctx, message.ID, message.Attempts, nil, wire.StatusFailed)
	}
	if err := s.tx.Repositories().Wire.MarkAcknowledged(ctx, message.ID, now); err != nil {
		return err
	}
	if message.Type == "task.create" {
		if err := s.tasks.MarkDelivered(ctx, identity.TaskID(message.AggregateID), acknowledgement.AggregateRevision, string(envelope.FromHubID)); err != nil {
			return fmt.Errorf("mark task %s delivered: %w", message.AggregateID, err)
		}
	}
	return nil
}

func (s *WireDeliveryService) sendAcknowledgement(ctx context.Context, original wire.Envelope, acknowledgement wire.Ack) error {
	payload, err := json.Marshal(acknowledgement)
	if err != nil {
		return err
	}
	envelope := wire.Envelope{Version: "1", ID: string(identity.NewMessageID()), Type: "ack", FromHubID: s.localHubID, ToHubID: original.FromHubID, AggregateID: original.AggregateID, AggregateRevision: acknowledgement.AggregateRevision, SentAt: s.clock.Now().UTC(), Payload: payload}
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
	if delay > 30*time.Second {
		return 30 * time.Second
	}
	return delay
}
