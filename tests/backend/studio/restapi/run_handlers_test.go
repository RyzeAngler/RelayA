package restapi_test

import (
	"testing"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

func TestSubmissionCreatesOneImmutableRunAndRejectsConflictingRetries(t *testing.T) {
	handler := newServer(t, nil).Handler()
	project, _ := httpProject(t, handler)
	room := httpRoom(t, handler, project.ID)
	base := "/rooms/" + room.ID
	add := func(kind, name string) chatroom.RoomAgent {
		return dataOf[chatroom.RoomAgent](t, requestRuntime(t, handler, "POST", base+"/agents", jsonBody(t, map[string]string{"agent_type": kind, "display_name": name}), 201))
	}
	a, b := add("codex", "A"), add("antigravity", "B")
	input := application.PostMessageRequest{SessionID: room.ActiveSessionID, ClientSubmissionID: "same-task", ContentMarkdown: "@{" + a.ID + ":A} 审阅 README，再交给 @{" + b.ID + ":B} 核验结论"}
	send := func(status int) chatroom.Run {
		response := requestRuntime(t, handler, "POST", base+"/runs", jsonBody(t, input), status)
		if status != 200 {
			return chatroom.Run{}
		}
		return dataOf[chatroom.Run](t, response)
	}
	run := send(200)
	if len(run.Turns) != 2 || len(run.Edges) != 1 || run.Edges[0] != (chatroom.TurnEdge{FromTurnID: run.Turns[0].ID, ToTurnID: run.Turns[1].ID}) {
		t.Fatalf("ordered run: %+v", run)
	}
	if again := send(200); again.ID != run.ID {
		t.Fatal("submission duplicated")
	}
	messages := dataOf[struct{ Messages []chatroom.RoomMessage }](t, requestRuntime(t, handler, "GET", base+"/messages", "", 200)).Messages
	ids := map[string]bool{}
	for _, msg := range messages {
		ids[msg.ID] = true
	}
	if len(messages) != 3 || !ids[run.TriggerMsgID] || !ids[run.Turns[0].MessageID] || !ids[run.Turns[1].MessageID] {
		t.Fatalf("source and reply identities: %+v", messages)
	}
	input.ContentMarkdown = "changed"
	send(409)
	input.SessionID = "expired"
	send(409)
	requestRuntime(t, handler, "POST", base+"/plans/draft", "{}", 404)
}
