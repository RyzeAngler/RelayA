package application_test

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/drivers"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/sessionfiles"
	repo "github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/sqlite"
	studiodb "github.com/suxuan/suxuan/src/backend/studio/infrastructure/sqlite"
)

type slowFinalSnapshot struct {
	application.GitInspector
	calls   int
	expired bool
}

func (git *slowFinalSnapshot) Snapshot(ctx context.Context, _ string) (chatroom.GitSnapshot, error) {
	git.calls++
	if git.calls != 2 { // Only the first turn's closing snapshot stalls.
		return chatroom.GitSnapshot{}, nil
	}
	if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > 3*time.Second {
		return chatroom.GitSnapshot{}, errors.New("missing cleanup deadline")
	}
	<-ctx.Done()
	git.expired = errors.Is(ctx.Err(), context.DeadlineExceeded)
	// CommandContext can report the killed process instead of the context error.
	return chatroom.GitSnapshot{}, errors.New("git status: signal: killed")
}

type completingDriver struct{ application.StudioDriver }

func (completingDriver) AgentType() agentruntime.AgentType { return agentruntime.Codex }
func (completingDriver) RunTurn(_ context.Context, req agentruntime.TurnRequest, emit func(agentruntime.NormalizedStreamEvent) error) error {
	return emit(agentruntime.NormalizedStreamEvent{Type: agentruntime.Completed, ProviderSessionID: req.RoomAgentID + "-native"})
}

type snapshotObserver struct{}

func (snapshotObserver) Observe(context.Context, application.TurnObservation) error { return nil }

type snapshotClock struct{}

func (snapshotClock) Now() time.Time { return time.Now() }

type downstreamFinished chan struct{}

func (done downstreamFinished) PublishRoomEvent(ctx context.Context, event chatroom.RoomEvent) error {
	if event.Turn != nil && event.Turn.ID == "downstream" && event.Turn.FinishedAt != nil {
		close(done)
	}
	return ctx.Err()
}

func TestFinalSnapshotTimeoutStillCommitsAndAdvances(t *testing.T) {
	ctx := t.Context()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	db, err := studiodb.Open(ctx, filepath.Join(t.TempDir(), "studio.db"))
	check(err)
	defer db.Close()
	store, err := repo.NewStudioStore(db, db)
	check(err)
	project, err := store.Projects.CreateProject(ctx, chatroom.Project{Name: "project", RootPath: t.TempDir()})
	check(err)
	room, err := store.Rooms.CreateRoomWithAgents(ctx, chatroom.Room{ProjectID: project.ID}, []chatroom.RoomAgent{
		{ID: "author", DisplayName: "Author", AgentType: agentruntime.Codex},
		{ID: "reviewer", DisplayName: "Reviewer", AgentType: agentruntime.Codex},
	})
	check(err)
	message := chatroom.RoomMessage{ID: "request", RoomID: room.ID, SenderKind: "user", ContentMarkdown: "Write then review"}
	run := chatroom.Run{
		ID: "run", RoomID: room.ID, SessionID: room.ActiveSessionID, TriggerMsgID: message.ID,
		Turns: []chatroom.Turn{
			{ID: "upstream", AgentID: "author", MessageID: "draft", Task: "write", DeliveryMode: "chat"},
			{ID: "downstream", AgentID: "reviewer", MessageID: "review", Task: "review", DeliveryMode: "chat"},
		},
		Edges: []chatroom.TurnEdge{{FromTurnID: "upstream", ToTurnID: "downstream"}},
	}
	_, _, err = store.Runs.CreateRunAtomic(ctx, message, run)
	check(err)

	git := &slowFinalSnapshot{}
	done := make(downstreamFinished)
	registry, err := drivers.NewRegistry(completingDriver{})
	check(err)
	composer, err := application.NewTurnContextComposer(store.Consensus, store.Rollovers)
	check(err)
	service, err := application.NewRoomService(application.RoomServiceConfig{
		Runs: store.Runs, Rooms: store.Rooms, Projects: store.Projects, Messages: store.Messages,
		Context: composer, Files: sessionfiles.Store{}, Gate: application.NewRoomAgentGate(),
		Git: git, Drivers: registry, Events: done, Clock: snapshotClock{}, Observer: snapshotObserver{}, Logger: slog.Default(),
	})
	check(err)
	defer func() {
		if err := service.Shutdown(ctx); err != nil {
			t.Error(err)
		}
	}()
	check(service.Recover(ctx))
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("downstream turn did not finish")
	}
	if !git.expired {
		t.Fatal("upstream closing snapshot did not reach its deadline")
	}
	saved, err := store.Runs.GetRun(ctx, run.ID)
	check(err)
	for _, turn := range saved.Turns {
		if turn.Status != chatroom.TurnCompleted {
			t.Errorf("stored turn %s = %s, want completed (error %q)", turn.ID, turn.Status, turn.ErrorText)
		}
	}
	author, err := store.Rooms.GetRoomAgent(ctx, "author")
	check(err)
	if author.ProtocolSessionID != "author-native" {
		t.Errorf("upstream terminal agent update missing, stored protocol session = %q", author.ProtocolSessionID)
	}
}
