package sqlite_test

import (
	"context"
	"testing"
	"time"

	"github.com/relaya/relaya/src/backend/application"
	"github.com/relaya/relaya/src/backend/domain/agent"
	"github.com/relaya/relaya/src/backend/domain/identity"
	"github.com/relaya/relaya/src/backend/infrastructure/outbound/sqlite"
)

func TestUpsertDetectionPersistsAdapterCapabilities(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open("file:relaya-detection-capabilities-test?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	now := time.Date(2026, time.August, 30, 13, 0, 0, 0, time.UTC)
	personID, deviceID, hubID := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID()
	insertProfile(t, ctx, store, personID, deviceID, hubID, now)
	updated, err := store.UpsertDetection(ctx, deviceID, application.DetectionResult{
		AgentType: "codex", Detected: true, Command: "/usr/local/bin/codex", Version: "test",
		Capabilities: agent.Capabilities{Start: true, Resume: false, Cancel: true, StreamEvents: true},
	}, now)
	if err != nil {
		t.Fatalf("UpsertDetection: %v", err)
	}
	if updated.AgentID == nil {
		t.Fatal("UpsertDetection did not return agent ID")
	}
	agents, err := store.ListLocalAgents(ctx, deviceID, "codex", true)
	if err != nil {
		t.Fatalf("ListLocalAgents: %v", err)
	}
	if len(agents) != 1 || agents[0].Capabilities == nil {
		t.Fatalf("local agents = %#v", agents)
	}
	if agents[0].Capabilities.Start != true || agents[0].Capabilities.Resume || !agents[0].Capabilities.Cancel || !agents[0].Capabilities.StreamEvents {
		t.Fatalf("persisted capabilities = %#v", agents[0].Capabilities)
	}
}
