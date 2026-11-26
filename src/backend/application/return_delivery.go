package application

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/relaya/relaya/src/backend/domain/identity"
	"github.com/relaya/relaya/src/backend/domain/task"
)

// ClientKindCodex is the default MCP client kind when none is provided.
const ClientKindCodex = "codex"

// ClientBinding belongs only to the originating Hub and never enters task wire payloads.
type ClientBinding struct {
	ID         string          `json:"binding_id"`
	TaskID     identity.TaskID `json:"task_id"`
	ClientKind string          `json:"client_kind"`
	ThreadID   string          `json:"-"`
	CallID     string          `json:"-"`
	ProfileRef string          `json:"-"`
	Mode       string          `json:"mode"`
	Reason     string          `json:"reason,omitempty"`
}

type ReturnCapability struct {
	Available          bool
	Reason, ProfileRef string
}
type ReturnRequest struct {
	ThreadID, NotificationID, TaskID, ProfileRef string
	Revision                                     uint64
}
type ReturnReceipt struct{ State, SubmissionID, Reason string }

// ReturnAdapter uses only locally configured endpoints. No method resumes a thread.
type ReturnAdapter interface {
	Check(context.Context, string) (ReturnCapability, error)
	Enqueue(context.Context, ReturnRequest) (ReturnReceipt, error)
	Lookup(context.Context, ReturnRequest) (ReturnReceipt, error)
}

type ReturnNotification struct {
	CanAcknowledge bool            `json:"can_acknowledge"`
	ID             string          `json:"notification_id"`
	TaskID         identity.TaskID `json:"task_id"`
	Revision       uint64          `json:"terminal_revision"`
	BindingID      string          `json:"binding_id"`
	State          string          `json:"state"`
	SubmissionID   string          `json:"submission_id,omitempty"`
	Reason         string          `json:"reason,omitempty"`
	Attempts       int             `json:"attempts"`
	NextAttempt    time.Time       `json:"-"`
	ExpectedState  string          `json:"-"`
	Binding        ClientBinding   `json:"-"`
}

type TaskCreationRecord struct {
	Scope, Key, Hash string
	TaskID           identity.TaskID
}

// TaskCreationRepository tracks MCP business-key task creation idempotency.
type TaskCreationRepository interface {
	FindCreation(context.Context, string, string) (TaskCreationRecord, bool, error)
	SaveCreation(context.Context, TaskCreationRecord) error
}

// ReturnDeliveryRepository tracks client bindings and terminal return outbox items.
type ReturnDeliveryRepository interface {
	Bind(context.Context, ClientBinding) error
	Binding(context.Context, identity.TaskID) (ClientBinding, bool, error)
	EnqueueTerminal(context.Context, *task.Task) error
	ListDue(context.Context, time.Time) ([]ReturnNotification, error)
	Claim(context.Context, string, string, time.Time) (bool, error)
	Update(context.Context, ReturnNotification) error
	Acknowledge(context.Context, identity.TaskID, uint64, string, string, string) error
	Status(context.Context, identity.TaskID) (*ReturnNotification, error)
}

// ReturnRepository participates in the task transaction for creation idempotency,
// bindings, and terminal return outbox records.
type ReturnRepository interface {
	TaskCreationRepository
	ReturnDeliveryRepository
}

// ReturnDeliveryService is the Hub-owned durable dispatcher.
type ReturnDeliveryService struct {
	tx       TransactionManager
	mu       sync.RWMutex
	adapters map[string]ReturnAdapter
	clock    Clock
	logger   *slog.Logger
}

func NewReturnDeliveryService(tx TransactionManager, adapter ReturnAdapter, clock Clock, logger *slog.Logger) (*ReturnDeliveryService, error) {
	if tx == nil || adapter == nil {
		return nil, errors.New("return delivery service transaction manager and adapter are required")
	}
	if clock == nil {
		clock = SystemClock{}
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &ReturnDeliveryService{
		tx:       tx,
		adapters: map[string]ReturnAdapter{ClientKindCodex: adapter},
		clock:    clock,
		logger:   logger,
	}, nil
}

// RegisterAdapter registers a client-specific ReturnAdapter keyed by client kind.
func (s *ReturnDeliveryService) RegisterAdapter(clientKind string, adapter ReturnAdapter) {
	kind := strings.TrimSpace(clientKind)
	if kind == "" || adapter == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.adapters == nil {
		s.adapters = make(map[string]ReturnAdapter)
	}
	s.adapters[kind] = adapter
}

func (s *ReturnDeliveryService) adapterFor(clientKind string) ReturnAdapter {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.adapters == nil {
		return nil
	}
	return s.adapters[strings.TrimSpace(clientKind)]
}

func (s *ReturnDeliveryService) Run(ctx context.Context) error {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	for {
		if err := s.Dispatch(ctx); err != nil && ctx.Err() == nil {
			s.logger.Warn("result return dispatch delayed", "error", err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (s *ReturnDeliveryService) Dispatch(ctx context.Context) error {
	repo := s.tx.Repositories().Returns
	items, err := repo.ListDue(ctx, s.clock.Now())
	if err != nil {
		return err
	}
	var deliveryErr error
	for _, item := range items {
		deliveryErr = errors.Join(deliveryErr, s.deliver(ctx, repo, item))
	}
	return deliveryErr
}

func (s *ReturnDeliveryService) deliver(ctx context.Context, repo ReturnDeliveryRepository, item ReturnNotification) error {
	item.NextAttempt = s.clock.Now().Add(30 * time.Second)
	adapter := s.adapterFor(item.Binding.ClientKind)
	if adapter == nil {
		if item.State != "delivery_unknown" {
			item.State = "blocked"
		}
		item.Reason = fmt.Sprintf("no return adapter registered for client kind %q", item.Binding.ClientKind)
		return repo.Update(ctx, item)
	}
	capability, err := adapter.Check(ctx, item.Binding.ThreadID)
	if err != nil || !capability.Available || item.Binding.ProfileRef != capability.ProfileRef {
		if item.State != "delivery_unknown" {
			item.State = "blocked"
		}
		item.Reason = capability.Reason
		if err != nil {
			item.Reason = err.Error()
		}
		if capability.Available && item.Binding.ProfileRef != capability.ProfileRef {
			item.Reason = "local client profile changed; original host binding requires verification"
		}
		return repo.Update(ctx, item)
	}
	request := ReturnRequest{ProfileRef: item.Binding.ProfileRef, ThreadID: item.Binding.ThreadID, NotificationID: item.ID, TaskID: string(item.TaskID), Revision: item.Revision}
	var receipt ReturnReceipt
	reconciling := item.State == "delivery_unknown"
	if item.State == "delivery_unknown" {
		receipt, err = adapter.Lookup(ctx, request)
	} else {
		claimed, claimErr := repo.Claim(ctx, item.ID, item.State, item.NextAttempt)
		if claimErr != nil || !claimed {
			return claimErr
		}
		// Persist uncertainty before the side effect so a Hub crash cannot cause a blind resend.
		item.State = "delivery_unknown"
		item.ExpectedState = "delivery_unknown"
		item.Attempts++
		receipt, err = adapter.Enqueue(ctx, request)
	}
	if err != nil && receipt.Reason == "" {
		receipt.Reason = err.Error()
	}
	if err != nil && receipt.State == "" {
		receipt.State = "delivery_unknown"
		receipt.Reason = err.Error()
	}
	if reconciling && receipt.State != "queued" {
		receipt.State = "delivery_unknown"
	}
	switch receipt.State {
	case "queued", "pending", "blocked", "delivery_unknown":
		item.State = receipt.State
	default:
		item.State = "delivery_unknown"
		receipt.Reason = fmt.Sprintf("unrecognized return receipt %q", receipt.State)
	}
	item.SubmissionID = receipt.SubmissionID
	item.Reason = receipt.Reason
	return repo.Update(ctx, item)
}
