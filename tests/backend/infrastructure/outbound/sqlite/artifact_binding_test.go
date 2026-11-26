package sqlite_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/relaya/relaya/src/backend/application"
	"github.com/relaya/relaya/src/backend/domain/agent"
	"github.com/relaya/relaya/src/backend/domain/artifact"
	"github.com/relaya/relaya/src/backend/domain/contextbundle"
	"github.com/relaya/relaya/src/backend/domain/identity"
	"github.com/relaya/relaya/src/backend/infrastructure/outbound/filestore"
	"github.com/relaya/relaya/src/backend/infrastructure/outbound/sqlite"
	"github.com/relaya/relaya/src/backend/platform/eventbus"
)

func TestTaskCreateBindsContextArtifactToCreatedTask(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, time.August, 31, 11, 0, 0, 0, time.UTC)
	root := t.TempDir()
	store, err := sqlite.Open(filepath.Join(root, "relaya.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	originPerson, originDevice, originHub := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID()
	targetPerson, targetDevice, targetHub := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID()
	insertProfile(t, ctx, store, originPerson, originDevice, originHub, now)
	insertProfile(t, ctx, store, targetPerson, targetDevice, targetHub, now)
	if err := store.UpsertAgent(ctx, agent.Endpoint{ID: identity.NewAgentID(), DeviceID: targetDevice, Provider: agent.ProviderCodex, DisplayName: "Codex", Status: "online", Shared: true, Capabilities: agent.Capabilities{Start: true}, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatalf("UpsertAgent: %v", err)
	}

	filePath := filepath.Join(root, "input.txt")
	if err := os.WriteFile(filePath, []byte("bound input"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	artifacts, err := application.NewArtifactService(store, filestore.New(), filepath.Join(root, "files"), originPerson, fixedClock{value: now})
	if err != nil {
		t.Fatalf("NewArtifactService: %v", err)
	}
	registered, err := artifacts.RegisterLocal(ctx, filePath, "input.txt", "text/plain", nil)
	if err != nil {
		t.Fatalf("RegisterLocal: %v", err)
	}

	service, err := application.NewTaskService(store, store, fixedClock{value: now}, eventbus.New(), application.ExecutionCancellerFunc(func(context.Context, agent.Session) error { return nil }), filestore.New())
	if err != nil {
		t.Fatalf("NewTaskService: %v", err)
	}
	created, err := service.Create(ctx, application.CreateTaskCommand{
		OriginPersonID: originPerson, OriginDeviceID: originDevice, TargetPersonID: targetPerson,
		Title: "Artifact task", Description: "Use the input", ExpectedOutput: "Done",
		Context: contextbundle.NewBundle("input", []contextbundle.Item{{ID: "input", Ordinal: 1, Kind: contextbundle.KindArtifact, Title: "input.txt", ArtifactID: &registered.ID}}, now),
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	persisted, err := store.Repositories().Artifacts.Get(ctx, registered.ID)
	if err != nil {
		t.Fatalf("Get artifact: %v", err)
	}
	if persisted.TaskID == nil || *persisted.TaskID != created.ID {
		t.Fatalf("artifact task binding = %v, want %s", persisted.TaskID, created.ID)
	}
	if persisted.Status != artifact.StatusReady {
		t.Fatalf("artifact status = %s, want ready", persisted.Status)
	}
}

func TestDeleteLocalRemovesOnlyUnboundArtifactMetadata(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, time.August, 31, 12, 0, 0, 0, time.UTC)
	root := t.TempDir()
	store, err := sqlite.Open(filepath.Join(root, "relaya.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	personID, deviceID, hubID := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID()
	insertProfile(t, ctx, store, personID, deviceID, hubID, now)
	path := filepath.Join(root, "input.txt")
	if err := os.WriteFile(path, []byte("keep source"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	artifacts, err := application.NewArtifactService(store, filestore.New(), filepath.Join(root, "files"), personID, fixedClock{value: now})
	if err != nil {
		t.Fatalf("NewArtifactService: %v", err)
	}
	registered, err := artifacts.RegisterLocal(ctx, path, "input.txt", "text/plain", nil)
	if err != nil {
		t.Fatalf("RegisterLocal: %v", err)
	}
	if err := artifacts.DeleteLocal(ctx, registered.ID); err != nil {
		t.Fatalf("DeleteLocal: %v", err)
	}
	if _, err := store.Repositories().Artifacts.Get(ctx, registered.ID); !errors.Is(err, application.ErrNotFound) {
		t.Fatalf("deleted artifact lookup error = %v, want not found", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("DeleteLocal removed source file: %v", err)
	}
}
