package application_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/relaya/relaya/src/backend/application"
	"github.com/relaya/relaya/src/backend/domain/agent"
	"github.com/relaya/relaya/src/backend/domain/artifact"
	"github.com/relaya/relaya/src/backend/domain/contextbundle"
	"github.com/relaya/relaya/src/backend/domain/event"
	"github.com/relaya/relaya/src/backend/domain/identity"
	"github.com/relaya/relaya/src/backend/domain/profile"
	"github.com/relaya/relaya/src/backend/domain/task"
	"github.com/relaya/relaya/src/backend/domain/wire"
	"github.com/relaya/relaya/src/backend/infrastructure/outbound/filestore"
	"github.com/relaya/relaya/src/backend/infrastructure/outbound/sqlite"
	"github.com/relaya/relaya/src/backend/platform/eventbus"
)

type wireTestClock struct{ now time.Time }

func (c wireTestClock) Now() time.Time { return c.now }

func TestApplyInboundTaskCreateAndStateIsIdempotent(t *testing.T) {
	ctx := context.Background()
	store := openWireTestStore(t, "file:wire-inbound-test?mode=memory&cache=shared")
	now := time.Date(2026, time.August, 25, 10, 0, 0, 0, time.UTC)
	localPerson, localDevice, localHub := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID()
	originPerson, originDevice, originHub := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID()
	insertWireProfile(t, ctx, store, localPerson, localDevice, localHub, now)
	insertWireProfile(t, ctx, store, originPerson, originDevice, originHub, now)

	taskValue := task.New(task.NewParams{ID: identity.NewTaskID(), TraceID: identity.NewTraceID(), OriginPersonID: originPerson, OriginDeviceID: originDevice, TargetPersonID: localPerson, TargetDeviceID: localDevice, Title: "Review", Description: "Review the change", ExpectedOutput: "A report", ContextID: identity.NewBundleID(), Now: now})
	bundle := contextbundle.NewBundle("context", []contextbundle.Item{{ID: "item-1", Ordinal: 1, Kind: contextbundle.KindFact, Title: "fact", Text: "value"}}, now)
	taskValue.ContextBundleID = bundle.ID
	payload, err := json.Marshal(wire.TaskStatePayload{Task: taskValue, Context: &bundle})
	if err != nil {
		t.Fatalf("marshal task.create: %v", err)
	}
	envelope := wire.Envelope{Version: "1", ID: "wire-create-1", Type: "task.create", FromHubID: originHub, ToHubID: localHub, AggregateID: string(taskValue.ID), AggregateRevision: taskValue.Revision, SentAt: now, Payload: payload}

	service, err := application.NewTaskService(store, store, wireTestClock{now}, eventbus.New(), application.ExecutionCancellerFunc(func(context.Context, agent.Session) error { return nil }), filestore.New())
	if err != nil {
		t.Fatalf("NewTaskService: %v", err)
	}
	ack, err := service.ApplyInboundTask(ctx, envelope, localPerson, localDevice)
	if err != nil {
		t.Fatalf("apply task.create: %v", err)
	}
	if ack.Status != wire.AckProcessed || ack.AggregateRevision != 2 {
		t.Fatalf("task.create ack = %#v", ack)
	}
	received, err := store.Repositories().Tasks.Get(ctx, taskValue.ID)
	if err != nil {
		t.Fatalf("get received task: %v", err)
	}
	if received.Status != task.StatusPendingAcceptance || received.Revision != 2 || received.ReceivedAt == nil {
		t.Fatalf("received task = %#v", received)
	}
	if _, err := store.Repositories().Contexts.Get(ctx, bundle.ID); err != nil {
		t.Fatalf("get received context: %v", err)
	}
	duplicate, err := service.ApplyInboundTask(ctx, envelope, localPerson, localDevice)
	if err != nil {
		t.Fatalf("apply duplicate task.create: %v", err)
	}
	if duplicate.Status != wire.AckProcessed || duplicate.AggregateRevision != ack.AggregateRevision {
		t.Fatalf("duplicate ack = %#v", duplicate)
	}

	remote := *taskValue
	if err := remote.Transition(task.StatusPendingAcceptance, now); err != nil {
		t.Fatalf("rebuild remote pending state: %v", err)
	}
	if err := remote.Transition(task.StatusAccepted, now); err != nil {
		t.Fatalf("advance remote accepted state: %v", err)
	}
	stateEvent := event.New(remote.ID, remote.TraceID, remote.Revision, "task.accepted", "person", string(localPerson), nil, now)
	statePayload, err := json.Marshal(wire.TaskStatePayload{Task: &remote, Event: stateEvent})
	if err != nil {
		t.Fatalf("marshal task.accept: %v", err)
	}
	stateEnvelope := wire.Envelope{Version: "1", ID: "wire-accept-1", Type: "task.accept", FromHubID: localHub, ToHubID: originHub, AggregateID: string(remote.ID), AggregateRevision: remote.Revision, SentAt: now, Payload: statePayload}
	accepted, err := service.ApplyInboundTask(ctx, stateEnvelope, originPerson, originDevice)
	if err != nil {
		t.Fatalf("apply task.accept: %v", err)
	}
	if accepted.Status != wire.AckProcessed || accepted.AggregateRevision != 3 {
		t.Fatalf("task.accept ack = %#v", accepted)
	}
	persisted, err := store.Repositories().Tasks.Get(ctx, remote.ID)
	if err != nil {
		t.Fatalf("get accepted task: %v", err)
	}
	if persisted.Status != task.StatusAccepted || persisted.CurrentAttemptID != nil {
		t.Fatalf("accepted task = %#v", persisted)
	}
}

func TestInboundCancelStopsSessionBeforePublishingCancelled(t *testing.T) {
	ctx := context.Background()
	store := openWireTestStore(t, "file:wire-cancel-test?mode=memory&cache=shared")
	now := time.Date(2026, time.August, 25, 10, 30, 0, 0, time.UTC)
	localPerson, localDevice, localHub := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID()
	originPerson, originDevice, originHub := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID()
	insertWireProfile(t, ctx, store, localPerson, localDevice, localHub, now)
	insertWireProfile(t, ctx, store, originPerson, originDevice, originHub, now)
	agentID := identity.NewAgentID()
	if err := store.UpsertAgent(ctx, agent.Endpoint{ID: agentID, DeviceID: localDevice, Provider: agent.ProviderCodex, DisplayName: "Codex", Command: "codex", Version: "test", Status: "online", Shared: true, Capabilities: agent.Capabilities{Start: true, Cancel: true}, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatalf("upsert Agent: %v", err)
	}
	cancelled := 0
	service, err := application.NewTaskService(store, store, wireTestClock{now}, eventbus.New(), application.ExecutionCancellerFunc(func(context.Context, agent.Session) error {
		cancelled++
		return nil
	}), filestore.New())
	if err != nil {
		t.Fatalf("NewTaskService: %v", err)
	}
	value := task.New(task.NewParams{ID: identity.NewTaskID(), TraceID: identity.NewTraceID(), OriginPersonID: originPerson, OriginDeviceID: originDevice, TargetPersonID: localPerson, TargetDeviceID: localDevice, Title: "Cancel me", Description: "Long task", ExpectedOutput: "done", ContextID: identity.NewBundleID(), Now: now})
	bundle := contextbundle.NewBundle("context", nil, now)
	value.ContextBundleID = bundle.ID
	payload, err := json.Marshal(wire.TaskStatePayload{Task: value, Context: &bundle})
	if err != nil {
		t.Fatalf("marshal create: %v", err)
	}
	create := wire.Envelope{Version: "1", ID: "cancel-create", Type: "task.create", FromHubID: originHub, ToHubID: localHub, AggregateID: string(value.ID), AggregateRevision: value.Revision, SentAt: now, Payload: payload}
	if ack, err := service.ApplyInboundTask(ctx, create, localPerson, localDevice); err != nil || ack.Status != wire.AckProcessed {
		t.Fatalf("apply create: ack=%#v err=%v", ack, err)
	}
	pending, err := store.Repositories().Tasks.Get(ctx, value.ID)
	if err != nil {
		t.Fatalf("get pending task: %v", err)
	}
	accepted, err := service.Accept(ctx, application.AcceptTaskCommand{TaskID: value.ID, DeviceID: localDevice, ExpectedRevision: pending.Revision, ActorID: string(localPerson)})
	if err != nil {
		t.Fatalf("accept task: %v", err)
	}
	started, err := service.Start(ctx, application.StartTaskCommand{TaskID: value.ID, DeviceID: localDevice, AgentID: agentID, LocalWorkingDir: t.TempDir(), ExpectedRevision: accepted.Revision})
	if err != nil || started.CurrentAttemptID == nil {
		t.Fatalf("start task: task=%#v err=%v", started, err)
	}
	session, err := service.BeginExecutionSession(ctx, started.ID, *started.CurrentAttemptID, agentID, t.TempDir())
	if err != nil {
		t.Fatalf("begin execution session: %v", err)
	}
	if err := service.RecordSessionProcess(ctx, value.ID, *started.CurrentAttemptID, session.ID, "codex-session", 42); err != nil {
		t.Fatalf("record process: %v", err)
	}
	if err := service.MarkSessionRunning(ctx, value.ID, *started.CurrentAttemptID, session.ID, "codex-session", 42, string(agentID)); err != nil {
		t.Fatalf("mark running: %v", err)
	}
	running, err := store.Repositories().Tasks.Get(ctx, value.ID)
	if err != nil {
		t.Fatalf("get running task: %v", err)
	}
	cancelPayload, err := json.Marshal(wire.TaskStatePayload{Task: running, Event: event.New(running.ID, running.TraceID, running.Revision, "task.cancel.requested", "person", string(originPerson), nil, now)})
	if err != nil {
		t.Fatalf("marshal cancel: %v", err)
	}
	cancel := wire.Envelope{Version: "1", ID: "cancel-request", Type: "task.cancel.request", FromHubID: originHub, ToHubID: localHub, AggregateID: string(value.ID), AggregateRevision: running.Revision, SentAt: now, Payload: cancelPayload}
	ack, err := service.ApplyInboundTask(ctx, cancel, localPerson, localDevice)
	if err != nil || ack.Status != wire.AckProcessed {
		t.Fatalf("apply cancel: ack=%#v err=%v", ack, err)
	}
	if cancelled != 1 {
		t.Fatalf("canceller calls = %d, want 1", cancelled)
	}
	cancelledTask, err := store.Repositories().Tasks.Get(ctx, value.ID)
	if err != nil {
		t.Fatalf("get cancelled task: %v", err)
	}
	if cancelledTask.Status != task.StatusCancelled || cancelledTask.Revision != running.Revision+1 {
		t.Fatalf("cancelled task = %#v", cancelledTask)
	}
	cancelledAttempt, err := store.Repositories().Attempts.Get(ctx, *cancelledTask.CurrentAttemptID)
	if err != nil {
		t.Fatalf("get cancelled attempt: %v", err)
	}
	if cancelledAttempt.Status != string(task.StatusCancelled) || cancelledAttempt.EndedAt == nil {
		t.Fatalf("cancelled attempt = %#v", cancelledAttempt)
	}
	duplicate, err := service.ApplyInboundTask(ctx, cancel, localPerson, localDevice)
	if err != nil || duplicate.Status != wire.AckProcessed {
		t.Fatalf("apply duplicate cancel: ack=%#v err=%v", duplicate, err)
	}
	if cancelled != 1 {
		t.Fatalf("duplicate cancel invoked canceller %d times", cancelled)
	}
}

func TestLocalCancelRecordsRequestWithoutFakingRemoteTerminalState(t *testing.T) {
	ctx := context.Background()
	store := openWireTestStore(t, "file:wire-cancel-request-test?mode=memory&cache=shared")
	now := time.Date(2026, time.August, 25, 10, 45, 0, 0, time.UTC)
	originPerson, originDevice, originHub := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID()
	targetPerson, targetDevice, targetHub := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID()
	insertWireProfile(t, ctx, store, originPerson, originDevice, originHub, now)
	insertWireProfile(t, ctx, store, targetPerson, targetDevice, targetHub, now)
	if err := store.UpsertAgent(ctx, agent.Endpoint{ID: identity.NewAgentID(), DeviceID: targetDevice, Provider: agent.ProviderCodex, DisplayName: "Codex", Version: "test", Status: "online", Shared: true, Capabilities: agent.Capabilities{Start: true}, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatalf("upsert Agent: %v", err)
	}
	service, err := application.NewTaskService(store, store, wireTestClock{now}, eventbus.New(), application.ExecutionCancellerFunc(func(context.Context, agent.Session) error {
		return errors.New("unexpected local provider cancellation")
	}), filestore.New())
	if err != nil {
		t.Fatalf("NewTaskService: %v", err)
	}
	created, err := service.Create(ctx, application.CreateTaskCommand{OriginPersonID: originPerson, OriginDeviceID: originDevice, TargetPersonID: targetPerson, Title: "Remote cancel", Description: "wait for cancellation", ExpectedOutput: "cancelled", Context: contextbundle.NewBundle("context", nil, now)})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	if err := moveWireTaskToPendingAcceptance(ctx, store, created.ID, now); err != nil {
		t.Fatalf("move task to pending acceptance: %v", err)
	}
	if err := service.Cancel(ctx, application.CancelTaskCommand{TaskID: created.ID, ActorID: string(originPerson)}); err != nil {
		t.Fatalf("cancel task: %v", err)
	}
	persisted, err := store.Repositories().Tasks.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("get task: %v", err)
	}
	if persisted.Status != task.StatusPendingAcceptance || persisted.CancelRequestedAt == nil {
		t.Fatalf("local cancellation changed terminal state: %#v", persisted)
	}
	messages, err := store.Repositories().Wire.ListByAggregate(ctx, string(created.ID))
	if err != nil {
		t.Fatalf("list task messages: %v", err)
	}
	if len(messages) != 2 || messages[1].Type != "task.cancel.request" || messages[1].AggregateRevision != persisted.Revision {
		t.Fatalf("cancellation messages = %#v", messages)
	}
}

func TestWireDeliveryRetriesAndAcknowledgesOutbox(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	store := openWireTestStore(t, "file:wire-delivery-test?mode=memory&cache=shared")
	now := time.Date(2026, time.August, 25, 11, 0, 0, 0, time.UTC)
	localPerson, localDevice, localHub := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID()
	originPerson, originDevice, originHub := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID()
	insertWireProfile(t, ctx, store, localPerson, localDevice, localHub, now)
	insertWireProfile(t, ctx, store, originPerson, originDevice, originHub, now)

	created := task.New(task.NewParams{ID: identity.NewTaskID(), TraceID: identity.NewTraceID(), OriginPersonID: localPerson, OriginDeviceID: localDevice, TargetPersonID: originPerson, TargetDeviceID: originDevice, Title: "Delegate", Description: "Do work", ExpectedOutput: "done", ContextID: identity.NewBundleID(), Now: now})
	bundle := contextbundle.NewBundle("context", nil, now)
	created.ContextBundleID = bundle.ID
	message := wire.NewOutbound(originHub, "task.create", string(created.ID), created.Revision, []byte(`{"task":{}}`), now)
	if err := store.WithinTx(ctx, func(repos application.Repositories) error {
		if err := repos.Contexts.Insert(ctx, bundle); err != nil {
			return err
		}
		if err := repos.Tasks.Insert(ctx, created); err != nil {
			return err
		}
		return repos.Wire.Insert(ctx, message)
	}); err != nil {
		t.Fatalf("insert outbox fixture: %v", err)
	}

	transport := newRetryingTransport()
	service, err := application.NewTaskService(store, store, wireTestClock{now}, eventbus.New(), application.ExecutionCancellerFunc(func(context.Context, agent.Session) error { return nil }), filestore.New())
	if err != nil {
		t.Fatalf("NewTaskService: %v", err)
	}
	artifacts, err := application.NewArtifactService(store, filestore.New(), t.TempDir(), localPerson, application.SystemClock{})
	if err != nil {
		t.Fatalf("NewArtifactService: %v", err)
	}
	delivery, err := application.NewWireDeliveryService(store, service, transport, artifacts, localHub, localPerson, localDevice, application.SystemClock{}, nil)
	if err != nil {
		t.Fatalf("NewWireDeliveryService: %v", err)
	}
	go func() { _ = delivery.Run(ctx) }()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		persisted, err := store.Repositories().Wire.Get(context.Background(), message.ID)
		if err == nil && persisted.Status == wire.StatusAcknowledged {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	persisted, err := store.Repositories().Wire.Get(context.Background(), message.ID)
	if err != nil {
		t.Fatalf("get delivered wire: %v", err)
	}
	if persisted.Status != wire.StatusAcknowledged || persisted.Attempts < 2 {
		t.Fatalf("delivered wire = %#v", persisted)
	}
	deliveredTask, err := store.Repositories().Tasks.Get(context.Background(), created.ID)
	if err != nil {
		t.Fatalf("get delivered task: %v", err)
	}
	if deliveredTask.Status != task.StatusPendingAcceptance || deliveredTask.Revision != 2 {
		t.Fatalf("delivered task = %#v", deliveredTask)
	}
}

type supervisorProvider struct {
	cancelled identity.SessionID
	calls     int
}

func (p *supervisorProvider) Start(context.Context, application.ExecutionJob, identity.SessionID) (application.ProviderSessionHandle, <-chan application.ProviderEvent, error) {
	return application.ProviderSessionHandle{}, nil, errors.New("not used")
}

func (p *supervisorProvider) Resume(context.Context, application.ExecutionJob, agent.Session) (application.ProviderSessionHandle, <-chan application.ProviderEvent, error) {
	return application.ProviderSessionHandle{}, nil, errors.New("not used")
}

func (p *supervisorProvider) Cancel(_ context.Context, session agent.Session) error {
	p.calls++
	if p.calls > 1 {
		return application.ErrSessionNotActive
	}
	p.cancelled = session.ID
	return nil
}

func TestExecutionSupervisorCancelsRegisteredProviderSession(t *testing.T) {
	provider := &supervisorProvider{}
	supervisor, err := application.NewExecutionSupervisor(provider)
	if err != nil {
		t.Fatalf("NewExecutionSupervisor: %v", err)
	}
	session := agent.Session{ID: identity.NewSessionID(), AgentID: identity.NewAgentID(), ProviderSessionID: "provider-session", PID: 42}
	supervisor.Register(session)
	if err := supervisor.Cancel(context.Background(), session); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if provider.cancelled != session.ID {
		t.Fatalf("provider cancelled session = %s, want %s", provider.cancelled, session.ID)
	}
	supervisor.Unregister(session.ID)
	if err := supervisor.Cancel(context.Background(), session); !errors.Is(err, application.ErrSessionNotActive) {
		t.Fatalf("second cancel = %v, want ErrSessionNotActive", err)
	}
}

func TestArtifactTransferWritesChunksAndVerifiesHash(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, time.August, 25, 12, 0, 0, 0, time.UTC)
	sourceStore := openWireTestStore(t, "file:artifact-source-test?mode=memory&cache=shared")
	targetStore := openWireTestStore(t, "file:artifact-target-test?mode=memory&cache=shared")
	sourcePerson, sourceDevice, sourceHub := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID()
	targetPerson, targetDevice, targetHub := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID()
	insertWireProfile(t, ctx, sourceStore, sourcePerson, sourceDevice, sourceHub, now)
	insertWireProfile(t, ctx, targetStore, targetPerson, targetDevice, targetHub, now)

	sourceDir := t.TempDir()
	targetDir := t.TempDir()
	sourcePath := filepath.Join(sourceDir, "input.txt")
	content := []byte("RelayA artifact transfer with durable chunks")
	if err := os.WriteFile(sourcePath, content, 0o600); err != nil {
		t.Fatalf("write source artifact: %v", err)
	}
	sourceArtifacts, err := application.NewArtifactService(sourceStore, filestore.New(), sourceDir, sourcePerson, wireTestClock{now})
	if err != nil {
		t.Fatalf("NewArtifactService source: %v", err)
	}
	registered, err := sourceArtifacts.RegisterLocal(ctx, sourcePath, "input.txt", "text/plain", nil)
	if err != nil {
		t.Fatalf("register artifact: %v", err)
	}
	bundle := contextbundle.NewBundle("file context", []contextbundle.Item{{ID: "file-item", Ordinal: 1, Kind: contextbundle.KindArtifact, Title: "input.txt", ArtifactID: &registered.ID}}, now)
	payload, err := json.Marshal(wire.TaskStatePayload{Context: &bundle})
	if err != nil {
		t.Fatalf("marshal artifact context: %v", err)
	}
	if err := sourceArtifacts.EnqueueForTask(ctx, targetHub, identity.NewTaskID(), payload); err != nil {
		t.Fatalf("enqueue artifact: %v", err)
	}
	messages, err := sourceStore.Repositories().Wire.ListByAggregate(ctx, string(registered.ID))
	if err != nil {
		t.Fatalf("list artifact messages: %v", err)
	}
	if len(messages) != 3 || messages[0].Type != "file.offer" || messages[1].Type != "file.chunk" || messages[2].Type != "file.complete" {
		t.Fatalf("artifact messages = %#v", messages)
	}
	targetArtifacts, err := application.NewArtifactService(targetStore, filestore.New(), targetDir, targetPerson, wireTestClock{now})
	if err != nil {
		t.Fatalf("NewArtifactService target: %v", err)
	}
	for _, message := range messages {
		envelope := wire.Envelope{Version: "1", ID: message.ID, Type: message.Type, FromHubID: sourceHub, ToHubID: targetHub, AggregateID: message.AggregateID, AggregateRevision: message.AggregateRevision, SentAt: now, Payload: message.Payload}
		ack, applyErr := targetArtifacts.ApplyInbound(ctx, envelope)
		if applyErr != nil {
			t.Fatalf("apply %s: %v", message.Type, applyErr)
		}
		if ack.Status != wire.AckProcessed {
			t.Fatalf("apply %s ack = %#v", message.Type, ack)
		}
		duplicate, duplicateErr := targetArtifacts.ApplyInbound(ctx, envelope)
		if duplicateErr != nil || duplicate.Status != wire.AckProcessed {
			t.Fatalf("apply duplicate %s: ack=%#v err=%v", message.Type, duplicate, duplicateErr)
		}
	}
	received, err := targetStore.Repositories().Artifacts.Get(ctx, registered.ID)
	if err != nil {
		t.Fatalf("get received artifact: %v", err)
	}
	if received.Status != artifact.StatusReady || received.SizeBytes != int64(len(content)) {
		t.Fatalf("received artifact = %#v", received)
	}
	actual, err := os.ReadFile(received.Path)
	if err != nil {
		t.Fatalf("read received artifact: %v", err)
	}
	if string(actual) != string(content) {
		t.Fatalf("received content = %q, want %q", actual, content)
	}
	received.Status = artifact.StatusReceiving
	if err := targetStore.Repositories().Artifacts.Update(ctx, received); err != nil {
		t.Fatalf("simulate post-rename database state: %v", err)
	}
	completeMessage := messages[len(messages)-1]
	completeEnvelope := wire.Envelope{Version: "1", ID: completeMessage.ID, Type: completeMessage.Type, FromHubID: sourceHub, ToHubID: targetHub, AggregateID: completeMessage.AggregateID, AggregateRevision: completeMessage.AggregateRevision, SentAt: now, Payload: completeMessage.Payload}
	recoveredAck, err := targetArtifacts.ApplyInbound(ctx, completeEnvelope)
	if err != nil || recoveredAck.Status != wire.AckProcessed {
		t.Fatalf("recover ready artifact after rename = %#v, %v", recoveredAck, err)
	}
	recovered, err := targetStore.Repositories().Artifacts.Get(ctx, registered.ID)
	if err != nil || recovered.Status != artifact.StatusReady {
		t.Fatalf("recovered artifact = %#v, %v", recovered, err)
	}
}

func TestArtifactTransferRejectsTaskMismatchAndMisalignedChunk(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, time.August, 25, 13, 0, 0, 0, time.UTC)
	sourceStore := openWireTestStore(t, "file:artifact-strict-source-test?mode=memory&cache=shared")
	targetStore := openWireTestStore(t, "file:artifact-strict-target-test?mode=memory&cache=shared")
	sourcePerson, sourceDevice, sourceHub := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID()
	targetPerson, targetDevice, targetHub := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID()
	insertWireProfile(t, ctx, sourceStore, sourcePerson, sourceDevice, sourceHub, now)
	insertWireProfile(t, ctx, targetStore, targetPerson, targetDevice, targetHub, now)

	sourceDir := t.TempDir()
	sourcePath := filepath.Join(sourceDir, "input.txt")
	if err := os.WriteFile(sourcePath, []byte("strict artifact"), 0o600); err != nil {
		t.Fatalf("write source artifact: %v", err)
	}
	sourceArtifacts, err := application.NewArtifactService(sourceStore, filestore.New(), sourceDir, sourcePerson, wireTestClock{now})
	if err != nil {
		t.Fatalf("NewArtifactService source: %v", err)
	}
	registered, err := sourceArtifacts.RegisterLocal(ctx, sourcePath, "input.txt", "text/plain", nil)
	if err != nil {
		t.Fatalf("register artifact: %v", err)
	}
	taskID := identity.NewTaskID()
	if err := sourceArtifacts.EnqueueForTask(ctx, targetHub, taskID, mustMarshal(wire.TaskStatePayload{Context: &contextbundle.Bundle{Items: []contextbundle.Item{{Kind: contextbundle.KindArtifact, ArtifactID: &registered.ID}}}})); err != nil {
		t.Fatalf("enqueue artifact: %v", err)
	}
	messages, err := sourceStore.Repositories().Wire.ListByAggregate(ctx, string(registered.ID))
	if err != nil {
		t.Fatalf("list artifact messages: %v", err)
	}
	targetArtifacts, err := application.NewArtifactService(targetStore, filestore.New(), t.TempDir(), targetPerson, wireTestClock{now})
	if err != nil {
		t.Fatalf("NewArtifactService target: %v", err)
	}
	offer := messages[0]
	offerEnvelope := wire.Envelope{Version: "1", ID: offer.ID, Type: offer.Type, FromHubID: sourceHub, ToHubID: targetHub, AggregateID: offer.AggregateID, Payload: offer.Payload}
	if ack, err := targetArtifacts.ApplyInbound(ctx, offerEnvelope); err != nil || ack.Status != wire.AckProcessed {
		t.Fatalf("apply offer: ack=%#v err=%v", ack, err)
	}
	var chunk wire.FileChunk
	if err := json.Unmarshal(messages[1].Payload, &chunk); err != nil {
		t.Fatalf("decode chunk: %v", err)
	}
	chunk.Offset++
	misalignedPayload := mustMarshal(chunk)
	misaligned := wire.Envelope{Version: "1", ID: "misaligned-chunk", Type: "file.chunk", FromHubID: sourceHub, ToHubID: targetHub, AggregateID: string(registered.ID), Payload: misalignedPayload}
	ack, err := targetArtifacts.ApplyInbound(ctx, misaligned)
	if err != nil || ack.Status != wire.AckRejected || ack.ErrorCode != "FILE_CHUNK_OUT_OF_RANGE" {
		t.Fatalf("misaligned chunk = %#v err=%v", ack, err)
	}
	otherTask := identity.NewTaskID()
	var offerPayload wire.FileOffer
	if err := json.Unmarshal(offer.Payload, &offerPayload); err != nil {
		t.Fatalf("decode offer: %v", err)
	}
	offerPayload.TaskID = otherTask
	mismatched := wire.Envelope{Version: "1", ID: "mismatched-offer", Type: "file.offer", FromHubID: sourceHub, ToHubID: targetHub, AggregateID: string(registered.ID), Payload: mustMarshal(offerPayload)}
	ack, err = targetArtifacts.ApplyInbound(ctx, mismatched)
	if err != nil || ack.Status != wire.AckRejected || ack.ErrorCode != "FILE_TASK_MISMATCH" {
		t.Fatalf("mismatched offer = %#v err=%v", ack, err)
	}
}

func mustMarshal(value any) []byte {
	encoded, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return encoded
}

type retryingTransport struct {
	mu       sync.Mutex
	attempts int
	messages chan wire.Envelope
}

func newRetryingTransport() *retryingTransport {
	return &retryingTransport{messages: make(chan wire.Envelope, 8)}
}

func (t *retryingTransport) Send(ctx context.Context, hubID identity.HubID, envelope wire.Envelope) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}
	if envelope.Type != "task.create" {
		return nil
	}
	t.mu.Lock()
	t.attempts++
	attempt := t.attempts
	t.mu.Unlock()
	if attempt == 1 {
		return errors.New("simulated disconnected peer")
	}
	payload, err := json.Marshal(wire.Ack{MessageID: envelope.ID, Status: wire.AckProcessed, AggregateRevision: 2})
	if err != nil {
		return err
	}
	t.messages <- wire.Envelope{Version: "1", ID: "ack-1", Type: "ack", FromHubID: hubID, ToHubID: envelope.FromHubID, AggregateID: envelope.AggregateID, AggregateRevision: 2, SentAt: time.Now().UTC(), Payload: payload}
	return nil
}

func (t *retryingTransport) Messages() <-chan wire.Envelope { return t.messages }

func openWireTestStore(t *testing.T, _ string) *sqlite.Store {
	t.Helper()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "relaya.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(context.Background()); err != nil {
		t.Fatalf("migrate sqlite: %v", err)
	}
	return store
}

func insertWireProfile(t *testing.T, ctx context.Context, store *sqlite.Store, personID identity.PersonID, deviceID identity.DeviceID, hubID identity.HubID, now time.Time) {
	t.Helper()
	if err := store.UpsertPerson(ctx, profile.Person{ID: personID, DisplayName: string(personID), CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatalf("upsert person: %v", err)
	}
	if err := store.UpsertDevice(ctx, profile.Device{ID: deviceID, PersonID: personID, Name: "desktop", Hostname: "localhost", OS: "darwin", Arch: "arm64", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatalf("upsert device: %v", err)
	}
	if err := store.UpsertHub(ctx, profile.Hub{ID: hubID, DeviceID: deviceID, Name: "RelayA", Address: "127.0.0.1", Port: 39192, AppVersion: "test", ProtocolVersion: "1", Status: "online", UpdatedAt: now}); err != nil {
		t.Fatalf("upsert hub: %v", err)
	}
}

func moveWireTaskToPendingAcceptance(ctx context.Context, store *sqlite.Store, taskID identity.TaskID, now time.Time) error {
	return store.WithinTx(ctx, func(repos application.Repositories) error {
		value, err := repos.Tasks.Get(ctx, taskID)
		if err != nil {
			return err
		}
		if err := value.Transition(task.StatusPendingAcceptance, now); err != nil {
			return err
		}
		return repos.Tasks.Update(ctx, value)
	})
}
