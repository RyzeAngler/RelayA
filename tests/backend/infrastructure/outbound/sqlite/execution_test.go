package sqlite_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/relaya/relaya/src/backend/application"
	"github.com/relaya/relaya/src/backend/domain/agent"
	"github.com/relaya/relaya/src/backend/domain/contextbundle"
	"github.com/relaya/relaya/src/backend/domain/identity"
	"github.com/relaya/relaya/src/backend/infrastructure/outbound/filestore"
	"github.com/relaya/relaya/src/backend/infrastructure/outbound/sqlite"
	"github.com/relaya/relaya/src/backend/platform/eventbus"
)

func TestExecutionLeasePreventsDuplicateAttemptAndAllowsExpiredRecovery(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open("file:relaya-execution-lease-test?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	now := time.Date(2026, time.August, 30, 12, 0, 0, 0, time.UTC)
	originPerson, originDevice, originHub := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID()
	targetPerson, targetDevice, targetHub := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID()
	insertProfile(t, ctx, store, originPerson, originDevice, originHub, now)
	insertProfile(t, ctx, store, targetPerson, targetDevice, targetHub, now)
	agentID := identity.NewAgentID()
	if err := store.UpsertAgent(ctx, agent.Endpoint{ID: agentID, DeviceID: targetDevice, Provider: agent.ProviderCodex, DisplayName: "Codex", Command: "codex", Version: "test", Status: "online", Shared: true, Capabilities: agent.Capabilities{Start: true}, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatalf("UpsertAgent: %v", err)
	}
	service, err := application.NewTaskService(store, store, fixedClock{value: now}, eventbus.New(), application.ExecutionCancellerFunc(func(context.Context, agent.Session) error { return nil }), filestore.New())
	if err != nil {
		t.Fatalf("NewTaskService: %v", err)
	}
	created, err := service.Create(ctx, application.CreateTaskCommand{OriginPersonID: originPerson, OriginDeviceID: originDevice, TargetPersonID: targetPerson, Title: "Lease task", Description: "Run once", ExpectedOutput: "done", Context: contextbundle.NewBundle("context", nil, now)})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := moveToPendingAcceptance(ctx, store, created.ID, now); err != nil {
		t.Fatalf("move pending: %v", err)
	}
	accepted, err := service.Accept(ctx, application.AcceptTaskCommand{TaskID: created.ID, DeviceID: targetDevice, ExpectedRevision: 2, ActorID: string(targetPerson)})
	if err != nil {
		t.Fatalf("Accept: task=%#v err=%v", accepted, err)
	}
	started, err := service.Start(ctx, application.StartTaskCommand{TaskID: created.ID, DeviceID: targetDevice, AgentID: agentID, LocalWorkingDir: t.TempDir(), ExpectedRevision: accepted.Revision})
	if err != nil || started.CurrentAttemptID == nil {
		t.Fatalf("Start: task=%#v err=%v", started, err)
	}
	request := application.DispatchRequest{TaskID: created.ID, AttemptID: *started.CurrentAttemptID, AgentID: agentID}
	claimed, err := store.ClaimExecution(ctx, request, "owner-a", now, 15*time.Second)
	if err != nil || !claimed {
		t.Fatalf("first ClaimExecution: claimed=%v err=%v", claimed, err)
	}
	claimed, err = store.ClaimExecution(ctx, request, "owner-b", now.Add(time.Second), 15*time.Second)
	if err != nil {
		t.Fatalf("second ClaimExecution: %v", err)
	}
	if claimed {
		t.Fatal("second executor claimed an active attempt")
	}
	if err := store.RenewExecution(ctx, request.AttemptID, "owner-a", now.Add(5*time.Second)); err != nil {
		t.Fatalf("RenewExecution: %v", err)
	}
	claimed, err = store.ClaimExecution(ctx, request, "owner-b", now.Add(21*time.Second), 15*time.Second)
	if err != nil || !claimed {
		t.Fatalf("expired ClaimExecution: claimed=%v err=%v", claimed, err)
	}
	if err := store.ReleaseExecution(ctx, request.AttemptID, "owner-a"); !errors.Is(err, application.ErrExecutionLeaseLost) {
		t.Fatalf("old owner ReleaseExecution = %v, want ErrExecutionLeaseLost", err)
	}
	if err := store.ReleaseExecution(ctx, request.AttemptID, "owner-b"); err != nil {
		t.Fatalf("new owner ReleaseExecution: %v", err)
	}
}
