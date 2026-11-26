package application_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/relaya/relaya/src/backend/application"
	"github.com/relaya/relaya/src/backend/domain/agent"
	"github.com/relaya/relaya/src/backend/domain/contextbundle"
	"github.com/relaya/relaya/src/backend/domain/identity"
	"github.com/relaya/relaya/src/backend/domain/profile"
	"github.com/relaya/relaya/src/backend/domain/task"
	"github.com/relaya/relaya/src/backend/infrastructure/outbound/filestore"
	"github.com/relaya/relaya/src/backend/infrastructure/outbound/sqlite"
	"github.com/relaya/relaya/src/backend/pkg/hubprotocol"
	"github.com/relaya/relaya/src/backend/pkg/localapi"
	"github.com/relaya/relaya/src/backend/platform/eventbus"
)

func TestTaskServiceStartPublishesStartingEvent(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, time.September, 1, 9, 0, 0, 0, time.UTC)
	store := openWireTestStore(t, "")

	originPerson, originDevice, originHub := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID()
	targetPerson, targetDevice, targetHub := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID()
	insertWireProfile(t, ctx, store, originPerson, originDevice, originHub, now)
	insertWireProfile(t, ctx, store, targetPerson, targetDevice, targetHub, now)

	agentID := identity.NewAgentID()
	if err := store.UpsertAgent(ctx, agent.Endpoint{
		ID: agentID, DeviceID: targetDevice, Provider: agent.ProviderCodex, DisplayName: "Codex",
		Command: "codex", Version: "1.0", Status: "online", Shared: true,
		Capabilities: agent.Capabilities{Start: true}, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("upsert agent: %v", err)
	}

	bus := eventbus.New()
	events, unsubscribe := bus.Subscribe(8)
	defer unsubscribe()

	service, err := application.NewTaskService(
		store, store, wireTestClock{now}, bus,
		application.ExecutionCancellerFunc(func(context.Context, agent.Session) error { return nil }),
		filestore.New(),
	)
	if err != nil {
		t.Fatalf("NewTaskService: %v", err)
	}

	created, err := service.Create(ctx, application.CreateTaskCommand{
		OriginPersonID: originPerson,
		OriginDeviceID: originDevice,
		TargetPersonID: targetPerson,
		Title:          "Publish start event",
		Description:    "Ensure task.starting reaches event bus",
		Context:        contextbundle.NewBundle("ctx", nil, now),
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := moveWireTaskToPendingAcceptance(ctx, store, created.ID, now); err != nil {
		t.Fatalf("move pending acceptance: %v", err)
	}
	pending, err := service.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("Get pending: %v", err)
	}
	accepted, err := service.Accept(ctx, application.AcceptTaskCommand{
		TaskID:           created.ID,
		DeviceID:         targetDevice,
		ExpectedRevision: pending.Revision,
		ActorID:          string(targetPerson),
	})
	if err != nil {
		t.Fatalf("Accept: %v", err)
	}

	// Drain created & accepted events so we specifically observe Start's event.
	for range 2 {
		select {
		case <-events:
		case <-time.After(time.Second):
			t.Fatal("expected prior lifecycle events")
		}
	}

	started, err := service.Start(ctx, application.StartTaskCommand{
		TaskID:           created.ID,
		DeviceID:         targetDevice,
		AgentID:          agentID,
		LocalWorkingDir:  t.TempDir(),
		ExpectedRevision: accepted.Revision,
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	select {
	case record := <-events:
		if record.Type != "task.starting" || record.TaskID != started.ID || record.Revision != started.Revision {
			t.Fatalf("published event = %+v, want task.starting for task %s rev %d", record, started.ID, started.Revision)
		}
	case <-time.After(time.Second):
		t.Fatal("TaskService.Start did not publish task.starting event")
	}
}

type stubMultiClientReturnAdapter struct {
	profileRef string
	requests   []application.ReturnRequest
}

func (a *stubMultiClientReturnAdapter) Check(context.Context, string) (application.ReturnCapability, error) {
	return application.ReturnCapability{Available: true, ProfileRef: a.profileRef}, nil
}

func (a *stubMultiClientReturnAdapter) Enqueue(_ context.Context, req application.ReturnRequest) (application.ReturnReceipt, error) {
	a.requests = append(a.requests, req)
	return application.ReturnReceipt{State: "queued", SubmissionID: "sub-" + req.TaskID}, nil
}

func (a *stubMultiClientReturnAdapter) Lookup(context.Context, application.ReturnRequest) (application.ReturnReceipt, error) {
	return application.ReturnReceipt{State: "delivery_unknown"}, nil
}

func TestReturnDeliverySupportsNonCodexClientKind(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, time.September, 1, 10, 0, 0, 0, time.UTC)
	root := t.TempDir()
	store, err := sqlite.Open(filepath.Join(root, "relaya.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	fileDir := filepath.Join(root, "files")
	if err := store.EnsureLocalNode(ctx, sqlite.BootstrapConfig{
		DisplayName: "Origin", ProtocolVersion: hubprotocol.Version, DataDirectory: root, FileDirectory: fileDir,
	}, now); err != nil {
		t.Fatalf("EnsureLocalNode: %v", err)
	}
	targetPerson, targetDevice, targetHub := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID()
	if err := store.UpsertPerson(ctx, profile.Person{ID: targetPerson, DisplayName: "Target", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatalf("UpsertPerson: %v", err)
	}
	if err := store.UpsertDevice(ctx, profile.Device{ID: targetDevice, PersonID: targetPerson, Name: "Target Mac", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatalf("UpsertDevice: %v", err)
	}
	if err := store.UpsertHub(ctx, profile.Hub{ID: targetHub, DeviceID: targetDevice, ProtocolVersion: hubprotocol.Version, Status: "online", NetworkStatus: "connected", UpdatedAt: now}); err != nil {
		t.Fatalf("UpsertHub: %v", err)
	}
	if err := store.UpsertAgent(ctx, agent.Endpoint{
		ID: identity.NewAgentID(), DeviceID: targetDevice, Provider: agent.ProviderClaudeCode,
		Status: "online", Shared: true, Capabilities: agent.Capabilities{Start: true}, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("UpsertAgent: %v", err)
	}

	files := filestore.New()
	personID, _, _, err := store.GetLocalProfile(ctx)
	if err != nil {
		t.Fatalf("GetLocalProfile: %v", err)
	}
	tasks, err := application.NewTaskService(
		store, store, wireTestClock{now}, nil,
		application.ExecutionCancellerFunc(func(context.Context, agent.Session) error { return nil }),
		files,
	)
	if err != nil {
		t.Fatalf("NewTaskService: %v", err)
	}
	artifacts, err := application.NewArtifactService(store, files, fileDir, personID, wireTestClock{now})
	if err != nil {
		t.Fatalf("NewArtifactService: %v", err)
	}
	mcpService, err := application.NewMCPService(store, tasks, artifacts, files, store.Repositories().Returns, wireTestClock{now})
	if err != nil {
		t.Fatalf("NewMCPService: %v", err)
	}

	codexAdapter := &stubMultiClientReturnAdapter{profileRef: "codex-host"}
	claudeAdapter := &stubMultiClientReturnAdapter{profileRef: "claude-host"}
	mcpService.SetReturnAdapter(codexAdapter)
	mcpService.RegisterReturnAdapter("claude", claudeAdapter)

	claudeCtx := localapi.WithCaller(ctx, localapi.Caller{ClientKind: "claude", ThreadID: "claude-thread-1", CallID: "call-1"})
	created, err := mcpService.Delegate(claudeCtx, application.MCPDelegateInput{
		TargetPersonID: string(targetPerson),
		Title:          "Claude client task",
		Description:    "Return via claude adapter",
	})
	if err != nil {
		t.Fatalf("Delegate: %v", err)
	}
	if created.ReturnDelivery == nil || created.ReturnDelivery.ClientKind != "claude" || created.ReturnDelivery.Mode != "automatic" {
		t.Fatalf("ReturnDelivery = %+v, want claude automatic", created.ReturnDelivery)
	}

	if err := tasks.Cancel(ctx, application.CancelTaskCommand{TaskID: identity.TaskID(created.TaskID), ActorID: string(personID)}); err != nil {
		t.Fatalf("Cancel: %v", err)
	}

	dispatcher, err := application.NewReturnDeliveryService(store, codexAdapter, wireTestClock{now}, nil)
	if err != nil {
		t.Fatalf("NewReturnDeliveryService: %v", err)
	}
	dispatcher.RegisterAdapter("claude", claudeAdapter)
	if err := dispatcher.Dispatch(ctx); err != nil {
		t.Fatalf("Dispatch: %v", err)
	}
	if len(codexAdapter.requests) != 0 || len(claudeAdapter.requests) != 1 {
		t.Fatalf("codex requests=%d claude requests=%d, want 0 and 1", len(codexAdapter.requests), len(claudeAdapter.requests))
	}

	claudeDetail, err := mcpService.Task(claudeCtx, application.MCPTaskInput{TaskID: created.TaskID})
	if err != nil {
		t.Fatalf("Task as claude: %v", err)
	}
	if claudeDetail.ReturnDelivery == nil || !claudeDetail.ReturnDelivery.CanAcknowledge {
		t.Fatalf("claude caller CanAcknowledge = %+v, want true", claudeDetail.ReturnDelivery)
	}

	codexCtx := localapi.WithCaller(ctx, localapi.Caller{ClientKind: "codex", ThreadID: "claude-thread-1"})
	codexDetail, err := mcpService.Task(codexCtx, application.MCPTaskInput{TaskID: created.TaskID})
	if err != nil {
		t.Fatalf("Task as codex: %v", err)
	}
	if codexDetail.ReturnDelivery == nil || codexDetail.ReturnDelivery.CanAcknowledge {
		t.Fatalf("mismatched client kind CanAcknowledge = %+v, want false", codexDetail.ReturnDelivery)
	}
	if _, err := mcpService.ResultAck(codexCtx, application.MCPResultAckInput{
		TaskID:           created.TaskID,
		TerminalRevision: claudeDetail.ReturnDelivery.Revision,
		NotificationID:   claudeDetail.ReturnDelivery.ID,
	}); !errors.Is(err, application.ErrForbidden) {
		t.Fatalf("mismatched client kind ResultAck err = %v, want ErrForbidden", err)
	}

	ack, err := mcpService.ResultAck(claudeCtx, application.MCPResultAckInput{
		TaskID:           created.TaskID,
		TerminalRevision: claudeDetail.ReturnDelivery.Revision,
		NotificationID:   claudeDetail.ReturnDelivery.ID,
	})
	if err != nil || ack.State != "retrieved" {
		t.Fatalf("claude ResultAck = %+v, err=%v", ack, err)
	}
	status, err := store.Repositories().Returns.Status(ctx, identity.TaskID(created.TaskID))
	if err != nil || status == nil || status.State != "retrieved" {
		t.Fatalf("persisted status = %+v, err=%v", status, err)
	}
	if current, err := tasks.Get(ctx, identity.TaskID(created.TaskID)); err != nil || current.Status != task.StatusCancelled {
		t.Fatalf("task = %+v, err=%v", current, err)
	}
}
