package chatrepos_test

import (
	"errors"
	"testing"

	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/sqlite"
)

func TestPlansCommitSourceOnceAndRejectStaleUpdates(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	plans, err := sqlite.NewPlansRepository(f.db)
	must(t, err)
	source := chatroom.RoomMessage{RoomID: f.room.ID, SenderKind: "user", ContentMarkdown: "Analyze project"}
	draft := chatroom.ExecutionPlan{RoomID: f.room.ID, SessionID: f.room.ActiveSessionID, ClientSubmissionID: "submission", Status: chatroom.PlanStatusDraft, Nodes: []chatroom.PlanNode{
		{ID: "analyze", Title: "Analyze", Role: "analyst", Task: "Inspect source", AgentID: f.agent.ID, Mode: chatroom.ModeReadOnly, OutputFile: "docs/.suxuan/" + f.room.ActiveSessionID + "/analysis.md", Status: chatroom.NodeStatusPending},
	}}
	first, err := plans.CreatePlan(ctx, draft, source, "")
	must(t, err)
	retry, err := plans.CreatePlan(ctx, draft, source, "")
	must(t, err)
	if first.ID != retry.ID || first.SourceMsgID != retry.SourceMsgID || retry.PlanSeq != 1 {
		t.Fatalf("duplicate plan: %+v", retry)
	}
	source.ContentMarkdown = "another request"
	_, err = plans.CreatePlan(ctx, draft, source, "")
	if !errors.Is(err, chatroom.ErrConflict) {
		t.Fatalf("reused submission accepted: %v", err)
	}
	draft.ClientSubmissionID = "second"
	_, err = plans.CreatePlan(ctx, draft, source, "")
	if !errors.Is(err, chatroom.ErrConflict) {
		t.Fatalf("colliding path accepted: %v", err)
	}
	messages, err := f.messages.MessagesAfter(ctx, f.room.ID, 0)
	must(t, err)
	if len(messages) != 1 || messages[0].ID != first.SourceMsgID {
		t.Fatalf("non-atomic source commit: %+v", messages)
	}
	first.Status = chatroom.PlanStatusRunning
	first.Nodes[0].Status = chatroom.NodeStatusRunning
	saved, err := plans.SavePlan(ctx, first)
	must(t, err)
	if saved.Revision != 2 {
		t.Fatalf("revision: %d", saved.Revision)
	}
	_, err = plans.SavePlan(ctx, retry)
	if !errors.Is(err, chatroom.ErrConflict) {
		t.Fatalf("stale revision accepted: %v", err)
	}
	_, err = f.rooms.ResetRoomSession(ctx, f.room.ID, f.room.ActiveSessionID)
	if !errors.Is(err, chatroom.ErrConflict) {
		t.Fatalf("reset running session: %v", err)
	}
	must(t, plans.RecoverInterruptedPlans(ctx))
	recovered, err := plans.PlanBySubmission(ctx, f.room.ID, f.room.ActiveSessionID, "submission")
	must(t, err)
	if recovered.Status != chatroom.PlanStatusPaused || recovered.Nodes[0].Status != chatroom.NodeStatusFailed || recovered.Nodes[0].ErrorText == "" {
		t.Fatalf("invalid recovery: %+v", recovered)
	}
	reset, err := f.rooms.ResetRoomSession(ctx, f.room.ID, f.room.ActiveSessionID)
	must(t, err)
	if reset.ActiveSessionID == f.room.ActiveSessionID {
		t.Fatal("room reset retained its session")
	}
	_, err = plans.SavePlan(ctx, recovered)
	if !errors.Is(err, chatroom.ErrConflict) {
		t.Fatalf("stale callback accepted: %v", err)
	}
	history, err := plans.ListPlans(ctx, f.room.ID, f.room.ActiveSessionID)
	must(t, err)
	if len(history) != 1 || history[0].Status != chatroom.PlanStatusCanceled {
		t.Fatalf("lost session history: %+v", history)
	}
}

func TestTemporaryPlannerMustRemainARoomMemberAtCommit(t *testing.T) {
	f := newFixture(t)
	plans, err := sqlite.NewPlansRepository(f.db)
	must(t, err)
	source := chatroom.RoomMessage{RoomID: f.room.ID, SenderKind: "user", ContentMarkdown: "安排分工"}
	draft := chatroom.ExecutionPlan{RoomID: f.room.ID, SessionID: f.room.ActiveSessionID, ClientSubmissionID: "one-off", Status: chatroom.PlanStatusDraft, CreatedByHost: true, Nodes: []chatroom.PlanNode{
		{ID: "analyze", Title: "Analyze", Role: "analyst", Task: "Inspect source", AgentID: f.agent.ID, Mode: chatroom.ModeReadOnly, OutputFile: "docs/.suxuan/" + f.room.ActiveSessionID + "/analysis.md", Status: chatroom.NodeStatusPending},
	}}
	_, err = plans.CreatePlan(t.Context(), draft, source, "departed-member")
	if !errors.Is(err, chatroom.ErrConflict) {
		t.Fatalf("absent planner accepted: %v", err)
	}
	saved, err := plans.CreatePlan(t.Context(), draft, source, f.agent.ID)
	must(t, err)
	room, err := f.rooms.GetRoom(t.Context(), f.room.ID)
	must(t, err)
	if saved.PlanSeq != 1 || room.HostAgentID != "" || room.HostProviderSessionID != "" {
		t.Fatalf("temporary selection changed room or advanced sequence: %+v %+v", saved, room)
	}
}

func TestHostSessionIsDistinctAndClearedAfterRemoval(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	f.agent.ProviderSessionID = "worker-native"
	must(t, f.rooms.UpdateRoomAgent(ctx, f.agent))
	room, err := f.rooms.UpdateOrchestration(ctx, f.room.ID, f.agent.ID, true, 2)
	must(t, err)
	err = f.rooms.BindHostSession(ctx, room.ID, room.ActiveSessionID, room.HostAgentID, "worker-native")
	if !errors.Is(err, chatroom.ErrConflict) {
		t.Fatalf("host reused worker native session: %v", err)
	}
	must(t, f.rooms.BindHostSession(ctx, room.ID, room.ActiveSessionID, room.HostAgentID, "planner-native"))
	if err := f.rooms.BindHostSession(ctx, room.ID, room.ActiveSessionID, room.HostAgentID, "second-host"); !errors.Is(err, chatroom.ErrConflict) {
		t.Fatalf("host binding replaced without session reset: %v", err)
	}
	f.agent.ProviderSessionID = "planner-native"
	if err := f.rooms.UpdateRoomAgent(ctx, f.agent); !errors.Is(err, chatroom.ErrConflict) {
		t.Fatalf("worker reused planner binding: %v", err)
	}
	worker, err := f.rooms.GetRoomAgent(ctx, f.agent.ID)
	must(t, err)
	if worker.ProviderSessionID != "worker-native" {
		t.Fatal("host changed worker session")
	}
	must(t, f.rooms.DeleteRoomAgent(ctx, worker.ID))
	room, err = f.rooms.GetRoom(ctx, room.ID)
	must(t, err)
	if room.HostAgentID != "" || room.HostProviderSessionID != "" || room.AlwaysUseHost {
		t.Fatalf("dangling host after member removal: %+v", room)
	}
}

func TestRestartBetweenNodeTransitionsLeavesActionablePlan(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	plans, err := sqlite.NewPlansRepository(f.db)
	must(t, err)
	for _, status := range []chatroom.NodeStatus{chatroom.NodeStatusPending, chatroom.NodeStatusCompleted} {
		draft := chatroom.ExecutionPlan{RoomID: f.room.ID, SessionID: f.room.ActiveSessionID, ClientSubmissionID: string(status), Status: chatroom.PlanStatusRunning, Nodes: []chatroom.PlanNode{
			{ID: "analysis", Title: "Inspect", Task: "Analyze", AgentID: f.agent.ID, Role: "analyst", Mode: chatroom.ModeReadOnly, OutputFile: "docs/.suxuan/" + f.room.ActiveSessionID + "/" + string(status) + ".md", Status: status},
		}}
		saved, err := plans.CreatePlan(ctx, draft, chatroom.RoomMessage{RoomID: f.room.ID, SenderKind: "user", ContentMarkdown: "Analyze"}, "")
		must(t, err)
		must(t, plans.RecoverInterruptedPlans(ctx))
		recovered, err := plans.GetPlan(ctx, saved.ID)
		must(t, err)
		switch status {
		case chatroom.NodeStatusPending:
			if recovered.Status != chatroom.PlanStatusPaused || recovered.Nodes[0].Status != chatroom.NodeStatusFailed {
				t.Fatalf("no actionable pending node after restart: %+v", recovered)
			}
		case chatroom.NodeStatusCompleted:
			if recovered.Status != chatroom.PlanStatusCompleted {
				t.Fatalf("completed node left paused: %+v", recovered)
			}
		}
	}
}
