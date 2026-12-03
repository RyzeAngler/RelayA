package chatrepos_test

import (
	"testing"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

func TestCreateRoomWithAgentsRollsBackAndPreservesOrder(t *testing.T) {
	fixture := newFixture(t)
	ctx := t.Context()
	room := chatroom.Room{ProjectID: fixture.project.ID, Title: "New room"}
	first := chatroom.RoomAgent{ID: "z-first", AgentType: agentruntime.Codex, DisplayName: "Codex", ModelName: "model", ReasoningEffort: "high", FastMode: true}
	second := chatroom.RoomAgent{ID: "a-second", AgentType: agentruntime.Antigravity, DisplayName: "Antigravity", DisplayOrder: 1}
	if _, err := fixture.rooms.CreateRoomWithAgents(ctx, room, []chatroom.RoomAgent{first, first}); err == nil {
		t.Fatal("expected duplicate initial agent to reject creation")
	}
	rooms, err := fixture.rooms.ListRooms(ctx, fixture.project.ID)
	must(t, err)
	if len(rooms) != 1 || rooms[0].ID != fixture.room.ID {
		t.Fatalf("rollback left a partial room: %+v", rooms)
	}
	created, err := fixture.rooms.CreateRoomWithAgents(ctx, room, []chatroom.RoomAgent{first, second})
	must(t, err)
	agents, err := fixture.rooms.ListRoomAgents(ctx, created.ID)
	must(t, err)
	if len(agents) != 2 || agents[0].ID != first.ID || agents[1].ID != second.ID {
		t.Fatalf("unexpected member order: %+v", agents)
	}
	if agents[0].ModelName != first.ModelName || agents[0].ReasoningEffort != first.ReasoningEffort || !agents[0].FastMode {
		t.Fatalf("unexpected model settings: %+v", agents[0])
	}
}
