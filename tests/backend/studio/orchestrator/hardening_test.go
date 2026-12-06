package orchestrator_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/gitinspect"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/sessionfiles"
)

type observedMessages struct {
	application.MessageStore
	updates atomic.Int64
}

func (s *observedMessages) UpdateMessage(ctx context.Context, message chatroom.RoomMessage) (chatroom.RoomMessage, error) {
	s.updates.Add(1)
	return s.MessageStore.UpdateMessage(ctx, message)
}

type observedRooms struct {
	application.RoomStore
	updates atomic.Int64
}

func (s *observedRooms) UpdateRoomAgent(ctx context.Context, agent chatroom.RoomAgent) error {
	s.updates.Add(1)
	return s.RoomStore.UpdateRoomAgent(ctx, agent)
}
func instrumentedOrchestrator(t *testing.T, f *fixture, messages application.MessageStore, rooms application.RoomStore, drivers ...*fakeDriver) *application.RoomService {
	t.Helper()
	return orchestratorWithGit(t, f, messages, rooms, gitinspect.New(), drivers...)
}
func orchestratorWithGit(t *testing.T, f *fixture, messages application.MessageStore, rooms application.RoomStore, git application.GitInspector, drivers ...*fakeDriver) *application.RoomService {
	return instrumentedService(t, f, f.runs, messages, rooms, git, drivers...)
}
func instrumentedService(t *testing.T, f *fixture, runs application.RunStore, messages application.MessageStore, rooms application.RoomStore, git application.GitInspector, drivers ...*fakeDriver) *application.RoomService {
	t.Helper()
	registry := fakeRegistry{drivers: map[agentruntime.AgentType]application.StudioDriver{}}
	for _, driver := range drivers {
		registry.drivers[driver.kind] = driver
	}
	o, err := application.NewRoomService(application.RoomServiceConfig{Context: f.turnContext, Runs: runs, Files: sessionfiles.Store{},
		Projects: f.projects, Rooms: rooms, Messages: messages, Gate: f.gate,
		Drivers: registry, Git: git, Events: f.events, Observer: observer{}, Clock: clock{}, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := o.Shutdown(context.Background()); err != nil {
			t.Error(err)
		}
	})
	return o
}
func TestStreamingBatchesTextAndOnlyPersistsChangedNativeIdentity(t *testing.T) {
	text := strings.Repeat("a", 10000)
	driver := &fakeDriver{kind: agentruntime.Codex, run: func(_ context.Context, _ agentruntime.TurnRequest, emit func(agentruntime.NormalizedStreamEvent) error) error {
		for _, token := range text {
			if err := emit(agentruntime.NormalizedStreamEvent{Type: agentruntime.TextDelta, Text: string(token), ProviderSessionID: "native", NativeStorageHint: "native-home", RawJSON: []byte(`{"huge":"raw-token"}`)}); err != nil {
				return err
			}
		}
		return emitAll(emit, agentruntime.NormalizedStreamEvent{Type: agentruntime.ToolStep, Name: "read", CapabilityKind: "tool", RawJSON: []byte(`{"item":{"id":"read"}}`)}, agentruntime.NormalizedStreamEvent{Type: agentruntime.Completed})
	}}
	f := prepare(t, driver)
	messages := &observedMessages{MessageStore: f.messages}
	rooms := &observedRooms{RoomStore: f.rooms}
	o := instrumentedOrchestrator(t, f, messages, rooms, driver)
	if _, err := o.PostMessage(t.Context(), f.room.ID, application.PostMessageRequest{ContentMarkdown: "stream", MentionAll: true}); err != nil {
		t.Fatal(err)
	}
	rows := f.finished(t, 1)
	var result chatroom.RoomMessage
	for _, row := range rows {
		if row.SenderKind == "agent" {
			result = row
		}
	}
	if result.ContentMarkdown != text || result.Status != "completed" {
		t.Fatalf("final text lost: length=%d status=%s", len(result.ContentMarkdown), result.Status)
	}
	var reconstructed strings.Builder
	tools := 0
	for _, step := range result.TraceSteps {
		if step.Type == agentruntime.TextDelta {
			reconstructed.WriteString(step.Text)
			if len(step.RawJSON) != 0 {
				t.Fatal("per-token raw JSON retained")
			}
		}
		if step.Type == agentruntime.ToolStep {
			tools++
			if !strings.Contains(string(step.RawJSON), "read") {
				t.Fatal("nontext raw event lost")
			}
		}
	}
	if reconstructed.String() != text || tools != 1 {
		t.Fatal("merged text or nontext trace incomplete")
	}
	if messages.updates.Load() > 25 || rooms.updates.Load() > 3 {
		t.Fatalf("unbounded persistence: messages=%d agents=%d", messages.updates.Load(), rooms.updates.Load())
	}
	streams := 0
	for _, event := range f.events.events() {
		if event.Type == "stream.event" {
			streams++
		}
	}
	if streams > 25 {
		t.Fatalf("unbounded SSE token stream: %d", streams)
	}
}

type failingRunStore struct{ application.RunStore }

func (failingRunStore) CreateRunAtomic(context.Context, chatroom.RoomMessage, chatroom.Run) (chatroom.Run, bool, error) {
	return chatroom.Run{}, false, errors.New("create run failed")
}
func TestPartialMultiAgentJobFailureDoesNotStartAnyWorker(t *testing.T) {
	var calls atomic.Int64
	makeDriver := func(kind agentruntime.AgentType) *fakeDriver {
		return &fakeDriver{kind: kind, run: func(context.Context, agentruntime.TurnRequest, func(agentruntime.NormalizedStreamEvent) error) error {
			calls.Add(1)
			return nil
		}}
	}
	a, b := makeDriver(agentruntime.Codex), makeDriver(agentruntime.Antigravity)
	f := prepare(t, a, b)
	o := instrumentedService(t, f, failingRunStore{f.runs}, f.messages, f.rooms, gitinspect.New(), a, b)
	if _, err := o.PostMessage(t.Context(), f.room.ID, application.PostMessageRequest{ContentMarkdown: "atomic queue", MentionAll: true}); err == nil {
		t.Fatal("second job failure hidden")
	}
	if err := o.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	rows, err := f.messages.MessagesAfter(t.Context(), f.room.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.InProgress() {
			t.Fatal("earlier unstarted job left streaming")
		}
	}
	if calls.Load() != 0 {
		t.Fatalf("partially prepared agent started: %d", calls.Load())
	}
}

type terminalStoreGate struct {
	application.RunStore
	entered chan struct{}
	release <-chan struct{}
	once    sync.Once
}

func (s *terminalStoreGate) FinishTurn(ctx context.Context, id string, status chatroom.TurnStatus, reason string, refs []chatroom.DeliveryRef, message *chatroom.RoomMessage, reported ...chatroom.ReportedFile) ([]chatroom.Turn, error) {
	s.once.Do(func() { close(s.entered) })
	<-s.release
	return s.RunStore.FinishTurn(ctx, id, status, reason, refs, message, reported...)
}
func TestRoomShutdownDeadlineStillJoinsTerminalStoreBeforeReturning(t *testing.T) {
	driver := &fakeDriver{kind: agentruntime.Codex, run: func(_ context.Context, _ agentruntime.TurnRequest, emit func(agentruntime.NormalizedStreamEvent) error) error {
		return emitAll(emit, agentruntime.NormalizedStreamEvent{Type: agentruntime.SessionStarted, ProviderSessionID: "native"}, agentruntime.NormalizedStreamEvent{Type: agentruntime.Completed})
	}}
	f := prepare(t, driver)
	release := make(chan struct{})
	var once sync.Once
	defer once.Do(func() { close(release) })
	store := &terminalStoreGate{RunStore: f.runs, entered: make(chan struct{}), release: release}
	o := instrumentedService(t, f, store, f.messages, f.rooms, gitinspect.New(), driver)
	if _, err := o.PostMessage(t.Context(), f.room.ID, application.PostMessageRequest{ContentMarkdown: "finish", MentionAll: true}); err != nil {
		t.Fatal(err)
	}
	<-store.entered
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- o.Shutdown(ctx) }()
	<-ctx.Done()
	select {
	case err := <-done:
		t.Fatalf("DB could close before owned terminal writer completed: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	once.Do(func() { close(release) })
	if err := <-done; !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("deadline not retained: %v", err)
	}
	rows, err := f.messages.MessagesAfter(t.Context(), f.room.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.SenderKind == "agent" && row.Status != "completed" {
			t.Fatalf("terminal commit was not joined: %+v", row)
		}
	}
}
func TestCancelledQueuedTurnsDoNotTakeGitSnapshots(t *testing.T) {
	driver := &fakeDriver{kind: agentruntime.Codex, run: func(context.Context, agentruntime.TurnRequest, func(agentruntime.NormalizedStreamEvent) error) error {
		t.Error("cancelled queued driver started")
		return nil
	}}
	f := prepare(t, driver)
	release, err := f.gate.Acquire(t.Context(), f.agents[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	git := &countingGit{}
	o := orchestratorWithGit(t, f, f.messages, f.rooms, git, driver)
	for range 5 {
		if _, err := o.PostMessage(t.Context(), f.room.ID, application.PostMessageRequest{ContentMarkdown: "queued", MentionAll: true}); err != nil {
			t.Fatal(err)
		}
	}
	if err := o.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	if git.calls != 0 {
		t.Fatalf("unstarted cancelled queue performed %d final snapshots", git.calls)
	}
}
