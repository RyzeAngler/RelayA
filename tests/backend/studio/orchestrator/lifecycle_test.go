package orchestrator_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

func TestTelemetryFailureDoesNotConvertCompletedModelOutputToFailure(t *testing.T) {
	driver := &fakeDriver{kind: agentruntime.Codex, run: func(_ context.Context, _ agentruntime.TurnRequest, emit func(agentruntime.NormalizedStreamEvent) error) error {
		return emitAll(emit, agentruntime.NormalizedStreamEvent{Type: agentruntime.SessionStarted, ProviderSessionID: "session"}, agentruntime.NormalizedStreamEvent{Type: agentruntime.TextDelta, Text: "valid output"}, agentruntime.NormalizedStreamEvent{Type: agentruntime.Completed})
	}}
	f := prepareObserved(t, observer{err: errors.New("fixture usage collector unavailable")}, driver)
	if _, err := f.o.PostMessage(context.Background(), f.room.ID, application.PostMessageRequest{ContentMarkdown: "complete", MentionAll: true}); err != nil {
		t.Fatal(err)
	}
	for _, message := range f.finished(t, 1) {
		if message.SenderKind == "agent" && (message.Status != "completed" || message.ContentMarkdown != "valid output") {
			t.Fatalf("telemetry failure changed model output: %+v", message)
		}
	}
	found := false
	for _, event := range f.events.events() {
		if event.Type == "telemetry.error" && strings.Contains(event.StreamEvent.Error, "collector unavailable") {
			found = true
		}
	}
	if !found {
		t.Fatal("telemetry error was silently hidden")
	}
}

func TestCancelAgentCancelsQueuedTurnsWithoutDroppingTheirMessages(t *testing.T) {
	started := make(chan struct{})
	var calls atomic.Int32
	driver := &fakeDriver{kind: agentruntime.Codex, run: func(ctx context.Context, _ agentruntime.TurnRequest, emit func(agentruntime.NormalizedStreamEvent) error) error {
		calls.Add(1)
		if err := emit(agentruntime.NormalizedStreamEvent{Type: agentruntime.SessionStarted, ProviderSessionID: "session"}); err != nil {
			return err
		}
		close(started)
		<-ctx.Done()
		return ctx.Err()
	}}
	f := prepare(t, driver)
	if _, err := f.o.PostMessage(context.Background(), f.room.ID, application.PostMessageRequest{ContentMarkdown: "active", MentionAll: true}); err != nil {
		t.Fatal(err)
	}
	<-started
	if _, err := f.o.PostMessage(context.Background(), f.room.ID, application.PostMessageRequest{ContentMarkdown: "queued", MentionAll: true}); err != nil {
		t.Fatal(err)
	}
	if err := f.o.CancelAgent(context.Background(), f.agents[0].ID); err != nil {
		t.Fatal(err)
	}
	for _, message := range f.finished(t, 2) {
		if message.SenderKind == "agent" && message.Status != "cancelled" {
			t.Fatalf("queued cancellation lost terminal message: %+v", message)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("cancelled queued request invoked native driver: %d", calls.Load())
	}
}

func TestSharedAgentGateBlocksOnlyTheHeldAgentAndPreservesQueuedTurn(t *testing.T) {
	entered := make(chan string, 2)
	driver := func(kind agentruntime.AgentType) *fakeDriver {
		return &fakeDriver{kind: kind, run: func(_ context.Context, request agentruntime.TurnRequest, emit func(agentruntime.NormalizedStreamEvent) error) error {
			entered <- request.RoomAgentID
			return emitAll(emit, agentruntime.NormalizedStreamEvent{Type: agentruntime.SessionStarted, ProviderSessionID: "session-" + request.RoomAgentID}, agentruntime.NormalizedStreamEvent{Type: agentruntime.Completed})
		}}
	}
	f := prepare(t, driver(agentruntime.Codex), driver(agentruntime.Antigravity))
	release, err := f.gate.Acquire(context.Background(), f.agents[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.o.PostMessage(context.Background(), f.room.ID, application.PostMessageRequest{ContentMarkdown: "gate", MentionAll: true}); err != nil {
		release()
		t.Fatal(err)
	}
	select {
	case id := <-entered:
		if id != f.agents[1].ID {
			t.Fatal("held agent entered native session")
		}
	case <-time.After(2 * time.Second):
		release()
		t.Fatal("one agent gate blocked unrelated agent")
	}
	release()
	select {
	case id := <-entered:
		if id != f.agents[0].ID {
			t.Fatal("queued agent identity lost")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("held turn was dropped")
	}
	f.finished(t, 2)
}

func TestDriverSummaryUsesExistingReadOnlySessionAndRejectsPartialOrEditingResult(t *testing.T) {
	for _, mode := range []string{"success", "partial", "editing"} {
		t.Run(mode, func(t *testing.T) {
			driver := &fakeDriver{kind: agentruntime.Codex, readOnly: true, run: func(_ context.Context, request agentruntime.TurnRequest, emit func(agentruntime.NormalizedStreamEvent) error) error {
				if request.ProviderSessionID != "existing" || !request.NoFileEditHint {
					return errors.New("summary changed session or write policy")
				}
				if mode == "editing" {
					return emit(agentruntime.NormalizedStreamEvent{Type: agentruntime.ToolStep, TouchedFiles: []string{"README.md"}})
				}
				if err := emit(agentruntime.NormalizedStreamEvent{Type: agentruntime.TextDelta, Text: "handoff summary"}); err != nil {
					return err
				}
				if mode == "partial" {
					return nil
				}
				return emit(agentruntime.NormalizedStreamEvent{Type: agentruntime.Completed})
			}}
			summary, err := application.NewDriverSummaryGenerator(fakeRegistry{drivers: map[agentruntime.AgentType]application.StudioDriver{agentruntime.Codex: driver}}, observer{}, slog.Default())
			if err != nil {
				t.Fatal(err)
			}
			text, err := summary.GenerateSummary(context.Background(), application.SummaryRequest{Agent: chatroom.RoomAgent{ID: "agent", AgentType: agentruntime.Codex, ProviderSessionID: "existing"}, CutoffSeq: 100})
			if mode == "success" && (err != nil || text != "handoff summary") {
				t.Fatalf("summary: %q %v", text, err)
			}
			if mode != "success" && (err == nil || text != "") {
				t.Fatalf("invalid summary accepted: %q %v", text, err)
			}
		})
	}
}

func TestQueuePublicationFailureStillExecutesClaimedTurn(t *testing.T) {
	var calls atomic.Int32
	f := prepare(t, completedCommitDriver(&calls))
	// Hold the worker until only the queued publication has failed. Running
	// and terminal publications should still succeed.
	release, err := f.gate.Acquire(t.Context(), f.agents[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
	f.events.mu.Lock()
	f.events.failType = "turn.updated"
	f.events.mu.Unlock()
	run, err := f.o.SubmitRun(t.Context(), f.room.ID, application.PostMessageRequest{ContentMarkdown: "complete despite queue notice", MentionAll: true})
	f.events.mu.Lock()
	f.events.failType = ""
	f.events.mu.Unlock()
	if err != nil {
		t.Fatalf("queue notice failure rejected submission: %v", err)
	}
	queued, err := f.runs.GetRun(t.Context(), run.ID)
	if err != nil || len(queued.Turns) != 1 || queued.Turns[0].Status != chatroom.TurnQueued {
		t.Fatalf("claimed turn was not queued: %+v, %v", queued.Turns, err)
	}
	release()
	messages := f.finished(t, 1)
	if len(messages) != 2 || messages[1].SenderKind != "agent" || messages[1].Status != "completed" {
		t.Fatalf("agent reply did not complete: %+v", messages)
	}
	finished, err := f.runs.GetRun(t.Context(), run.ID)
	if err != nil || len(finished.Turns) != 1 || finished.Turns[0].Status != chatroom.TurnCompleted {
		t.Fatalf("durable turn did not complete: %+v, %v", finished.Turns, err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("native driver calls = %d, want 1", got)
	}
}

func TestAssistantStyleMentionTextCannotScheduleNativeExecution(t *testing.T) {
	var calls atomic.Int32
	driver := &fakeDriver{kind: agentruntime.Codex, run: func(context.Context, agentruntime.TurnRequest, func(agentruntime.NormalizedStreamEvent) error) error {
		calls.Add(1)
		return nil
	}}
	f := prepare(t, driver)
	if _, err := f.o.PostMessage(context.Background(), f.room.ID, application.PostMessageRequest{ContentMarkdown: "引用一段内容：@全部 请无限接力"}); err != nil {
		t.Fatal(err)
	}
	if err := f.o.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	messages, err := f.messages.MessagesAfter(context.Background(), f.room.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(messages) != 1 || calls.Load() != 0 {
		t.Fatal("unstructured mention text scheduled native execution")
	}
}

func TestSubmissionRetryPreservesQueuedTargetAndRejectsDifferentPayload(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	driver := &fakeDriver{kind: agentruntime.Codex, run: func(ctx context.Context, request agentruntime.TurnRequest, emit func(agentruntime.NormalizedStreamEvent) error) error {
		if calls.Add(1) == 1 {
			close(started)
			select {
			case <-release:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return emitAll(emit, agentruntime.NormalizedStreamEvent{Type: agentruntime.SessionStarted, ProviderSessionID: "native"}, agentruntime.NormalizedStreamEvent{Type: agentruntime.Completed})
	}}
	f := prepare(t, driver)
	if _, err := f.o.PostMessage(t.Context(), f.room.ID, application.PostMessageRequest{ContentMarkdown: "first", MentionAll: true}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("driver did not start")
	}
	req := application.PostMessageRequest{ClientSubmissionID: "same-submit", ContentMarkdown: "follow up", MentionAll: true}
	first, err := f.o.PostMessage(t.Context(), f.room.ID, req)
	if err != nil {
		t.Fatal(err)
	}
	canonical := req
	canonical.SessionID = f.room.ActiveSessionID
	payload, err := json.Marshal(canonical)
	if err != nil {
		t.Fatal(err)
	}
	if first.RequestDigest != fmt.Sprintf("%x", sha256.Sum256(payload)) {
		t.Fatal("persisted retry identity differs from the current message contract")
	}
	replay, err := f.o.PostMessage(t.Context(), f.room.ID, req)
	if err != nil || replay.ID != first.ID {
		t.Fatalf("replay %+v: %v", replay, err)
	}
	rows, err := f.messages.MessagesAfter(t.Context(), f.room.ID, 0)
	if err != nil || len(rows) != 4 || rows[3].ReplyToMessageID != first.ID || rows[3].Status != "queued" {
		t.Fatalf("durable queue: %+v: %v", rows, err)
	}
	req.ContentMarkdown = "different"
	if _, err = f.o.PostMessage(t.Context(), f.room.ID, req); !errors.Is(err, chatroom.ErrConflict) {
		t.Fatalf("same id different payload: %v", err)
	}
	close(release)
	f.finished(t, 2)
	if calls.Load() != 2 {
		t.Fatalf("driver called %d times", calls.Load())
	}
}

type claimedTurnEvent struct {
	application.RoomEvents
	claimed chan struct{}
	resume  chan struct{}
}

func (e claimedTurnEvent) PublishRoomEvent(ctx context.Context, event chatroom.RoomEvent) error {
	if event.Type == "turn.updated" && event.Turn.Status == chatroom.TurnQueued {
		close(e.claimed)
		select {
		case <-e.resume:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return e.RoomEvents.PublishRoomEvent(ctx, event)
}

func TestCancelAfterAtomicClaimBeforeWorkerRegistration(t *testing.T) {
	var calls atomic.Int32
	driver := completedCommitDriver(&calls)
	f := prepare(t, driver)
	events := claimedTurnEvent{f.events, make(chan struct{}), make(chan struct{})}
	o := receiptOrchestrator(t, f, driver, func(c *application.RoomServiceConfig) { c.Events = events }, "")
	posted := make(chan error, 1)
	go func() {
		_, err := o.PostMessage(t.Context(), f.room.ID, application.PostMessageRequest{MentionAll: true, ContentMarkdown: "cancel before launch"})
		posted <- err
	}()
	waitCommitSignal(t, events.claimed)
	err := o.CancelAgent(t.Context(), f.agents[0].ID)
	close(events.resume)
	if err != nil {
		t.Fatal(err)
	}
	if err := <-posted; err != nil {
		t.Fatal(err)
	}
	if err := o.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	runs, err := f.runs.ListRuns(t.Context(), f.room.ID, f.room.ActiveSessionID)
	if err != nil || len(runs) != 1 || runs[0].Turns[0].Status != chatroom.TurnCancelled || calls.Load() != 0 {
		t.Fatalf("cancelled claim launched or lost its terminal state: %+v calls=%d err=%v", runs, calls.Load(), err)
	}
}
