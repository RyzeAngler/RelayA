package application_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/application"
	"github.com/suxuan/suxuan/src/backend/domain/agent"
	"github.com/suxuan/suxuan/src/backend/domain/identity"
	"github.com/suxuan/suxuan/src/backend/domain/result"
	"github.com/suxuan/suxuan/src/backend/domain/wire"
	"github.com/suxuan/suxuan/src/backend/infrastructure/outbound/filestore"
	"github.com/suxuan/suxuan/src/backend/platform/eventbus"
)

func TestWireDeliverySendsTaskResultAfterResultArtifactCompletion(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	now := time.Date(2026, time.August, 31, 11, 30, 0, 0, time.UTC)
	store := openWireTestStore(t, "file:result-wire-delivery-test?mode=memory&cache=shared")
	localPerson, localDevice, localHub := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID()
	peerPerson, peerDevice, peerHub := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID()
	insertWireProfile(t, ctx, store, localPerson, localDevice, localHub, now)
	insertWireProfile(t, ctx, store, peerPerson, peerDevice, peerHub, now)

	resultDirectory := t.TempDir()
	resultPath := filepath.Join(resultDirectory, "result.txt")
	if err := os.WriteFile(resultPath, []byte("result"), 0o600); err != nil {
		t.Fatalf("write result: %v", err)
	}
	artifacts, err := application.NewArtifactService(store, filestore.New(), resultDirectory, localPerson, collectorClock{now: now})
	if err != nil {
		t.Fatalf("NewArtifactService: %v", err)
	}
	taskID := identity.NewTaskID()
	registered, err := artifacts.RegisterLocal(ctx, resultPath, "result.txt", "text/plain", &taskID)
	if err != nil {
		t.Fatalf("RegisterLocal: %v", err)
	}
	artifactID := registered.ID
	resultBundle := result.Bundle{ID: identity.NewBundleID(), AttemptID: identity.NewAttemptID(), Summary: "completed", Items: []result.Item{{ID: "result-item", Ordinal: 1, Kind: result.KindArtifact, Title: "Result", ArtifactID: &artifactID}}, CreatedAt: now}
	payload, err := json.Marshal(wire.TaskStatePayload{Result: &resultBundle})
	if err != nil {
		t.Fatalf("marshal result: %v", err)
	}
	message := wire.NewOutbound(peerHub, "task.result", string(taskID), 1, payload, now)
	if err := store.Repositories().Wire.Insert(ctx, message); err != nil {
		t.Fatalf("insert task result: %v", err)
	}
	tasks, err := application.NewTaskService(store, store, collectorClock{now: now}, eventbus.New(), application.ExecutionCancellerFunc(func(context.Context, agent.Session) error { return nil }), filestore.New())
	if err != nil {
		t.Fatalf("NewTaskService: %v", err)
	}
	transport := newResultDeliveryTransport()
	// Outbox retries are scheduled into the future. The polling loop uses real
	// timers, so its injected clock must advance too; a frozen clock used to
	// pass only because variable-width timestamp strings sorted incorrectly.
	deliveryClock := elapsedResultClock{baseline: now, started: time.Now()}
	delivery, err := application.NewWireDeliveryService(store, tasks, transport, artifacts, localHub, localPerson, localDevice, deliveryClock, nil)
	if err != nil {
		t.Fatalf("NewWireDeliveryService: %v", err)
	}
	runDone := make(chan error, 1)
	go func() { runDone <- delivery.Run(ctx) }()

	deadline := time.After(5 * time.Second)
	for {
		select {
		case <-deadline:
			cancel()
			t.Fatalf("task.result was not sent; sends=%#v", transport.sentTypes())
		default:
		}
		types := transport.sentTypes()
		if containsString(types, "task.result") {
			cancel()
			if runErr := <-runDone; runErr != context.Canceled {
				t.Fatalf("wire delivery run error = %v", runErr)
			}
			completeIndex := indexOfString(types, "file.complete")
			resultIndex := indexOfString(types, "task.result")
			if completeIndex < 0 || resultIndex < 0 || completeIndex >= resultIndex {
				t.Fatalf("send order = %#v, want file.complete before task.result", types)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

type elapsedResultClock struct{ baseline, started time.Time }

func (c elapsedResultClock) Now() time.Time { return c.baseline.Add(time.Since(c.started)) }

type resultDeliveryTransport struct {
	mu   sync.Mutex
	sent []string
	acks chan wire.Envelope
}

func newResultDeliveryTransport() *resultDeliveryTransport {
	return &resultDeliveryTransport{acks: make(chan wire.Envelope, 32)}
}

func (t *resultDeliveryTransport) Send(ctx context.Context, hubID identity.HubID, envelope wire.Envelope) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}
	t.mu.Lock()
	t.sent = append(t.sent, envelope.Type)
	t.mu.Unlock()
	payload, err := json.Marshal(wire.Ack{MessageID: envelope.ID, Status: wire.AckProcessed, AggregateRevision: envelope.AggregateRevision})
	if err != nil {
		return err
	}
	acknowledgement := wire.Envelope{Version: "1", ID: string(identity.NewMessageID()), Type: "ack", FromHubID: hubID, ToHubID: envelope.FromHubID, AggregateID: envelope.AggregateID, AggregateRevision: envelope.AggregateRevision, SentAt: time.Now().UTC(), Payload: payload}
	select {
	case t.acks <- acknowledgement:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (t *resultDeliveryTransport) Messages() <-chan wire.Envelope { return t.acks }

func (t *resultDeliveryTransport) sentTypes() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]string(nil), t.sent...)
}

func containsString(values []string, wanted string) bool { return indexOfString(values, wanted) >= 0 }

func indexOfString(values []string, wanted string) int {
	for index, value := range values {
		if value == wanted {
			return index
		}
	}
	return -1
}
