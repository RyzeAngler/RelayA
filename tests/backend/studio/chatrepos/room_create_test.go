package chatrepos_test

import (
	"strings"
	"testing"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

func TestRoomTitleUsesFirstCommittedUserMessage(t *testing.T) {
	fixture := newFixture(t)
	ctx := t.Context()
	room, err := fixture.rooms.CreateRoom(ctx, chatroom.Room{ProjectID: fixture.project.ID})
	must(t, err)
	badMessage := chatroom.RoomMessage{RoomID: room.ID, SenderKind: "user", Status: "invalid", ContentMarkdown: "失败的消息"}
	if _, err := fixture.messages.AppendMessage(ctx, badMessage); err == nil {
		t.Fatal("expected failed insert to roll back the title")
	}
	_, err = fixture.messages.AppendMessage(ctx, chatroom.RoomMessage{RoomID: room.ID, SenderKind: "system", ContentMarkdown: "准备就绪"})
	must(t, err)
	pending, err := fixture.rooms.GetRoom(ctx, room.ID)
	must(t, err)
	if pending.Title != "新会话" {
		t.Fatalf("title before user input: %q", pending.Title)
	}
	content := "@{member-id:Codex}\n  " + strings.Repeat("核", 40)
	for _, message := range []string{content, "后续消息"} {
		_, err = fixture.messages.AppendMessage(ctx, chatroom.RoomMessage{RoomID: room.ID, SenderKind: "user", ContentMarkdown: message})
		must(t, err)
	}
	named, err := fixture.rooms.GetRoom(ctx, room.ID)
	must(t, err)
	if want := "@Codex " + strings.Repeat("核", 25); named.Title != want {
		t.Fatalf("generated title %q, want %q", named.Title, want)
	}
}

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
