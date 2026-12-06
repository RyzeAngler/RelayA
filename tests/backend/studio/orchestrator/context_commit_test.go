package orchestrator_test

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

func TestContextCommitRejectsCancellationWhileTerminalSQLiteWriteIsPending(t *testing.T) {
	var calls atomic.Int32
	driver := completedCommitDriver(&calls)
	f := prepare(t, driver)
	store := &gatedTerminalStore{RunStore: f.runs, entered: make(chan struct{}), release: make(chan struct{})}
	defer close(store.release)
	o := receiptOrchestrator(t, f, driver, func(config *application.RoomServiceConfig) { config.Runs = store }, "")
	first, err := o.PostMessage(t.Context(), f.room.ID, application.PostMessageRequest{ContentMarkdown: "terminal write pending", MentionAll: true})
	if err != nil {
		t.Fatal(err)
	}
	waitCommitSignal(t, store.entered)
	if _, err := o.PostMessage(t.Context(), f.room.ID, application.PostMessageRequest{ContentMarkdown: "queued before cancel", MentionAll: true}); err != nil {
		t.Fatal(err)
	}
	if err := cancelPendingCommit(t, o, f.agents[0].ID); !errors.Is(err, chatroom.ErrConflict) || !strings.Contains(err.Error(), "committing") {
		t.Fatalf("terminal commit falsely reported accepted cancellation: %v", err)
	}
	agent, err := f.rooms.GetRoomAgent(t.Context(), f.agents[0].ID)
	if err != nil || agent.LastSyncedSeq != 0 {
		t.Fatalf("cursor advanced before terminal write: %+v %v", agent, err)
	}
	store.release <- struct{}{}
	messages := receiptAgentMessages(f.finished(t, 2))
	awaitReceiptIdle(t, o, f.agents[0].ID)
	assertNoReceipt(t, messages[0])
	if messages[0].Status != "completed" || messages[0].Seq <= first.Seq {
		t.Fatalf("terminal message did not commit: %+v", messages[0])
	}
	if messages[1].Status != "cancelled" || calls.Load() != 1 {
		t.Fatalf("queued cancellation was lost after current commit conflict: calls=%d messages=%+v", calls.Load(), messages)
	}
	assertNoReceipt(t, messages[1])
	agent, err = f.rooms.GetRoomAgent(t.Context(), f.agents[0].ID)
	if err != nil || agent.LastSyncedSeq != 0 {
		t.Fatalf("ordinary turn changed the historical cursor: %+v %v", agent, err)
	}
}

func TestContextCommitSQLiteWriteFailureRemainsVisibleAfterCancellationIsRejected(t *testing.T) {
	var calls atomic.Int32
	driver := completedCommitDriver(&calls)
	f := prepare(t, driver)
	store := &gatedTerminalStore{RunStore: f.runs, entered: make(chan struct{}), release: make(chan struct{}), failure: errors.New("fixture terminal write failed")}
	defer close(store.release)
	o := receiptOrchestrator(t, f, driver, func(config *application.RoomServiceConfig) { config.Runs = store }, "fixture terminal write failed")
	if _, err := o.PostMessage(t.Context(), f.room.ID, application.PostMessageRequest{ContentMarkdown: "terminal persistence failure", MentionAll: true}); err != nil {
		t.Fatal(err)
	}
	waitCommitSignal(t, store.entered)
	if err := cancelPendingCommit(t, o, f.agents[0].ID); !errors.Is(err, chatroom.ErrConflict) {
		t.Fatalf("committing turn accepted cancellation: %v", err)
	}
	store.release <- struct{}{}
	awaitReceiptIdle(t, o, f.agents[0].ID)
	messages, err := f.messages.MessagesAfter(t.Context(), f.room.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	message := receiptAgentMessages(messages)[0]
	assertNoReceipt(t, message)
	agent, err := f.rooms.GetRoomAgent(t.Context(), f.agents[0].ID)
	if err != nil || agent.LastSyncedSeq != 0 || message.Status != "streaming" {
		t.Fatalf("failed terminal commit persisted false synchronization: %+v %+v %v", agent, message, err)
	}
	if agent.TurnStatus != "running" {
		t.Fatalf("badge changed despite rolled-back turn: %q", agent.TurnStatus)
	}
	for _, event := range f.events.events() {
		if event.Agent != nil && event.Agent.ID == agent.ID && event.Agent.TurnStatus != "running" {
			t.Fatalf("uncommitted member badge broadcast: %+v", event.Agent)
		}
	}
	// receiptOrchestrator cleanup asserts Shutdown retains the actual store error.
}

func TestContextCommitCancelRoomStillCancelsOtherActiveAgents(t *testing.T) {
	var calls atomic.Int32
	committing := completedCommitDriver(&calls)
	active, cancelled := make(chan struct{}), make(chan struct{})
	other := &fakeDriver{kind: agentruntime.Antigravity, run: func(ctx context.Context, _ agentruntime.TurnRequest, emit func(agentruntime.NormalizedStreamEvent) error) error {
		if err := emit(agentruntime.NormalizedStreamEvent{Type: agentruntime.SessionStarted, ProviderSessionID: "native-active"}); err != nil {
			return err
		}
		close(active)
		<-ctx.Done()
		close(cancelled)
		return ctx.Err()
	}}
	f := prepare(t, committing, other)
	store := &gatedTerminalStore{RunStore: f.runs, entered: make(chan struct{}), release: make(chan struct{})}
	defer close(store.release)
	o := receiptOrchestrator(t, f, committing, func(config *application.RoomServiceConfig) {
		config.Runs = store
		config.Drivers = fakeRegistry{drivers: map[agentruntime.AgentType]application.StudioDriver{committing.kind: committing, other.kind: other}}
	}, "")
	if _, err := o.PostMessage(t.Context(), f.room.ID, application.PostMessageRequest{ContentMarkdown: "cancel all despite commit", MentionAll: true}); err != nil {
		t.Fatal(err)
	}
	waitCommitSignal(t, store.entered)
	waitCommitSignal(t, active)
	if err := o.CancelRoom(t.Context(), f.room.ID); !errors.Is(err, chatroom.ErrConflict) {
		t.Fatalf("room did not expose current commit conflict: %v", err)
	}
	waitCommitSignal(t, cancelled)
	store.release <- struct{}{}
	messages := receiptAgentMessages(f.finished(t, 2))
	for _, message := range messages {
		if message.SenderAgentID == f.agents[1].ID {
			if message.Status != "cancelled" {
				t.Fatalf("another agent was left running after commit conflict: %+v", message)
			}
			assertNoReceipt(t, message)
		}
	}
}

func TestContextCommitShutdownWaitsForTerminalSQLiteWrite(t *testing.T) {
	var calls atomic.Int32
	driver := completedCommitDriver(&calls)
	f := prepare(t, driver)
	store := &gatedTerminalStore{RunStore: f.runs, entered: make(chan struct{}), release: make(chan struct{})}
	defer close(store.release)
	o := receiptOrchestrator(t, f, driver, func(config *application.RoomServiceConfig) { config.Runs = store }, "")
	_, err := o.PostMessage(t.Context(), f.room.ID, application.PostMessageRequest{ContentMarkdown: "shutdown waits for commit", MentionAll: true})
	if err != nil {
		t.Fatal(err)
	}
	waitCommitSignal(t, store.entered)
	shutdown := make(chan error, 1)
	go func() { shutdown <- o.Shutdown(context.Background()) }()
	select {
	case err := <-shutdown:
		t.Fatalf("shutdown returned before terminal persistence finished: %v", err)
	case <-time.After(30 * time.Millisecond):
	}
	store.release <- struct{}{}
	select {
	case err := <-shutdown:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown did not join terminal persistence")
	}
	assertNoReceipt(t, receiptAgentMessages(f.finished(t, 1))[0])
}

func completedCommitDriver(calls *atomic.Int32) *fakeDriver {
	return &fakeDriver{kind: agentruntime.Codex, run: func(_ context.Context, _ agentruntime.TurnRequest, emit func(agentruntime.NormalizedStreamEvent) error) error {
		calls.Add(1)
		return emitAll(emit, agentruntime.NormalizedStreamEvent{Type: agentruntime.SessionStarted, ProviderSessionID: "native-commit"}, agentruntime.NormalizedStreamEvent{Type: agentruntime.Completed})
	}}
}

func cancelPendingCommit(t *testing.T, o *application.RoomService, id string) error {
	t.Helper()
	result := make(chan error, 1)
	go func() { result <- o.CancelAgent(t.Context(), id) }()
	select {
	case err := <-result:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("cancellation blocked behind terminal database persistence")
		return nil
	}
}

func waitCommitSignal(t *testing.T, signal <-chan struct{}) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(5 * time.Second):
		t.Fatal("controlled commit boundary was not reached")
	}
}

type gatedTerminalStore struct {
	application.RunStore
	entered chan struct{}
	release chan struct{}
	failure error
	gated   atomic.Bool
}

func (s *gatedTerminalStore) FinishTurn(ctx context.Context, id string, status chatroom.TurnStatus, reason string, refs []chatroom.DeliveryRef, message *chatroom.RoomMessage, reported ...chatroom.ReportedFile) ([]chatroom.Turn, error) {
	if status == chatroom.TurnCompleted && s.gated.CompareAndSwap(false, true) {
		close(s.entered)
		select {
		case <-s.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		if s.failure != nil {
			return nil, s.failure
		}
	}
	return s.RunStore.FinishTurn(ctx, id, status, reason, refs, message, reported...)
}
