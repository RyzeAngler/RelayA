package restapi_test

import (
	"log/slog"
	"testing"

	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/inbound/restapi"
)

func TestRoomSessionResetStartsEmptyHistoryAndRejectsStaleRequests(t *testing.T) {
	runtime := runtimeFixture(t)
	server, err := restapi.New(restapi.Config{Address: "127.0.0.1:19199", Token: "secret", Logger: slog.Default()}, healthChecker{}, runtime)
	if err != nil {
		t.Fatal(err)
	}
	handler := server.Handler()
	project, _ := httpProject(t, handler)
	room := httpRoom(t, handler, project.ID)
	agent := dataOf[chatroom.RoomAgent](t, requestRuntime(t, handler, "POST", "/rooms/"+room.ID+"/agents", `{"agent_type":"codex","display_name":"Member"}`, 201))
	ctx := t.Context()
	agent.ProviderSessionID = "previous-provider"
	agent.ProtocolSessionID = agent.ProviderSessionID
	if err := runtime.Workspace.UpdateRoomAgent(ctx, agent); err != nil {
		t.Fatal(err)
	}
	if _, err := runtime.Workspace.AppendMessage(ctx, chatroom.RoomMessage{RoomID: room.ID, SenderKind: "user", ContentMarkdown: "Prior conversation"}); err != nil {
		t.Fatal(err)
	}
	route := "/rooms/" + room.ID + "/new-session"
	body := jsonBody(t, map[string]string{"session_id": room.ActiveSessionID})
	reset := dataOf[chatroom.Room](t, requestRuntime(t, handler, "POST", route, body, 200))
	if reset.ID != room.ID || reset.ActiveSessionID == room.ActiveSessionID || reset.ActiveSessionID == "" {
		t.Fatalf("bad reset response: %+v", reset)
	}
	requestRuntime(t, handler, "POST", route, body, 409)
	requestRuntime(t, handler, "POST", route, "{}", 400)
	history := dataOf[struct {
		Messages []chatroom.RoomMessage `json:"messages"`
	}](t, requestRuntime(t, handler, "GET", "/rooms/"+room.ID+"/messages", "", 200))
	if len(history.Messages) != 0 {
		t.Fatalf("new chat exposed prior session: %+v", history)
	}
	member, err := runtime.Workspace.GetRoomAgent(ctx, agent.ID)
	if err != nil || member.ProviderSessionID != "" || member.ProtocolSessionID != "" || member.LastSyncedSeq != 1 {
		t.Fatalf("member after reset = %+v, %v", member, err)
	}
}
