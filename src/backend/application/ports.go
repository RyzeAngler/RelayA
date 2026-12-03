// Package application contains use cases shared by MCP, Desktop, and Hub entry points.
package application

import (
	"context"
	"time"

	"github.com/suxuan/suxuan/src/backend/domain/agent"
	"github.com/suxuan/suxuan/src/backend/domain/artifact"
	"github.com/suxuan/suxuan/src/backend/domain/contextbundle"
	"github.com/suxuan/suxuan/src/backend/domain/event"
	"github.com/suxuan/suxuan/src/backend/domain/identity"
	"github.com/suxuan/suxuan/src/backend/domain/result"
	"github.com/suxuan/suxuan/src/backend/domain/task"
	"github.com/suxuan/suxuan/src/backend/domain/wire"
)

// Repositories groups the repositories used inside one database transaction.
type Repositories struct {
	Tasks     TaskRepository
	Attempts  AttemptRepository
	Agents    AgentRepository
	Sessions  SessionRepository
	Contexts  ContextRepository
	Results   ResultRepository
	Artifacts ArtifactRepository
	Events    EventRepository
	Wire      WireRepository
	Returns   ReturnRepository
}

// AgentRepository contains agent checks that must participate in task
// transactions. Implementations must evaluate availability using the same
// transaction connection passed to WithinTx.
type AgentRepository interface {
	EnsureExecutionAvailable(context.Context, identity.AgentID, identity.DeviceID) error
}

// SessionRepository persists one provider runtime session and its resumable
// provider identity. Attempts reference these records through session_id.
type SessionRepository interface {
	Insert(context.Context, *agent.Session) error
	Get(context.Context, identity.SessionID) (*agent.Session, error)
	Update(context.Context, *agent.Session) error
}

// TransactionManager executes a callback atomically against the local store.
type TransactionManager interface {
	WithinTx(context.Context, func(Repositories) error) error
	Repositories() Repositories
}

// TaskRepository persists task aggregates.
type TaskRepository interface {
	Insert(context.Context, *task.Task) error
	Get(context.Context, identity.TaskID) (*task.Task, error)
	Update(context.Context, *task.Task) error
}

// AttemptRepository persists task attempts.
type AttemptRepository interface {
	Insert(context.Context, *task.Attempt) error
	Get(context.Context, identity.AttemptID) (*task.Attempt, error)
	Update(context.Context, *task.Attempt) error
	NextNumber(context.Context, identity.TaskID) (int, error)
}

// ContextRepository persists context bundles and their items.
type ContextRepository interface {
	Insert(context.Context, contextbundle.Bundle) error
	Get(context.Context, identity.BundleID) (contextbundle.Bundle, error)
}

// ResultRepository persists structured results.
type ResultRepository interface {
	Insert(context.Context, result.Bundle) error
	Get(context.Context, identity.BundleID) (result.Bundle, error)
}

// ArtifactRepository persists file metadata and transfer state. File bytes
// remain in the configured file directory, not in SQLite.
type ArtifactRepository interface {
	Insert(context.Context, *artifact.Artifact) error
	Get(context.Context, identity.ArtifactID) (*artifact.Artifact, error)
	Update(context.Context, *artifact.Artifact) error
	Delete(context.Context, identity.ArtifactID) error
}

// EventRepository persists immutable task events.
type EventRepository interface {
	Insert(context.Context, *event.Event) error
	Get(context.Context, identity.TaskID, uint64) (*event.Event, error)
}

// WireRepository persists Hub outbox and inbox messages.
type WireRepository interface {
	Insert(context.Context, wire.Message) error
	Get(context.Context, string) (wire.Message, error)
	ListByAggregate(context.Context, string) ([]wire.Message, error)
	ListDue(context.Context, time.Time, int) ([]wire.Message, error)
	MarkSent(context.Context, string, int, time.Time) error
	MarkRetry(context.Context, string, int, *time.Time, wire.Status) error
	MarkAcknowledged(context.Context, string, time.Time) error
	SupersedeStream(context.Context, identity.HubID, string, string) error
	SaveInboundAck(context.Context, string, wire.Ack) error
	GetInboundAck(context.Context, string) (wire.Ack, bool, error)
}

// WireTransport sends encrypted Hub envelopes and exposes received envelopes.
// The application layer knows nothing about TCP, framing, or LAN discovery.
type WireTransport interface {
	Send(context.Context, identity.HubID, wire.Envelope) error
	Messages() <-chan wire.Envelope
}

// Route identifies the target device and its serving Hub.
type Route struct {
	PersonID identity.PersonID
	DeviceID identity.DeviceID
	HubID    identity.HubID
}

// RouteResolver resolves a person or device to the correct local peer.
type RouteResolver interface {
	ResolveTaskRoute(context.Context, identity.PersonID, *agent.Provider, *identity.AgentID) (Route, error)
	HubForDevice(context.Context, identity.DeviceID) (identity.HubID, error)
}

// Clock supplies time to application services and makes state transitions testable.
type Clock interface {
	Now() time.Time
}

// EventBus publishes committed domain events to UI and runtime subscribers.
type EventBus interface {
	Publish(*event.Event)
}

// SystemClock reads the current UTC time.
type SystemClock struct{}

// Now returns the current UTC time.
func (SystemClock) Now() time.Time { return time.Now().UTC() }

// Narrow service-to-service interfaces so Desktop, MCP, Execution, and Wire
// delivery depend on abstractions rather than concrete TaskService/Supervisor types.

type DesktopTaskCommands interface {
	Get(context.Context, identity.TaskID) (*task.Task, error)
	Accept(context.Context, AcceptTaskCommand) (*task.Task, error)
	Start(context.Context, StartTaskCommand) (*task.Task, error)
	AcceptAndStart(context.Context, StartTaskCommand, identity.PersonID) (*task.Task, error)
	Reject(context.Context, RejectTaskCommand) error
	Cancel(context.Context, CancelTaskCommand) error
	Fail(context.Context, FailTaskCommand) error
}

type MCPTaskCommands interface {
	Get(context.Context, identity.TaskID) (*task.Task, error)
	Create(context.Context, CreateTaskCommand) (*task.Task, error)
	Cancel(context.Context, CancelTaskCommand) error
}

type ExecutionTaskCommands interface {
	Get(context.Context, identity.TaskID) (*task.Task, error)
	BeginExecutionSession(context.Context, identity.TaskID, identity.AttemptID, identity.AgentID, string) (*agent.Session, error)
	RecordSessionProcess(context.Context, identity.TaskID, identity.AttemptID, identity.SessionID, string, int) error
	MarkSessionRunning(context.Context, identity.TaskID, identity.AttemptID, identity.SessionID, string, int, string) error
	TouchSession(context.Context, identity.SessionID) error
	Complete(context.Context, CompleteTaskCommand) error
	Fail(context.Context, FailTaskCommand) error
}

type ExecutionSupervisorPort interface {
	Register(agent.Session)
	Update(agent.Session)
	Unregister(identity.SessionID)
	Start(context.Context, ExecutionJob, identity.SessionID) (ProviderSessionHandle, <-chan ProviderEvent, error)
	Resume(context.Context, ExecutionJob, agent.Session) (ProviderSessionHandle, <-chan ProviderEvent, error)
	Cancel(context.Context, agent.Session) error
}

type ExecutionRunner interface {
	Execute(context.Context, DispatchRequest) error
}

type WireTaskApplier interface {
	ApplyInboundTask(context.Context, wire.Envelope, identity.PersonID, identity.DeviceID) (wire.Ack, error)
	MarkDelivered(context.Context, identity.TaskID, uint64, string) error
}
