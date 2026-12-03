package restapi_test

import (
	"testing"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

func TestWorkspaceRecoveryIncludesStoppingAndPreservesNativeCursor(t *testing.T) {
	runtime := runtimeFixture(t)
	workspace := runtime.Workspace.(*application.WorkspaceService)
	project, err := workspace.ProjectStore.CreateProject(t.Context(), chatroom.Project{RootPath: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	room, err := workspace.CreateRoom(t.Context(), chatroom.Room{ProjectID: project.ID, Title: "room"})
	if err != nil {
		t.Fatal(err)
	}
	agent, err := workspace.CreateRoomAgent(t.Context(), chatroom.RoomAgent{RoomID: room.ID, AgentType: "codex", DisplayName: "agent"})
	if err != nil {
		t.Fatal(err)
	}
	agent.TurnStatus, agent.ProviderSessionID, agent.LastSyncedSeq, agent.ActivePID = "stopping", "native", 5, 123
	if err := workspace.UpdateRoomAgent(t.Context(), agent); err != nil {
		t.Fatal(err)
	}
	for _, status := range []string{"streaming", "queued"} {
		if _, err := workspace.AppendMessage(t.Context(), chatroom.RoomMessage{RoomID: room.ID, SenderKind: "agent", SenderAgentID: agent.ID, Status: status}); err != nil {
			t.Fatal(err)
		}
	}
	if err := workspace.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	got, err := workspace.GetRoomAgent(t.Context(), agent.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.TurnStatus != "error" || got.ActivePID != 0 || got.LastError == "" || got.ProviderSessionID != "native" || got.LastSyncedSeq != 5 {
		t.Fatalf("stopping recovery corrupted identity: %+v", got)
	}
	rows, err := workspace.MessagesAfter(t.Context(), room.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].Status != "failed" || rows[1].Status != "failed" {
		t.Fatalf("interrupted streaming not committed failed: %+v", rows)
	}
}
