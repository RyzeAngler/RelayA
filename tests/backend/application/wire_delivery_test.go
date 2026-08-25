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
	"github.com/relaya/relaya/src/backend/domain/artifact"
	"github.com/relaya/relaya/src/backend/domain/contextbundle"
	"github.com/relaya/relaya/src/backend/domain/event"
	"github.com/relaya/relaya/src/backend/domain/identity"
	"github.com/relaya/relaya/src/backend/domain/profile"
	"github.com/relaya/relaya/src/backend/domain/task"
	"github.com/relaya/relaya/src/backend/domain/wire"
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

	taskValue := task.New(identity.NewTaskID(), string(identity.NewTraceID()), originPerson, originDevice, localPerson, localDevice, nil, nil, "Review", "Review the change", "A report", task.ExecutionSpec{}, identity.NewBundleID(), now)
	bundle := contextbundle.NewBundle("context", []contextbundle.Item{{ID: "item-1", Ordinal: 1, Kind: contextbundle.KindFact, Title: "fact", Text: "value"}}, now)
	taskValue.ContextBundleID = bundle.ID
	payload, err := json.Marshal(wire.TaskStatePayload{Task: taskValue, Context: &bundle})
	if err != nil {
		t.Fatalf("marshal task.create: %v", err)
	}
	envelope := wire.Envelope{Version: "1", ID: "wire-create-1", Type: "task.create", FromHubID: originHub, ToHubID: localHub, AggregateID: string(taskValue.ID), AggregateRevision: taskValue.Revision, SentAt: now, Payload: payload}

	service := application.NewTaskService(store, store, wireTestClock{now}, eventbus.New())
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

	attempt := task.NewAttempt(taskValue.ID, 1, task.AssignmentHuman, nil, now)
	remote := *taskValue
	remote.Assign(task.AssignmentHuman, nil, attempt.ID)
	if err := remote.Transition(task.StatusPendingAcceptance, now); err != nil {
		t.Fatalf("rebuild remote pending state: %v", err)
	}
	if err := remote.Transition(task.StatusAccepted, now); err != nil {
		t.Fatalf("advance remote accepted state: %v", err)
	}
	stateEvent := event.New(remote.ID, remote.TraceID, remote.Revision, "task.accepted", "person", string(localPerson), nil, now)
	statePayload, err := json.Marshal(wire.TaskStatePayload{Task: &remote, Attempt: attempt, Event: stateEvent})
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
	if persisted.Status != task.StatusAccepted || persisted.CurrentAttemptID == nil || *persisted.CurrentAttemptID != attempt.ID {
		t.Fatalf("accepted task = %#v", persisted)
	}
	if _, err := store.Repositories().Attempts.Get(ctx, attempt.ID); err != nil {
		t.Fatalf("get replicated attempt: %v", err)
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

	created := task.New(identity.NewTaskID(), string(identity.NewTraceID()), localPerson, localDevice, originPerson, originDevice, nil, nil, "Delegate", "Do work", "done", task.ExecutionSpec{}, identity.NewBundleID(), now)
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
	service := application.NewTaskService(store, store, wireTestClock{now}, eventbus.New())
	delivery := application.NewWireDeliveryService(store, service, transport, localHub, localPerson, localDevice, application.SystemClock{}, nil)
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
	sourceArtifacts := application.NewArtifactService(sourceStore, sourceDir, sourcePerson, wireTestClock{now})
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
	targetArtifacts := application.NewArtifactService(targetStore, targetDir, targetPerson, wireTestClock{now})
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

func openWireTestStore(t *testing.T, path string) *sqlite.Store {
	t.Helper()
	store, err := sqlite.Open(path)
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
