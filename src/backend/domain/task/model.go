// Package task contains the task aggregate and its state machine.
package task

import (
	"errors"
	"time"

	"github.com/relaya/relaya/src/backend/domain/agent"
	"github.com/relaya/relaya/src/backend/domain/identity"
)

// Status is the lifecycle state of a task aggregate.
type Status string

const (
	// StatusQueued is the local state before the target Hub acknowledges receipt.
	StatusQueued Status = "queued"
	// StatusPendingAcceptance means the target person can act on the task.
	StatusPendingAcceptance Status = "pending_acceptance"
	// StatusAccepted means the receiver has claimed the task but has not chosen
	// a local project and Agent for execution.
	StatusAccepted Status = "accepted"
	// StatusStarting means the selected provider is being launched.
	StatusStarting Status = "starting"
	// StatusRunning means the task is actively executing.
	StatusRunning Status = "running"
	// StatusCompleted means a result bundle is available.
	StatusCompleted Status = "completed"
	// StatusRejected means the target person declined the task.
	StatusRejected Status = "rejected"
	// StatusFailed means the current attempt failed and may be retried.
	StatusFailed Status = "failed"
	// StatusCancelled means the task will not execute again.
	StatusCancelled Status = "cancelled"
)

// RecoveryLocalStateLostCode identifies a recovered execution whose local
// working state is unavailable and therefore cannot be resumed safely.
const RecoveryLocalStateLostCode = "RECOVERY_LOCAL_STATE_LOST"

// AssignmentMode identifies whether a person or provider executes an attempt.
type AssignmentMode string

const (
	// AssignmentAgent runs a provider session.
	AssignmentAgent AssignmentMode = "agent"
	// AssignmentHuman leaves execution to the target person.
	AssignmentHuman AssignmentMode = "human"
)

// ExecutionSpec contains provider-independent execution inputs.
type ExecutionSpec struct {
	Profile        string `json:"profile"`
	TimeoutSeconds int    `json:"timeout_seconds"`
}

// Task is the complete collaboration aggregate.
type Task struct {
	ID                identity.TaskID
	TraceID           string
	OriginPersonID    identity.PersonID
	OriginDeviceID    identity.DeviceID
	OriginAgentID     *identity.AgentID
	OriginSessionID   *identity.SessionID
	TargetPersonID    identity.PersonID
	TargetDeviceID    identity.DeviceID
	PreferredProvider *agent.Provider
	PreferredAgentID  *identity.AgentID
	AssignedAgentID   *identity.AgentID
	AssignmentMode    *AssignmentMode
	CurrentAttemptID  *identity.AttemptID
	Title             string
	Description       string
	ExpectedOutput    string
	Execution         ExecutionSpec
	ContextBundleID   identity.BundleID
	ResultBundleID    *identity.BundleID
	Status            Status
	Revision          uint64
	FailureCode       string
	FailureMessage    string
	CreatedAt         time.Time
	ReceivedAt        *time.Time
	UpdatedAt         time.Time
	AcceptedAt        *time.Time
	StartedAt         *time.Time
	CompletedAt       *time.Time
	CancelRequestedAt *time.Time
}

// Attempt is one concrete execution of a task.
type Attempt struct {
	ID              identity.AttemptID
	TaskID          identity.TaskID
	Number          int
	Mode            AssignmentMode
	AgentID         *identity.AgentID
	LocalWorkingDir string
	SessionID       *identity.SessionID
	Status          string
	FailureCode     string
	FailureMessage  string
	CreatedAt       time.Time
	StartedAt       *time.Time
	EndedAt         *time.Time
}

// ErrInvalidTransition indicates an illegal task state change.
var ErrInvalidTransition = errors.New("invalid task state transition")

// ErrInvalidAssignment indicates that an assignment does not match the task.
var ErrInvalidAssignment = errors.New("invalid task assignment")

// NewParams contains the required fields to construct a new queued task.
type NewParams struct {
	ID                identity.TaskID
	TraceID           string
	OriginPersonID    identity.PersonID
	OriginDeviceID    identity.DeviceID
	TargetPersonID    identity.PersonID
	TargetDeviceID    identity.DeviceID
	PreferredProvider *agent.Provider
	PreferredAgentID  *identity.AgentID
	Title             string
	Description       string
	ExpectedOutput    string
	Execution         ExecutionSpec
	ContextID         identity.BundleID
	Now               time.Time
}

// New creates a queued task with revision one.
func New(params NewParams) *Task {
	now := params.Now.UTC()
	return &Task{
		ID:                params.ID,
		TraceID:           params.TraceID,
		OriginPersonID:    params.OriginPersonID,
		OriginDeviceID:    params.OriginDeviceID,
		TargetPersonID:    params.TargetPersonID,
		TargetDeviceID:    params.TargetDeviceID,
		PreferredProvider: params.PreferredProvider,
		PreferredAgentID:  params.PreferredAgentID,
		Title:             params.Title,
		Description:       params.Description,
		ExpectedOutput:    params.ExpectedOutput,
		Execution:         params.Execution,
		ContextBundleID:   params.ContextID,
		Status:            StatusQueued,
		Revision:          1,
		CreatedAt:         now,
		UpdatedAt:         now,
	}
}

// NewAttempt creates an accepted attempt awaiting provider or human execution.
func NewAttempt(taskID identity.TaskID, number int, mode AssignmentMode, agentID *identity.AgentID, now time.Time) *Attempt {
	return &Attempt{
		ID:        identity.NewAttemptID(),
		TaskID:    taskID,
		Number:    number,
		Mode:      mode,
		AgentID:   agentID,
		Status:    string(StatusAccepted),
		CreatedAt: now.UTC(),
	}
}

// Assign binds the task to one execution mode and, for Agent mode, one endpoint.
func (t *Task) Assign(mode AssignmentMode, agentID *identity.AgentID, attemptID identity.AttemptID, now time.Time) error {
	if err := validateAssignment(mode, agentID); err != nil {
		return err
	}
	t.AssignmentMode = &mode
	t.AssignedAgentID = agentID
	t.CurrentAttemptID = &attemptID
	t.Revision++
	t.UpdatedAt = now.UTC()
	return nil
}

// Start assigns the task and moves it into provider startup as one revision.
// The combined mutation is the first wire-visible execution state.
func (t *Task) Start(mode AssignmentMode, agentID *identity.AgentID, attemptID identity.AttemptID, now time.Time) error {
	if err := validateAssignment(mode, agentID); err != nil {
		return err
	}
	if !validTransition(t.Status, StatusStarting) {
		return ErrInvalidTransition
	}
	t.AssignmentMode = &mode
	t.AssignedAgentID = agentID
	t.CurrentAttemptID = &attemptID
	return t.Transition(StatusStarting, now)
}

func validateAssignment(mode AssignmentMode, agentID *identity.AgentID) error {
	if mode != AssignmentAgent && mode != AssignmentHuman {
		return ErrInvalidAssignment
	}
	if mode == AssignmentAgent && agentID == nil {
		return ErrInvalidAssignment
	}
	if mode == AssignmentHuman && agentID != nil {
		return ErrInvalidAssignment
	}
	return nil
}

// Transition changes the task state and increments its revision.
func (t *Task) Transition(next Status, now time.Time) error {
	if !validTransition(t.Status, next) {
		return ErrInvalidTransition
	}
	t.Status = next
	t.Revision++
	t.UpdatedAt = now.UTC()
	if next == StatusAccepted {
		t.AcceptedAt = new(now.UTC())
	}
	if next == StatusRunning && t.StartedAt == nil {
		t.StartedAt = new(now.UTC())
	}
	if next == StatusCompleted || next == StatusRejected || next == StatusCancelled {
		t.CompletedAt = new(now.UTC())
	}
	return nil
}

func validTransition(from, to Status) bool {
	switch from {
	case StatusQueued:
		return to == StatusPendingAcceptance || to == StatusCancelled || to == StatusFailed
	case StatusPendingAcceptance:
		return to == StatusAccepted || to == StatusRejected || to == StatusCancelled
	case StatusAccepted:
		return to == StatusStarting || to == StatusRunning || to == StatusFailed || to == StatusCancelled
	case StatusStarting:
		return to == StatusRunning || to == StatusFailed || to == StatusCancelled
	case StatusRunning:
		return to == StatusCompleted || to == StatusFailed || to == StatusCancelled
	case StatusFailed:
		return to == StatusAccepted || to == StatusCancelled
	default:
		return false
	}
}
