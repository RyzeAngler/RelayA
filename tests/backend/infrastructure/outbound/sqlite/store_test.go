package sqlite_test

import (
	"context"
	"testing"
	"time"

	"github.com/relaya/relaya/src/backend/infrastructure/outbound/sqlite"
	"github.com/relaya/relaya/src/backend/application"
	"github.com/relaya/relaya/src/backend/domain/agent"
	"github.com/relaya/relaya/src/backend/domain/contextbundle"
	"github.com/relaya/relaya/src/backend/domain/identity"
	"github.com/relaya/relaya/src/backend/domain/profile"
	"github.com/relaya/relaya/src/backend/domain/result"
	"github.com/relaya/relaya/src/backend/domain/task"
	"github.com/relaya/relaya/src/backend/domain/wire"
	"github.com/relaya/relaya/src/backend/platform/eventbus"
)

type fixedClock struct{ value time.Time }

func (c fixedClock) Now() time.Time { return c.value }

func TestTaskServicePersistsCreateAndAcceptAtomically(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open("file:relaya-test?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	now := time.Date(2026, time.August, 24, 12, 0, 0, 0, time.UTC)
	originPerson, originDevice, originHub := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID()
	targetPerson, targetDevice, targetHub := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID()
	insertProfile(t, ctx, store, originPerson, originDevice, originHub, now)
	insertProfile(t, ctx, store, targetPerson, targetDevice, targetHub, now)

	events := eventbus.New()
	stream, unsubscribe := events.Subscribe(4)
	t.Cleanup(unsubscribe)
	service := application.NewTaskService(store, store, fixedClock{value: now}, events)
	created, err := service.Create(ctx, application.CreateTaskCommand{
		OriginPersonID: originPerson,
		OriginDeviceID: originDevice,
		TargetPersonID: targetPerson,
		Title:          "Review task",
		Description:    "Review the changes",
		ExpectedOutput: "A report",
		Execution:      task.ExecutionSpec{Profile: "default", TimeoutSeconds: 60},
		Context: contextbundle.NewBundle("Relevant context", []contextbundle.Item{{
			ID: "item-1", Ordinal: 1, Kind: contextbundle.KindFact, Title: "Fact", Text: "value",
		}}, now),
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if created.Status != task.StatusQueued || created.TargetDeviceID != targetDevice {
		t.Fatalf("created task = %#v", created)
	}
	persisted, err := store.Repositories().Tasks.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("get persisted task: %v", err)
	}
	if persisted.ContextBundleID != created.ContextBundleID {
		t.Fatalf("persisted context id = %s, want %s", persisted.ContextBundleID, created.ContextBundleID)
	}
	bundle, err := store.Repositories().Contexts.Get(ctx, created.ContextBundleID)
	if err != nil {
		t.Fatalf("get persisted context: %v", err)
	}
	if len(bundle.Items) != 1 || bundle.Items[0].Text != "value" {
		t.Fatalf("persisted context = %#v", bundle)
	}
	wires, err := store.Repositories().Wire.ListByAggregate(ctx, string(created.ID))
	if err != nil {
		t.Fatalf("list create wire messages: %v", err)
	}
	if len(wires) != 1 || wires[0].Status != wire.StatusPending || wires[0].Type != "task.create" {
		t.Fatalf("create wire messages = %#v", wires)
	}
	select {
	case record := <-stream:
		if record.Type != "task.created" || record.Revision != 1 {
			t.Fatalf("created event = %#v", record)
		}
	default:
		t.Fatal("create event was not published after commit")
	}

	if err := moveToPendingAcceptance(ctx, store, created.ID, now); err != nil {
		t.Fatalf("move task to pending acceptance: %v", err)
	}
	accepted, err := service.Accept(ctx, application.AcceptTaskCommand{
		TaskID:   created.ID,
		DeviceID: targetDevice,
		Mode:     task.AssignmentHuman,
		ActorID:  string(targetPerson),
	})
	if err != nil {
		t.Fatalf("Accept: %v", err)
	}
	if accepted.Status != task.StatusAccepted || accepted.Revision != 3 || accepted.CurrentAttemptID == nil {
		t.Fatalf("accepted task = %#v", accepted)
	}
	attempt, err := store.Repositories().Attempts.Get(ctx, *accepted.CurrentAttemptID)
	if err != nil {
		t.Fatalf("get persisted attempt: %v", err)
	}
	if attempt.Number != 1 || attempt.Mode != task.AssignmentHuman {
		t.Fatalf("persisted attempt = %#v", attempt)
	}
	wires, err = store.Repositories().Wire.ListByAggregate(ctx, string(created.ID))
	if err != nil {
		t.Fatalf("list accept wire messages: %v", err)
	}
	if len(wires) != 2 || wires[1].Type != "task.accept" {
		t.Fatalf("accept wire messages = %#v", wires)
	}
	select {
	case record := <-stream:
		if record.Type != "task.accepted" || record.Revision != 3 {
			t.Fatalf("accepted event = %#v", record)
		}
	default:
		t.Fatal("accept event was not published after commit")
	}
}

func TestExecutionCoordinatorPersistsAndCompletesProviderSession(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open("file:relaya-session-test?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	now := time.Date(2026, time.August, 24, 13, 0, 0, 0, time.UTC)
	originPerson, originDevice, originHub := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID()
	targetPerson, targetDevice, targetHub := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID()
	insertProfile(t, ctx, store, originPerson, originDevice, originHub, now)
	insertProfile(t, ctx, store, targetPerson, targetDevice, targetHub, now)
	agentID := identity.NewAgentID()
	if err := store.UpsertAgent(ctx, agent.Endpoint{
		ID: agentID, DeviceID: targetDevice, Provider: agent.ProviderCodex, DisplayName: "Codex", Command: "codex",
		Version: "test", Status: "online", Capabilities: agent.Capabilities{Start: true, Resume: true, Cancel: true}, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("UpsertAgent: %v", err)
	}

	tasks := application.NewTaskService(store, store, fixedClock{value: now}, eventbus.New())
	created, err := tasks.Create(ctx, application.CreateTaskCommand{
		OriginPersonID: originPerson, OriginDeviceID: originDevice, TargetPersonID: targetPerson,
		Title: "Execute task", Description: "Implement the requested change", ExpectedOutput: "A completed implementation",
		Execution: task.ExecutionSpec{TimeoutSeconds: 60}, Context: contextbundle.NewBundle("execution context", nil, now),
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := moveToPendingAcceptance(ctx, store, created.ID, now); err != nil {
		t.Fatalf("move pending: %v", err)
	}
	accepted, err := tasks.Accept(ctx, application.AcceptTaskCommand{TaskID: created.ID, DeviceID: targetDevice, AgentID: &agentID, Mode: task.AssignmentAgent, ActorID: string(targetPerson)})
	if err != nil {
		t.Fatalf("Accept: %v", err)
	}
	if accepted.CurrentAttemptID == nil {
		t.Fatal("accepted task has no attempt")
	}

	provider := &fakeProviderAdapter{handle: application.ProviderSessionHandle{ProviderSessionID: "codex-thread-123", PID: 4321}}
	coordinator := application.NewExecutionCoordinator(tasks, store, provider)
	coordinator.Execute(ctx, application.DispatchRequest{TaskID: created.ID, AttemptID: *accepted.CurrentAttemptID, AgentID: agentID})

	completed, err := store.Repositories().Tasks.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("get completed task: %v", err)
	}
	if completed.Status != task.StatusCompleted || completed.ResultBundleID == nil || completed.Revision != 6 {
		t.Fatalf("completed task = %#v", completed)
	}
	attempt, err := store.Repositories().Attempts.Get(ctx, *accepted.CurrentAttemptID)
	if err != nil {
		t.Fatalf("get attempt: %v", err)
	}
	if attempt.SessionID == nil || attempt.Status != string(task.StatusCompleted) || attempt.EndedAt == nil {
		t.Fatalf("completed attempt = %#v", attempt)
	}
	session, err := store.Repositories().Sessions.Get(ctx, *attempt.SessionID)
	if err != nil {
		t.Fatalf("get provider session: %v", err)
	}
	if session.AgentID != agentID || session.ProviderSessionID != "codex-thread-123" || session.PID != 4321 || session.Status != string(task.StatusCompleted) || session.EndedAt == nil {
		t.Fatalf("provider session = %#v", session)
	}
	if provider.observedSessionID != session.ID {
		t.Fatalf("provider started before durable session binding: observed=%s persisted=%s", provider.observedSessionID, session.ID)
	}
	if provider.startCalls != 1 || provider.resumeCalls != 0 {
		t.Fatalf("provider calls start=%d resume=%d", provider.startCalls, provider.resumeCalls)
	}
	pending, err := store.ListPendingExecutions(ctx)
	if err != nil {
		t.Fatalf("ListPendingExecutions: %v", err)
	}
	if len(pending) != 0 {
		t.Fatalf("completed execution was recovered: %#v", pending)
	}
}

func TestExecutionCoordinatorResumesPersistedProviderSession(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open("file:relaya-session-resume-test?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	now := time.Date(2026, time.August, 24, 14, 0, 0, 0, time.UTC)
	originPerson, originDevice, originHub := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID()
	targetPerson, targetDevice, targetHub := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID()
	insertProfile(t, ctx, store, originPerson, originDevice, originHub, now)
	insertProfile(t, ctx, store, targetPerson, targetDevice, targetHub, now)
	agentID := identity.NewAgentID()
	if err := store.UpsertAgent(ctx, agent.Endpoint{ID: agentID, DeviceID: targetDevice, Provider: agent.ProviderClaudeCode, DisplayName: "Claude", Command: "claude", Version: "test", Status: "online", Capabilities: agent.Capabilities{Start: true, Resume: true}, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatalf("UpsertAgent: %v", err)
	}
	tasks := application.NewTaskService(store, store, fixedClock{value: now}, eventbus.New())
	created, err := tasks.Create(ctx, application.CreateTaskCommand{OriginPersonID: originPerson, OriginDeviceID: originDevice, TargetPersonID: targetPerson, Title: "Resume task", Description: "Continue after restart", ExpectedOutput: "done", Execution: task.ExecutionSpec{TimeoutSeconds: 60}, Context: contextbundle.NewBundle("resume context", nil, now)})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := moveToPendingAcceptance(ctx, store, created.ID, now); err != nil {
		t.Fatalf("move pending: %v", err)
	}
	accepted, err := tasks.Accept(ctx, application.AcceptTaskCommand{TaskID: created.ID, DeviceID: targetDevice, AgentID: &agentID, Mode: task.AssignmentAgent, ActorID: string(targetPerson)})
	if err != nil || accepted.CurrentAttemptID == nil {
		t.Fatalf("Accept: task=%#v err=%v", accepted, err)
	}
	session, err := tasks.BeginExecutionSession(ctx, created.ID, *accepted.CurrentAttemptID, agentID, "", string(agentID))
	if err != nil {
		t.Fatalf("BeginExecutionSession: %v", err)
	}
	if err := tasks.RecordSessionProcess(ctx, created.ID, *accepted.CurrentAttemptID, session.ID, "claude-session-456", 111); err != nil {
		t.Fatalf("RecordSessionProcess: %v", err)
	}
	if err := tasks.MarkSessionRunning(ctx, created.ID, *accepted.CurrentAttemptID, session.ID, "claude-session-456", 111, string(agentID)); err != nil {
		t.Fatalf("MarkSessionRunning: %v", err)
	}
	pending, err := store.ListPendingExecutions(ctx)
	if err != nil || len(pending) != 1 {
		t.Fatalf("recoverable executions=%#v err=%v", pending, err)
	}

	provider := &fakeProviderAdapter{handle: application.ProviderSessionHandle{ProviderSessionID: "claude-session-456", PID: 222}}
	application.NewExecutionCoordinator(tasks, store, provider).Execute(ctx, pending[0])
	if provider.startCalls != 0 || provider.resumeCalls != 1 {
		t.Fatalf("provider calls start=%d resume=%d", provider.startCalls, provider.resumeCalls)
	}
	persistedSession, err := store.Repositories().Sessions.Get(ctx, session.ID)
	if err != nil {
		t.Fatalf("get resumed session: %v", err)
	}
	if persistedSession.PID != 222 || persistedSession.ProviderSessionID != "claude-session-456" || persistedSession.Status != string(task.StatusCompleted) {
		t.Fatalf("resumed session = %#v", persistedSession)
	}
}

type fakeProviderAdapter struct {
	handle            application.ProviderSessionHandle
	startCalls        int
	resumeCalls       int
	cancelCalls       int
	observedSessionID identity.SessionID
}

func (f *fakeProviderAdapter) Start(_ context.Context, job application.ExecutionJob, sessionID identity.SessionID) (application.ProviderSessionHandle, <-chan application.ProviderEvent, error) {
	f.startCalls++
	if job.Session != nil {
		f.observedSessionID = job.Session.ID
	} else {
		f.observedSessionID = sessionID
	}
	return f.handle, completedProviderEvents(f.handle.ProviderSessionID), nil
}

func (f *fakeProviderAdapter) Resume(context.Context, application.ExecutionJob, agent.Session) (application.ProviderSessionHandle, <-chan application.ProviderEvent, error) {
	f.resumeCalls++
	return f.handle, completedProviderEvents(f.handle.ProviderSessionID), nil
}

func (f *fakeProviderAdapter) Cancel(context.Context, agent.Session) error {
	f.cancelCalls++
	return nil
}

func completedProviderEvents(providerSessionID string) <-chan application.ProviderEvent {
	events := make(chan application.ProviderEvent, 3)
	events <- application.ProviderEvent{Type: application.ProviderSessionStarted, ProviderSessionID: providerSessionID}
	events <- application.ProviderEvent{Type: application.ProviderProgress, ProviderSessionID: providerSessionID, Message: "working"}
	events <- application.ProviderEvent{Type: application.ProviderCompleted, ProviderSessionID: providerSessionID, Result: result.Bundle{Summary: "done"}}
	close(events)
	return events
}

var _ application.ProviderAdapter = (*fakeProviderAdapter)(nil)

func insertProfile(t *testing.T, ctx context.Context, store *sqlite.Store, personID identity.PersonID, deviceID identity.DeviceID, hubID identity.HubID, now time.Time) {
	t.Helper()
	if err := store.UpsertPerson(ctx, profile.Person{ID: personID, DisplayName: string(personID), CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatalf("UpsertPerson: %v", err)
	}
	if err := store.UpsertDevice(ctx, profile.Device{ID: deviceID, PersonID: personID, Name: "desktop", Hostname: "localhost", OS: "darwin", Arch: "arm64", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatalf("UpsertDevice: %v", err)
	}
	if err := store.UpsertHub(ctx, profile.Hub{ID: hubID, DeviceID: deviceID, Address: "127.0.0.1", Port: 7890, AppVersion: "test", ProtocolVersion: "1", Status: "online", UpdatedAt: now}); err != nil {
		t.Fatalf("UpsertHub: %v", err)
	}
}

func moveToPendingAcceptance(ctx context.Context, store *sqlite.Store, id identity.TaskID, now time.Time) error {
	return store.WithinTx(ctx, func(repos application.Repositories) error {
		value, err := repos.Tasks.Get(ctx, id)
		if err != nil {
			return err
		}
		if err := value.Transition(task.StatusPendingAcceptance, now); err != nil {
			return err
		}
		return repos.Tasks.Update(ctx, value)
	})
}

var _ application.Clock = fixedClock{}
