package application_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/application"
	"github.com/suxuan/suxuan/src/backend/domain/agent"
	"github.com/suxuan/suxuan/src/backend/domain/artifact"
	"github.com/suxuan/suxuan/src/backend/domain/contextbundle"
	"github.com/suxuan/suxuan/src/backend/domain/event"
	"github.com/suxuan/suxuan/src/backend/domain/identity"
	"github.com/suxuan/suxuan/src/backend/domain/result"
	"github.com/suxuan/suxuan/src/backend/domain/task"
	"github.com/suxuan/suxuan/src/backend/domain/wire"
	"github.com/suxuan/suxuan/src/backend/infrastructure/outbound/filestore"
	"github.com/suxuan/suxuan/src/backend/platform/eventbus"
)

func TestInboundTaskResultWaitsForReadyArtifact(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, time.August, 31, 12, 0, 0, 0, time.UTC)
	store := openWireTestStore(t, "file:inbound-result-artifact-test?mode=memory&cache=shared")
	originPerson, originDevice, originHub := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID()
	targetPerson, targetDevice, targetHub := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID()
	insertWireProfile(t, ctx, store, originPerson, originDevice, originHub, now)
	insertWireProfile(t, ctx, store, targetPerson, targetDevice, targetHub, now)

	value := task.New(task.NewParams{ID: identity.NewTaskID(), TraceID: identity.NewTraceID(), OriginPersonID: originPerson, OriginDeviceID: originDevice, TargetPersonID: targetPerson, TargetDeviceID: targetDevice, Title: "Result", Description: "wait for file", ExpectedOutput: "report", ContextID: identity.NewBundleID(), Now: now})
	bundle := contextbundle.NewBundle("context", nil, now)
	value.ContextBundleID = bundle.ID
	if err := value.Transition(task.StatusPendingAcceptance, now); err != nil {
		t.Fatalf("transition pending: %v", err)
	}
	attempt := task.NewAttempt(value.ID, 1, task.AssignmentHuman, nil, now)
	if err := value.Assign(task.AssignmentHuman, nil, attempt.ID, now); err != nil {
		t.Fatalf("assign human attempt: %v", err)
	}
	if err := value.Transition(task.StatusAccepted, now); err != nil {
		t.Fatalf("transition accepted: %v", err)
	}
	if err := value.Transition(task.StatusRunning, now); err != nil {
		t.Fatalf("transition running: %v", err)
	}
	attempt.Status = string(task.StatusRunning)
	attempt.StartedAt = &now
	if err := store.WithinTx(ctx, func(repos application.Repositories) error {
		if err := repos.Contexts.Insert(ctx, bundle); err != nil {
			return err
		}
		if err := repos.Tasks.Insert(ctx, value); err != nil {
			return err
		}
		return repos.Attempts.Insert(ctx, attempt)
	}); err != nil {
		t.Fatalf("insert running task: %v", err)
	}

	resultPath := filepath.Join(t.TempDir(), "report.txt")
	if err := os.WriteFile(resultPath, []byte("report"), 0o600); err != nil {
		t.Fatalf("write result fixture: %v", err)
	}
	digest := sha256.Sum256([]byte("report"))
	artifactID := identity.NewArtifactID()
	resultArtifact := artifact.Artifact{ID: artifactID, OwnerPersonID: originPerson, TaskID: &value.ID, Name: "report.txt", MIMEType: "text/plain", SizeBytes: int64(len("report")), SHA256: hex.EncodeToString(digest[:]), Path: resultPath, Status: artifact.StatusReady, CreatedAt: now, UpdatedAt: now}

	remote := *value
	if err := remote.Transition(task.StatusCompleted, now); err != nil {
		t.Fatalf("transition completed: %v", err)
	}
	attemptResult := *attempt
	attemptResult.Status = string(task.StatusCompleted)
	attemptResult.EndedAt = &now
	resultBundle := result.Bundle{
		ID:        identity.NewBundleID(),
		AttemptID: attempt.ID,
		Summary:   "completed with report",
		Items: []result.Item{{
			ID:         "report-item",
			Ordinal:    1,
			Kind:       result.KindArtifact,
			Title:      "Report",
			ArtifactID: &artifactID,
		}},
		CreatedAt: now,
	}
	remote.ResultBundleID = &resultBundle.ID
	record := event.New(remote.ID, remote.TraceID, remote.Revision, "task.completed", "agent", string(targetPerson), nil, now)
	payload, err := json.Marshal(wire.TaskStatePayload{Task: &remote, Attempt: &attemptResult, Result: &resultBundle, Event: record})
	if err != nil {
		t.Fatalf("marshal task.result: %v", err)
	}
	envelope := wire.Envelope{Version: "1", ID: "inbound-result-artifact", Type: "task.result", FromHubID: targetHub, ToHubID: originHub, AggregateID: string(remote.ID), AggregateRevision: remote.Revision, SentAt: now, Payload: payload}

	service, err := application.NewTaskService(store, store, wireTestClock{now}, eventbus.New(), application.ExecutionCancellerFunc(func(context.Context, agent.Session) error { return nil }), filestore.New())
	if err != nil {
		t.Fatalf("NewTaskService: %v", err)
	}
	firstAck, err := service.ApplyInboundTask(ctx, envelope, originPerson, originDevice)
	if err != nil {
		t.Fatalf("apply task.result before file: %v", err)
	}
	if firstAck.Status != wire.AckRetryLater || firstAck.ErrorCode != "RESULT_PERSIST_FAILED" {
		t.Fatalf("task.result before file ack = %#v", firstAck)
	}
	unchanged, err := store.Repositories().Tasks.Get(ctx, value.ID)
	if err != nil {
		t.Fatalf("get unchanged task: %v", err)
	}
	if unchanged.Status != task.StatusRunning || unchanged.ResultBundleID != nil {
		t.Fatalf("task changed before result artifact was ready: %#v", unchanged)
	}
	if err := store.Repositories().Artifacts.Insert(ctx, &resultArtifact); err != nil {
		t.Fatalf("insert received result artifact: %v", err)
	}
	secondAck, err := service.ApplyInboundTask(ctx, envelope, originPerson, originDevice)
	if err != nil {
		t.Fatalf("apply task.result after file: %v", err)
	}
	if secondAck.Status != wire.AckProcessed {
		t.Fatalf("task.result after file ack = %#v", secondAck)
	}
	completed, err := store.Repositories().Tasks.Get(ctx, value.ID)
	if err != nil {
		t.Fatalf("get completed task: %v", err)
	}
	if completed.Status != task.StatusCompleted || completed.ResultBundleID == nil {
		t.Fatalf("completed task = %#v", completed)
	}
}
