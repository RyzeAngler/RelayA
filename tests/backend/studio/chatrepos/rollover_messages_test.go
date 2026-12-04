package chatrepos_test

import (
	"context"
	"testing"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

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
	service := rolloverService(t, f, summaryFunc(func(ctx context.Context, r application.SummaryRequest) (string, error) {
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
	// Metadata updates on an already committed message do not allocate a new seq.
	committed.ConflictAlert = &chatroom.FileConflictAlert{Files: []string{"README.md"}, RoomAgentIDs: []string{f.agent.ID, peer.ID}}
	updated, err := f.messages.UpdateMessage(t.Context(), committed)
	must(t, err)
	if updated.Seq != 101 {
		t.Fatalf("terminal annotation consumed another seq: %d", updated.Seq)
	}
}
