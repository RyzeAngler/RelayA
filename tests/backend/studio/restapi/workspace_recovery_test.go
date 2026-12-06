package restapi_test

import (
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/inbound/restapi"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/drivers"
	repo "github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/sqlite"
	studiodb "github.com/suxuan/suxuan/src/backend/studio/infrastructure/sqlite"
	"github.com/suxuan/suxuan/src/backend/studio/platform/eventbus"
)

func TestWorkspaceRecoveryProjectsInterruptedTurnAndPreservesNativeCursor(t *testing.T) {
	db, err := studiodb.Open(t.Context(), filepath.Join(t.TempDir(), "studio.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	store, err := repo.NewStudioStore(db, db)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := drivers.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	events, err := eventbus.New(64, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	runtime, _ := completeRuntimeFixture(t, db, restapi.Runtime{}, registry, events, nil)
	workspace := runtime.Workspace.(*application.WorkspaceService)
	project, err := workspace.ProjectStore.CreateProject(t.Context(), chatroom.Project{RootPath: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	room, err := workspace.CreateRoom(t.Context(), chatroom.Room{ProjectID: project.ID, Title: "room"})
	if err != nil {
		t.Fatal(err)
	}
	agent, err := store.Rooms.CreateRoomAgent(t.Context(), chatroom.RoomAgent{RoomID: room.ID, AgentType: "codex", DisplayName: "agent"})
	if err != nil {
		t.Fatal(err)
	}
	agent.ProviderSessionID, agent.LastSyncedSeq, agent.ActivePID = "native", 5, 123
	if err := workspace.UpdateRoomAgent(t.Context(), agent); err != nil {
		t.Fatal(err)
	}
	user := chatroom.RoomMessage{ID: "source", SenderKind: "user", RoomID: room.ID, ContentMarkdown: "run task"}
	graph := chatroom.Run{ID: "run", RoomID: room.ID, SessionID: room.ActiveSessionID, TriggerMsgID: user.ID, Turns: []chatroom.Turn{{ID: "turn", AgentID: agent.ID, MessageID: "reply"}}}
	if _, _, err := store.Runs.CreateRunAtomic(t.Context(), user, graph); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Runs.ClaimReadyTurns(t.Context(), graph.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Runs.StartTurn(t.Context(), "turn"); err != nil {
		t.Fatal(err)
	}
	before, err := workspace.GetRoomAgent(t.Context(), agent.ID)
	if err != nil || before.TurnStatus != "running" {
		t.Fatalf("running projection: %+v %v", before, err)
	}
	if err := workspace.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	got, err := workspace.GetRoomAgent(t.Context(), agent.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.TurnStatus != "error" || got.ActivePID != 0 || got.LastError == "" || got.ProviderSessionID != "native" || got.LastSyncedSeq != 5 {
		t.Fatalf("turn reconciliation corrupted identity: %+v", got)
	}
}
