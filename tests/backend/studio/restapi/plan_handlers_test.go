package restapi_test

import (
	"encoding/json"
	"testing"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

func TestDraftRequiresApprovalAndRejectsStaleEditAndSubmission(t *testing.T) {
	handler := newServer(t, nil).Handler()
	project, _ := httpProject(t, handler)
	room := httpRoom(t, handler, project.ID)
	base := "/rooms/" + room.ID
	add := func(kind, name string) chatroom.RoomAgent {
		return dataOf[chatroom.RoomAgent](t, requestRuntime(t, handler, "POST", base+"/agents", jsonBody(t, map[string]string{"agent_type": kind, "display_name": name}), 201))
	}
	a, b := add("codex", "A"), add("antigravity", "B")
	input := application.DraftPlanRequest{RoomID: room.ID, SessionID: room.ActiveSessionID, ClientSubmissionID: "same-task", EncodedText: "@{" + a.ID + ":A} @{" + b.ID + ":B} review"}
	send := func(status int) chatroom.ExecutionPlan {
		response := requestRuntime(t, handler, "POST", base+"/plans/draft", jsonBody(t, input), status)
		if status != 200 {
			return chatroom.ExecutionPlan{}
		}
		return dataOf[chatroom.ExecutionPlan](t, response)
	}
	plan := send(200)
	if len(plan.Nodes) != 2 || plan.Status != chatroom.PlanStatusDraft || plan.AutoConfirm || send(200).ID != plan.ID {
		t.Fatalf("unexpected draft %+v", plan)
	}
	input.EncodedText = "another task"
	send(409)
	messages := dataOf[struct {
		Messages []chatroom.RoomMessage `json:"messages"`
	}](t, requestRuntime(t, handler, "GET", base+"/messages", "", 200))
	if len(messages.Messages) != 1 || messages.Messages[0].ID != plan.SourceMsgID {
		t.Fatalf("duplicate source or unconfirmed dispatch: %+v", messages.Messages)
	}
	plan.Nodes[1].DependsOn = []string{plan.Nodes[0].ID}
	patch := jsonBody(t, map[string]any{"revision": plan.Revision, "nodes": plan.Nodes})
	endpoint := base + "/plans/" + plan.ID
	updated := dataOf[chatroom.ExecutionPlan](t, requestRuntime(t, handler, "PATCH", endpoint, patch, 200))
	if len(updated.Nodes[1].InputFiles) != 1 || updated.Nodes[1].InputFiles[0] != updated.Nodes[0].OutputFile || len(updated.Nodes[1].DependsOn) != 1 || updated.Revision <= plan.Revision {
		t.Fatal("graph update lost")
	}
	requestRuntime(t, handler, "PATCH", endpoint, patch, 409)
	requestRuntime(t, handler, "POST", endpoint+"/confirm", jsonBody(t, map[string]any{"revision": plan.Revision}), 409)
	requestRuntime(t, handler, "POST", endpoint+"/cancel", "", 200)
	requestRuntime(t, handler, "POST", endpoint+"/confirm", jsonBody(t, map[string]any{"revision": updated.Revision}), 409)
	input.ClientSubmissionID = "no-host"
	awaitChoice := func() {
		t.Helper()
		response := requestRuntime(t, handler, "POST", base+"/plans/draft", jsonBody(t, input), 409)
		var envelope struct {
			Code int `json:"code"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil || envelope.Code != 10012 {
			t.Fatalf("unexpected missing-host response: %s", response.Body.String())
		}
	}
	awaitChoice()
	input.TemporaryHostAgentID = "not-a-member"
	awaitChoice()
	// Editing the uncommitted request can turn it into an explicit, ordered handoff.
	input.TemporaryHostAgentID = ""
	input.EncodedText = "让 @{" + a.ID + ":A} 整理项目能力，再交给 @{" + b.ID + ":B} 核验"
	ordered := send(200)
	if ordered.CreatedByHost || ordered.AutoConfirm || len(ordered.Nodes) != 2 || ordered.Nodes[1].InputFiles[0] != ordered.Nodes[0].OutputFile || ordered.Nodes[1].Task != "核验" {
		t.Fatalf("unexpected ordered handoff %+v", ordered)
	}
	input.SessionID = "old"
	send(409)
}
