package application_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/application"
	"github.com/suxuan/suxuan/src/backend/domain/identity"
	"github.com/suxuan/suxuan/src/backend/domain/result"
	"github.com/suxuan/suxuan/src/backend/domain/wire"
	"github.com/suxuan/suxuan/src/backend/infrastructure/outbound/filestore"
)

func TestResultArtifactDeliveryBlocksTaskResultUntilFileCompleteAck(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, time.August, 31, 11, 0, 0, 0, time.UTC)
	store := openWireTestStore(t, "file:result-artifact-delivery-test?mode=memory&cache=shared")
	sourcePerson := identity.NewPersonID()
	sourceDir := t.TempDir()
	path := filepath.Join(sourceDir, "result.txt")
	if err := os.WriteFile(path, []byte("completed result"), 0o600); err != nil {
		t.Fatalf("write result file: %v", err)
	}
	artifacts, err := application.NewArtifactService(store, filestore.New(), sourceDir, sourcePerson, collectorClock{now: now})
	if err != nil {
		t.Fatalf("NewArtifactService: %v", err)
	}
	taskID := identity.NewTaskID()
	peerHubID := identity.NewHubID()
	registered, err := artifacts.RegisterLocal(ctx, path, "result.txt", "text/plain", &taskID)
	if err != nil {
		t.Fatalf("RegisterLocal: %v", err)
	}
	artifactID := registered.ID
	payload, err := json.Marshal(wire.TaskStatePayload{Task: nil, Result: &result.Bundle{
		ID:        identity.NewBundleID(),
		AttemptID: identity.NewAttemptID(),
		Summary:   "completed",
		Items:     []result.Item{{ID: "artifact-item", Ordinal: 1, Kind: result.KindArtifact, Title: "Result", ArtifactID: &artifactID}},
		CreatedAt: now,
	}})
	if err != nil {
		t.Fatalf("marshal result payload: %v", err)
	}
	if err := artifacts.EnqueueForTask(ctx, peerHubID, taskID, payload); err != nil {
		t.Fatalf("EnqueueForTask: %v", err)
	}
	ready, err := artifacts.ResultDeliveryReady(ctx, peerHubID, payload)
	if err != nil {
		t.Fatalf("ResultDeliveryReady before ack: %v", err)
	}
	if ready {
		t.Fatal("result delivery was ready before file.complete acknowledgement")
	}
	messages, err := store.Repositories().Wire.ListByAggregate(ctx, string(artifactID))
	if err != nil {
		t.Fatalf("ListByAggregate: %v", err)
	}
	if len(messages) == 0 || messages[len(messages)-1].Type != "file.complete" {
		t.Fatalf("artifact messages = %#v", messages)
	}
	if err := store.Repositories().Wire.MarkAcknowledged(ctx, messages[len(messages)-1].ID, now); err != nil {
		t.Fatalf("MarkAcknowledged: %v", err)
	}
	ready, err = artifacts.ResultDeliveryReady(ctx, peerHubID, payload)
	if err != nil {
		t.Fatalf("ResultDeliveryReady after ack: %v", err)
	}
	if !ready {
		t.Fatal("result delivery remained blocked after file.complete acknowledgement")
	}
}
