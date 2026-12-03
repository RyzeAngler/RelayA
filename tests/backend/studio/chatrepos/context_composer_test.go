package chatrepos_test

import (
	"context"
	"strings"
	"testing"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

func assertContains(t *testing.T, value string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if !strings.Contains(value, part) {
			t.Fatalf("context missing %q: %s", part, value)
		}
	}
}
func assertNotContains(t *testing.T, value string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if strings.Contains(value, part) {
			t.Fatalf("context repeated/exposed %q: %s", part, value)
		}
	}
}

func TestContextComposerIncludesConsensusDeltaAndParallelButNotOwnOrFutureMessages(t *testing.T) {
	f := newFixture(t)
	first, err := f.messages.AppendMessage(t.Context(), chatroom.RoomMessage{RoomID: f.room.ID, SenderKind: "user", ContentMarkdown: "OLD_ALREADY_SYNCED"})
	must(t, err)
	agent := f.agent
	agent.ProviderSessionID = "fixed"
	agent.LastSyncedSeq = first.Seq
	must(t, f.rooms.UpdateRoomAgent(t.Context(), agent))
	_, err = f.messages.AppendMessage(t.Context(), chatroom.RoomMessage{RoomID: f.room.ID, SenderKind: "user", ContentMarkdown: "HISTORY_USER"})
	must(t, err)
	trigger, err := f.messages.AppendMessage(t.Context(), chatroom.RoomMessage{RoomID: f.room.ID, SenderKind: "user", ContentMarkdown: "CURRENT_TRIGGER"})
	must(t, err)
	own, err := f.messages.AppendMessage(t.Context(), chatroom.RoomMessage{RoomID: f.room.ID, SenderKind: "agent", SenderAgentID: f.agent.ID, ContentMarkdown: "OWN_NATIVE_ANSWER"})
	must(t, err)
	_, err = f.messages.AppendMessage(t.Context(), chatroom.RoomMessage{RoomID: f.room.ID, SenderKind: "user", ContentMarkdown: "FUTURE_QUEUED_TRIGGER"})
	must(t, err)
	other, err := f.rooms.CreateRoomAgent(t.Context(), chatroom.RoomAgent{RoomID: f.room.ID, AgentType: agentruntime.Antigravity, DisplayName: "Peer Agent"})
	must(t, err)
	other.TurnStatus = "running"
	must(t, f.rooms.UpdateRoomAgent(t.Context(), other))
	_, err = f.consensus.SaveConsensus(t.Context(), chatroom.ConsensusItem{ProjectID: f.project.ID, Category: "constraint", Title: "CONSTRAINT_TITLE", Content: "CONSTRAINT_BODY", Pinned: true})
	must(t, err)
	composer, err := application.NewContextComposer(f.projects, f.rooms, f.messages, f.consensus, f.rollovers)
	must(t, err)
	composed, err := composer.ComposeThrough(t.Context(), agent.ID, trigger.Seq)
	must(t, err)
	if composed.CutoffSeq != trigger.Seq {
		t.Fatalf("trigger cursor advanced to future message: %d", composed.CutoffSeq)
	}
	assertContains(t, composed.Prompt, "CURRENT_TRIGGER", "CONSTRAINT_TITLE", "CONSTRAINT_BODY", "Peer Agent")
	assertNotContains(t, composed.Prompt, "OLD_ALREADY_SYNCED", "OWN_NATIVE_ANSWER", "FUTURE_QUEUED_TRIGGER")
	if strings.Count(composed.Prompt, "CURRENT_TRIGGER") != 1 || !strings.HasSuffix(composed.Prompt, "本轮输入：\nCURRENT_TRIGGER\n") {
		t.Fatalf("current input was repeated or lost: %q", composed.Prompt)
	}
	assertContains(t, composed.Prompt, "[2][user:]\nHISTORY_USER")
	assertNotContains(t, composed.Prompt, "[3][user:]", "项目目录：", "聊天室：", "项目：")
	if strings.Index(composed.Prompt, "新增发言（") > strings.Index(composed.Prompt, "并行协作知情：") {
		t.Fatal("parallel notice escaped the new-message section")
	}
	withoutCurrent, err := composer.ComposeThrough(t.Context(), agent.ID, own.Seq)
	must(t, err)
	if !strings.HasSuffix(withoutCurrent.Prompt, "本轮输入：\n") {
		t.Fatalf("old user was invented as current input: %q", withoutCurrent.Prompt)
	}
	assertContains(t, withoutCurrent.Prompt, "[3][user:]\nCURRENT_TRIGGER")
	all, err := composer.Compose(t.Context(), agent.ID)
	must(t, err)
	assertContains(t, all.Prompt, "FUTURE_QUEUED_TRIGGER")
	assertNotContains(t, all.Prompt, "OWN_NATIVE_ANSWER")
	if !strings.HasSuffix(all.Prompt, "本轮输入：\nFUTURE_QUEUED_TRIGGER\n") || strings.Count(all.Prompt, "FUTURE_QUEUED_TRIGGER") != 1 {
		t.Fatalf("Compose did not select latest user once: %q", all.Prompt)
	}
}

func TestLateStreamingMessageCommitsAfterRolloverCutoffAndRemainsVisible(t *testing.T) {
	f := newFixture(t)
	appendHistory(t, f, 49)
	peer, err := f.rooms.CreateRoomAgent(t.Context(), chatroom.RoomAgent{RoomID: f.room.ID, AgentType: agentruntime.Antigravity, DisplayName: "Slow peer"})
	must(t, err)
	streaming, err := f.messages.AppendMessage(t.Context(), chatroom.RoomMessage{RoomID: f.room.ID, SenderKind: "agent", SenderAgentID: peer.ID, Status: "streaming", ContentMarkdown: "UNCOMMITTED_PARTIAL"})
	must(t, err)
	if streaming.Seq != 50 {
		t.Fatalf("placeholder seq=%d", streaming.Seq)
	}
	appendHistory(t, f, 50)
	original := f.agent
	original.ProviderSessionID = "native-before-rollover"
	original.LastSyncedSeq = 49
	must(t, f.rooms.UpdateRoomAgent(t.Context(), original))
	entered, release := make(chan application.SummaryRequest, 1), make(chan struct{})
	service := newSessionService(t, f, summaryFunc(func(ctx context.Context, r application.SummaryRequest) (string, error) {
		entered <- r
		select {
		case <-release:
			return "ROLLOVER_WITHOUT_PARTIAL", nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := service.Start(ctx, f.agent.ID); done <- err }()
	snapshot := <-entered
	if snapshot.CutoffSeq != 100 || len(snapshot.Messages) != 99 {
		t.Fatalf("streaming entered committed snapshot: cutoff=%d count=%d", snapshot.CutoffSeq, len(snapshot.Messages))
	}
	for _, m := range snapshot.Messages {
		if m.Seq == 50 || m.Status == "streaming" {
			t.Fatal("snapshot summarized uncommitted placeholder")
		}
	}
	streaming.ContentMarkdown, streaming.Status = "LATE_PEER_COMMITTED", "completed"
	committed, err := f.messages.UpdateMessage(t.Context(), streaming)
	must(t, err)
	if committed.ID != streaming.ID || committed.Seq != 101 {
		t.Fatalf("terminal did not move same ID past cutoff: %+v", committed)
	}
	_, err = f.messages.AppendMessage(t.Context(), chatroom.RoomMessage{RoomID: f.room.ID, SenderKind: "user", ContentMarkdown: "AFTER_SUMMARY_102"})
	must(t, err)
	close(release)
	must(t, <-done)
	delta, err := f.messages.MessagesAfter(t.Context(), f.room.ID, 100)
	must(t, err)
	if len(delta) != 2 || delta[0].Seq != 101 || delta[1].Seq != 102 {
		t.Fatalf("late peer was missed after rollover: %+v", delta)
	}
	composer, err := application.NewContextComposer(f.projects, f.rooms, f.messages, f.consensus, f.rollovers)
	must(t, err)
	composed, err := composer.Compose(t.Context(), f.agent.ID)
	must(t, err)
	assertContains(t, composed.Prompt, "LATE_PEER_COMMITTED", "AFTER_SUMMARY_102", "ROLLOVER_WITHOUT_PARTIAL")
	assertNotContains(t, composed.Prompt, "UNCOMMITTED_PARTIAL", "history-001")
	if strings.Index(composed.Prompt, "新增发言（") > strings.Index(composed.Prompt, "开启新会话交接摘要") {
		t.Fatal("checkpoint escaped the new-message section")
	}
	// Metadata updates on an already committed message do not allocate a new seq.
	committed.ConflictAlert = &chatroom.FileConflictAlert{Files: []string{"README.md"}, RoomAgentIDs: []string{f.agent.ID, peer.ID}}
	updated, err := f.messages.UpdateMessage(t.Context(), committed)
	must(t, err)
	if updated.Seq != 101 {
		t.Fatalf("terminal annotation consumed another seq: %d", updated.Seq)
	}
}
