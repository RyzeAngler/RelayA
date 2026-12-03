package application_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/application"
	"github.com/suxuan/suxuan/src/backend/domain/agent"
	"github.com/suxuan/suxuan/src/backend/domain/contextbundle"
	"github.com/suxuan/suxuan/src/backend/domain/event"
	"github.com/suxuan/suxuan/src/backend/domain/identity"
	"github.com/suxuan/suxuan/src/backend/domain/result"
	"github.com/suxuan/suxuan/src/backend/domain/task"
	"github.com/suxuan/suxuan/src/backend/domain/wire"
	"github.com/suxuan/suxuan/src/backend/infrastructure/outbound/filestore"
	"github.com/suxuan/suxuan/src/backend/infrastructure/outbound/sqlite"
	"github.com/suxuan/suxuan/src/backend/platform/eventbus"
)

func TestInboundSnapshotRebuildsMissingTask(t *testing.T) {
	ctx := context.Background()
	store := openWireTestStore(t, "file:wire-snapshot-missing-test?mode=memory&cache=shared")
	now := time.Date(2026, time.August, 30, 13, 0, 0, 0, time.UTC)
	localPerson, localDevice, localHub := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID()
	originPerson, originDevice, originHub := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID()
	insertWireProfile(t, ctx, store, localPerson, localDevice, localHub, now)
	insertWireProfile(t, ctx, store, originPerson, originDevice, originHub, now)

	value := task.New(task.NewParams{ID: identity.NewTaskID(), TraceID: identity.NewTraceID(), OriginPersonID: originPerson, OriginDeviceID: originDevice, TargetPersonID: localPerson, TargetDeviceID: localDevice, Title: "Recover", Description: "Recover task", ExpectedOutput: "state", ContextID: identity.NewBundleID(), Now: now})
	bundle := contextbundle.NewBundle("snapshot context", nil, now)
	value.ContextBundleID = bundle.ID
	if err := value.Transition(task.StatusPendingAcceptance, now); err != nil {
		t.Fatalf("transition pending acceptance: %v", err)
	}
	attempt := task.NewAttempt(value.ID, 1, task.AssignmentHuman, nil, now)
	if err := value.Assign(task.AssignmentHuman, nil, attempt.ID, now); err != nil {
		t.Fatalf("assign attempt: %v", err)
	}
	if err := value.Transition(task.StatusAccepted, now); err != nil {
		t.Fatalf("transition accepted: %v", err)
	}
	if err := value.Transition(task.StatusStarting, now); err != nil {
		t.Fatalf("transition starting: %v", err)
	}
	attempt.Status = string(task.StatusStarting)
	record := event.New(value.ID, value.TraceID, value.Revision, "task.starting", "person", string(localPerson), nil, now)
	envelope := snapshotEnvelope(t, value, bundle, attempt, nil, record, originHub, localHub, "missing-snapshot")

	service := newSnapshotTaskService(t, store, now)
	ack, err := service.ApplyInboundTask(ctx, envelope, localPerson, localDevice)
	if err != nil {
		t.Fatalf("apply missing task snapshot: %v", err)
	}
	if ack.Status != wire.AckProcessed || ack.AggregateRevision != value.Revision {
		t.Fatalf("snapshot ack = %#v", ack)
	}
	restored, err := store.Repositories().Tasks.Get(ctx, value.ID)
	if err != nil {
		t.Fatalf("get restored task: %v", err)
	}
	if restored.Status != task.StatusStarting || restored.Revision != value.Revision || restored.CurrentAttemptID == nil || *restored.CurrentAttemptID != attempt.ID {
		t.Fatalf("restored task = %#v", restored)
	}
	restoredAttempt, err := store.Repositories().Attempts.Get(ctx, attempt.ID)
	if err != nil {
		t.Fatalf("get restored attempt: %v", err)
	}
	if restoredAttempt.LocalWorkingDir != "" || restoredAttempt.Status != string(task.StatusStarting) {
		t.Fatalf("restored attempt contains unsafe local state: %#v", restoredAttempt)
	}
	duplicate, err := service.ApplyInboundTask(ctx, envelope, localPerson, localDevice)
	if err != nil || duplicate.Status != wire.AckProcessed || duplicate.AggregateRevision != value.Revision {
		t.Fatalf("duplicate snapshot ack=%#v err=%v", duplicate, err)
	}
}

func TestInboundSnapshotAdvancesLowerRevision(t *testing.T) {
	ctx := context.Background()
	store := openWireTestStore(t, "file:wire-snapshot-advance-test?mode=memory&cache=shared")
	now := time.Date(2026, time.August, 30, 13, 15, 0, 0, time.UTC)
	localPerson, localDevice, localHub := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID()
	originPerson, originDevice, originHub := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID()
	insertWireProfile(t, ctx, store, localPerson, localDevice, localHub, now)
	insertWireProfile(t, ctx, store, originPerson, originDevice, originHub, now)

	value := task.New(task.NewParams{ID: identity.NewTaskID(), TraceID: identity.NewTraceID(), OriginPersonID: originPerson, OriginDeviceID: originDevice, TargetPersonID: localPerson, TargetDeviceID: localDevice, Title: "Advance", Description: "Advance task", ExpectedOutput: "state", ContextID: identity.NewBundleID(), Now: now})
	bundle := contextbundle.NewBundle("snapshot context", nil, now)
	value.ContextBundleID = bundle.ID
	createPayload, err := json.Marshal(wire.TaskStatePayload{Task: value, Context: &bundle})
	if err != nil {
		t.Fatalf("marshal create: %v", err)
	}
	create := wire.Envelope{Version: "1", ID: "advance-create", Type: "task.create", FromHubID: originHub, ToHubID: localHub, AggregateID: string(value.ID), AggregateRevision: value.Revision, SentAt: now, Payload: createPayload}
	service := newSnapshotTaskService(t, store, now)
	ack, err := service.ApplyInboundTask(ctx, create, localPerson, localDevice)
	if err != nil || ack.Status != wire.AckProcessed || ack.AggregateRevision != 2 {
		t.Fatalf("apply create ack=%#v err=%v", ack, err)
	}

	remote := *value
	if err := remote.Transition(task.StatusPendingAcceptance, now); err != nil {
		t.Fatalf("remote pending transition: %v", err)
	}
	attempt := task.NewAttempt(remote.ID, 1, task.AssignmentHuman, nil, now)
	if err := remote.Assign(task.AssignmentHuman, nil, attempt.ID, now); err != nil {
		t.Fatalf("remote assign: %v", err)
	}
	if err := remote.Transition(task.StatusAccepted, now); err != nil {
		t.Fatalf("remote accepted transition: %v", err)
	}
	if err := remote.Transition(task.StatusStarting, now); err != nil {
		t.Fatalf("remote starting transition: %v", err)
	}
	if err := remote.Transition(task.StatusRunning, now); err != nil {
		t.Fatalf("remote running transition: %v", err)
	}
	attempt.Status = string(task.StatusRunning)
	attempt.StartedAt = &now
	record := event.New(remote.ID, remote.TraceID, remote.Revision, "task.running", "agent", "remote-agent", nil, now)
	envelope := snapshotEnvelope(t, &remote, bundle, attempt, nil, record, originHub, localHub, "advance-snapshot")
	ack, err = service.ApplyInboundTask(ctx, envelope, localPerson, localDevice)
	if err != nil {
		t.Fatalf("apply advancing snapshot: %v", err)
	}
	if ack.Status != wire.AckProcessed || ack.AggregateRevision != 6 {
		t.Fatalf("advancing snapshot ack = %#v", ack)
	}
	restored, err := store.Repositories().Tasks.Get(ctx, remote.ID)
	if err != nil {
		t.Fatalf("get advanced task: %v", err)
	}
	if restored.Status != task.StatusRunning || restored.Revision != 6 {
		t.Fatalf("advanced task = %#v", restored)
	}
}

func TestRevisionGapSupersedesQueueAndDeduplicatesSnapshot(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	store := openWireTestStore(t, "file:wire-snapshot-gap-test?mode=memory&cache=shared")
	now := time.Date(2026, time.August, 30, 13, 30, 0, 0, time.UTC)
	localPerson, localDevice, localHub := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID()
	peerPerson, peerDevice, peerHub := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID()
	insertWireProfile(t, ctx, store, localPerson, localDevice, localHub, now)
	insertWireProfile(t, ctx, store, peerPerson, peerDevice, peerHub, now)

	value := task.New(task.NewParams{ID: identity.NewTaskID(), TraceID: identity.NewTraceID(), OriginPersonID: localPerson, OriginDeviceID: localDevice, TargetPersonID: peerPerson, TargetDeviceID: peerDevice, Title: "Gap", Description: "Recover gap", ExpectedOutput: "state", ContextID: identity.NewBundleID(), Now: now})
	bundle := contextbundle.NewBundle("authoritative context", nil, now)
	value.ContextBundleID = bundle.ID
	if err := value.Transition(task.StatusPendingAcceptance, now); err != nil {
		t.Fatalf("transition task: %v", err)
	}
	record := event.New(value.ID, value.TraceID, value.Revision, "task.delivered", "hub", string(peerHub), nil, now)
	oldCreate := wire.NewOutbound(peerHub, "task.create", string(value.ID), 1, []byte(`{"stale":"create"}`), now)
	oldState := wire.NewOutbound(peerHub, "task.accept", string(value.ID), value.Revision, []byte(`{"stale":"accept"}`), now.Add(time.Millisecond))
	retryAt := now.Add(time.Hour)
	oldCreate.NextRetryAt = &retryAt
	oldState.NextRetryAt = &retryAt
	if err := store.WithinTx(ctx, func(repos application.Repositories) error {
		if err := repos.Contexts.Insert(ctx, bundle); err != nil {
			return err
		}
		if err := repos.Tasks.Insert(ctx, value); err != nil {
			return err
		}
		if err := repos.Events.Insert(ctx, record); err != nil {
			return err
		}
		if err := repos.Wire.Insert(ctx, oldCreate); err != nil {
			return err
		}
		return repos.Wire.Insert(ctx, oldState)
	}); err != nil {
		t.Fatalf("insert gap fixture: %v", err)
	}

	transport := newGapTransport()
	service := newSnapshotTaskService(t, store, now)
	artifacts, err := application.NewArtifactService(store, filestore.New(), t.TempDir(), localPerson, wireTestClock{now})
	if err != nil {
		t.Fatalf("NewArtifactService: %v", err)
	}
	delivery, err := application.NewWireDeliveryService(store, service, transport, artifacts, localHub, localPerson, localDevice, wireTestClock{now}, nil)
	if err != nil {
		t.Fatalf("new wire delivery service: %v", err)
	}
	runDone := make(chan error, 1)
	go func() { runDone <- delivery.Run(ctx) }()
	ackPayload, err := json.Marshal(wire.Ack{MessageID: oldState.ID, Status: wire.AckRevisionGap, AggregateRevision: 0, ErrorCode: "REVISION_GAP"})
	if err != nil {
		t.Fatalf("marshal gap ack: %v", err)
	}
	gapEnvelope := wire.Envelope{Version: "1", ID: "gap-ack-1", Type: "ack", FromHubID: peerHub, ToHubID: localHub, AggregateID: string(value.ID), AggregateRevision: 0, SentAt: now, Payload: ackPayload}
	transport.incoming <- gapEnvelope
	transport.incoming <- gapEnvelope

	var messages []wire.Message
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		messages, err = store.Repositories().Wire.ListByAggregate(ctx, string(value.ID))
		if err == nil && hasPendingSnapshot(messages) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	if runErr := <-runDone; !errors.Is(runErr, context.Canceled) {
		t.Fatalf("wire delivery run error = %v", runErr)
	}
	if err != nil {
		t.Fatalf("list recovered wire messages: %v", err)
	}
	snapshotCount := 0
	for _, message := range messages {
		if message.Type == "task.snapshot" && message.Status != wire.StatusSuperseded {
			snapshotCount++
		}
		if (message.ID == oldCreate.ID || message.ID == oldState.ID) && message.Status != wire.StatusSuperseded {
			t.Fatalf("old message was not superseded: %#v", message)
		}
	}
	if snapshotCount != 1 {
		t.Fatalf("effective snapshot count = %d, messages = %#v", snapshotCount, messages)
	}
	due, err := store.Repositories().Wire.ListDue(context.Background(), now, 10)
	if err != nil {
		t.Fatalf("list due snapshot: %v", err)
	}
	if len(due) != 1 || due[0].Type != "task.snapshot" {
		t.Fatalf("due stream head = %#v", due)
	}
}

func TestRevisionGapSnapshotReadsAuthoritativeSessionAndResult(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	store := openWireTestStore(t, "file:wire-snapshot-authority-test?mode=memory&cache=shared")
	now := time.Date(2026, time.August, 30, 14, 0, 0, 0, time.UTC)
	localPerson, localDevice, localHub := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID()
	peerPerson, peerDevice, peerHub := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID()
	insertWireProfile(t, ctx, store, localPerson, localDevice, localHub, now)
	insertWireProfile(t, ctx, store, peerPerson, peerDevice, peerHub, now)
	agentID := identity.NewAgentID()
	if err := store.UpsertAgent(ctx, agent.Endpoint{ID: agentID, DeviceID: localDevice, Provider: agent.ProviderCodex, DisplayName: "Codex", Command: "codex", Version: "test", Status: "online", Shared: true, Capabilities: agent.Capabilities{Start: true}, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatalf("upsert Agent: %v", err)
	}

	value := task.New(task.NewParams{ID: identity.NewTaskID(), TraceID: identity.NewTraceID(), OriginPersonID: localPerson, OriginDeviceID: localDevice, TargetPersonID: peerPerson, TargetDeviceID: peerDevice, Title: "Authoritative", Description: "Read current state", ExpectedOutput: "result", ContextID: identity.NewBundleID(), Now: now})
	bundle := contextbundle.NewBundle("current context", nil, now)
	value.ContextBundleID = bundle.ID
	if err := value.Transition(task.StatusPendingAcceptance, now); err != nil {
		t.Fatalf("transition pending: %v", err)
	}
	attempt := task.NewAttempt(value.ID, 1, task.AssignmentAgent, &agentID, now)
	if err := value.Assign(task.AssignmentAgent, &agentID, attempt.ID, now); err != nil {
		t.Fatalf("assign Agent: %v", err)
	}
	if err := value.Transition(task.StatusAccepted, now); err != nil {
		t.Fatalf("transition accepted: %v", err)
	}
	if err := value.Transition(task.StatusStarting, now); err != nil {
		t.Fatalf("transition starting: %v", err)
	}
	if err := value.Transition(task.StatusRunning, now); err != nil {
		t.Fatalf("transition running: %v", err)
	}
	if err := value.Transition(task.StatusCompleted, now); err != nil {
		t.Fatalf("transition completed: %v", err)
	}
	session := &agent.Session{ID: identity.NewSessionID(), AgentID: agentID, ProviderSessionID: "codex-thread", PID: 321, CWD: "/private/tmp/project", Status: string(task.StatusCompleted), StartedAt: now, LastEventAt: now, EndedAt: &now}
	attempt.SessionID = &session.ID
	attempt.Status = string(task.StatusCompleted)
	attempt.StartedAt = &now
	attempt.EndedAt = &now
	resultValue := result.Bundle{ID: identity.NewBundleID(), AttemptID: attempt.ID, Summary: "authoritative result", Items: []result.Item{}, CreatedAt: now}
	value.ResultBundleID = &resultValue.ID
	record := event.New(value.ID, value.TraceID, value.Revision, "task.completed", "agent", string(agentID), nil, now)
	old := wire.NewOutbound(peerHub, "task.result", string(value.ID), value.Revision, []byte(`{"stale":"result"}`), now)
	retryAt := now.Add(time.Hour)
	old.NextRetryAt = &retryAt
	if err := store.WithinTx(ctx, func(repos application.Repositories) error {
		if err := repos.Contexts.Insert(ctx, bundle); err != nil {
			return err
		}
		if err := repos.Tasks.Insert(ctx, value); err != nil {
			return err
		}
		if err := repos.Sessions.Insert(ctx, session); err != nil {
			return err
		}
		if err := repos.Attempts.Insert(ctx, attempt); err != nil {
			return err
		}
		if err := repos.Results.Insert(ctx, resultValue); err != nil {
			return err
		}
		if err := repos.Events.Insert(ctx, record); err != nil {
			return err
		}
		return repos.Wire.Insert(ctx, old)
	}); err != nil {
		t.Fatalf("insert authority fixture: %v", err)
	}

	transport := newGapTransport()
	service := newSnapshotTaskService(t, store, now)
	artifacts, err := application.NewArtifactService(store, filestore.New(), t.TempDir(), localPerson, wireTestClock{now})
	if err != nil {
		t.Fatalf("NewArtifactService: %v", err)
	}
	delivery, err := application.NewWireDeliveryService(store, service, transport, artifacts, localHub, localPerson, localDevice, wireTestClock{now}, nil)
	if err != nil {
		t.Fatalf("new wire delivery service: %v", err)
	}
	runDone := make(chan error, 1)
	go func() { runDone <- delivery.Run(ctx) }()
	ackPayload, err := json.Marshal(wire.Ack{MessageID: old.ID, Status: wire.AckRevisionGap, AggregateRevision: 0})
	if err != nil {
		t.Fatalf("marshal gap ack: %v", err)
	}
	transport.incoming <- wire.Envelope{Version: "1", ID: "authority-gap-ack", Type: "ack", FromHubID: peerHub, ToHubID: localHub, AggregateID: string(value.ID), SentAt: now, Payload: ackPayload}

	var messages []wire.Message
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		messages, err = store.Repositories().Wire.ListByAggregate(ctx, string(value.ID))
		if err == nil && hasEffectiveSnapshot(messages) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	if runErr := <-runDone; !errors.Is(runErr, context.Canceled) {
		t.Fatalf("wire delivery run error = %v", runErr)
	}
	if err != nil {
		t.Fatalf("list authority messages: %v", err)
	}
	var snapshot wire.Message
	for _, message := range messages {
		if message.Type == "task.snapshot" && message.Status != wire.StatusSuperseded {
			snapshot = message
			break
		}
	}
	var payload wire.TaskStatePayload
	if err := json.Unmarshal(snapshot.Payload, &payload); err != nil {
		t.Fatalf("decode authority snapshot: %v", err)
	}
	if payload.Context == nil || payload.Attempt == nil || payload.Session == nil || payload.Result == nil || payload.Result.Summary != resultValue.Summary {
		t.Fatalf("authority snapshot omitted durable state: %#v", payload)
	}
	if payload.Attempt.LocalWorkingDir != "" || payload.Session.CWD != "" || payload.Session.PID != 0 {
		t.Fatalf("authority snapshot leaked local execution state: attempt=%#v session=%#v", payload.Attempt, payload.Session)
	}
}

func TestInboundSnapshotRollsBackOnSessionPersistenceFailure(t *testing.T) {
	ctx := context.Background()
	store := openWireTestStore(t, "file:wire-snapshot-rollback-test?mode=memory&cache=shared")
	now := time.Date(2026, time.August, 30, 13, 45, 0, 0, time.UTC)
	localPerson, localDevice, localHub := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID()
	originPerson, originDevice, originHub := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID()
	insertWireProfile(t, ctx, store, localPerson, localDevice, localHub, now)
	insertWireProfile(t, ctx, store, originPerson, originDevice, originHub, now)

	value := task.New(task.NewParams{ID: identity.NewTaskID(), TraceID: identity.NewTraceID(), OriginPersonID: originPerson, OriginDeviceID: originDevice, TargetPersonID: localPerson, TargetDeviceID: localDevice, Title: "Rollback", Description: "Rollback snapshot", ExpectedOutput: "state", ContextID: identity.NewBundleID(), Now: now})
	bundle := contextbundle.NewBundle("rollback context", nil, now)
	value.ContextBundleID = bundle.ID
	if err := value.Transition(task.StatusPendingAcceptance, now); err != nil {
		t.Fatalf("transition pending: %v", err)
	}
	unknownAgent := identity.NewAgentID()
	attempt := task.NewAttempt(value.ID, 1, task.AssignmentAgent, &unknownAgent, now)
	if err := value.Assign(task.AssignmentAgent, &unknownAgent, attempt.ID, now); err != nil {
		t.Fatalf("assign agent: %v", err)
	}
	if err := value.Transition(task.StatusAccepted, now); err != nil {
		t.Fatalf("transition accepted: %v", err)
	}
	if err := value.Transition(task.StatusStarting, now); err != nil {
		t.Fatalf("transition starting: %v", err)
	}
	attempt.Status = string(task.StatusStarting)
	session := &agent.Session{ID: identity.NewSessionID(), AgentID: unknownAgent, ProviderSessionID: "remote-session", Status: string(task.StatusStarting), StartedAt: now, LastEventAt: now}
	attempt.SessionID = &session.ID
	record := event.New(value.ID, value.TraceID, value.Revision, "task.starting", "agent", string(unknownAgent), nil, now)
	envelope := snapshotEnvelope(t, value, bundle, attempt, session, record, originHub, localHub, "rollback-snapshot")

	service := newSnapshotTaskService(t, store, now)
	ack, err := service.ApplyInboundTask(ctx, envelope, localPerson, localDevice)
	if err != nil {
		t.Fatalf("apply failed snapshot: %v", err)
	}
	if ack.Status != wire.AckRetryLater || ack.AggregateRevision != 0 {
		t.Fatalf("failed snapshot ack = %#v", ack)
	}
	if _, err := store.Repositories().Tasks.Get(ctx, value.ID); !errors.Is(err, application.ErrNotFound) {
		t.Fatalf("task after rollback err = %v", err)
	}
	if _, err := store.Repositories().Contexts.Get(ctx, bundle.ID); !errors.Is(err, application.ErrNotFound) {
		t.Fatalf("context after rollback err = %v", err)
	}
	if _, err := store.Repositories().Wire.Get(ctx, envelope.ID); !errors.Is(err, application.ErrNotFound) {
		t.Fatalf("wire row after rollback err = %v", err)
	}
}

func snapshotEnvelope(t *testing.T, value *task.Task, bundle contextbundle.Bundle, attempt *task.Attempt, session *agent.Session, record *event.Event, fromHub, toHub identity.HubID, messageID string) wire.Envelope {
	t.Helper()
	payload := wire.TaskStatePayload{Task: value, Context: &bundle, Attempt: attempt, Event: record}
	if session != nil {
		payload.Session = session
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal snapshot: %v", err)
	}
	return wire.Envelope{Version: "1", ID: messageID, Type: "task.snapshot", FromHubID: fromHub, ToHubID: toHub, AggregateID: string(value.ID), AggregateRevision: value.Revision, SentAt: value.UpdatedAt, Payload: encoded}
}

func newSnapshotTaskService(t *testing.T, store *sqlite.Store, now time.Time) *application.TaskService {
	t.Helper()
	service, err := application.NewTaskService(store, store, wireTestClock{now}, eventbus.New(), application.ExecutionCancellerFunc(func(context.Context, agent.Session) error { return nil }), filestore.New())
	if err != nil {
		t.Fatalf("new task service: %v", err)
	}
	return service
}

type gapTransport struct {
	incoming chan wire.Envelope
	mu       sync.Mutex
	sent     []wire.Envelope
}

func newGapTransport() *gapTransport {
	return &gapTransport{incoming: make(chan wire.Envelope, 4)}
}

func (t *gapTransport) Send(ctx context.Context, _ identity.HubID, envelope wire.Envelope) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}
	t.mu.Lock()
	t.sent = append(t.sent, envelope)
	t.mu.Unlock()
	return nil
}

func (t *gapTransport) Messages() <-chan wire.Envelope { return t.incoming }

func hasPendingSnapshot(messages []wire.Message) bool {
	for _, message := range messages {
		if message.Type == "task.snapshot" && message.Status == wire.StatusPending {
			return true
		}
	}
	return false
}

func hasEffectiveSnapshot(messages []wire.Message) bool {
	for _, message := range messages {
		if message.Type == "task.snapshot" && message.Status != wire.StatusSuperseded {
			return true
		}
	}
	return false
}
