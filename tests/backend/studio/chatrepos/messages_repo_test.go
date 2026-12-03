package chatrepos_test

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

func TestConcurrentMessageAppendAllocatesGaplessRoomSequences(t *testing.T) {
	f := newFixture(t)
	var group sync.WaitGroup
	errorsChannel := make(chan error, 100)
	for index := range 100 {
		group.Add(1)
		go func() {
			defer group.Done()
			_, err := f.messages.AppendMessage(t.Context(), chatroom.RoomMessage{RoomID: f.room.ID, SenderKind: "user", ContentMarkdown: fmt.Sprintf("message %d", index)})
			errorsChannel <- err
		}()
	}
	group.Wait()
	close(errorsChannel)
	for err := range errorsChannel {
		must(t, err)
	}
	list, err := f.messages.MessagesAfter(t.Context(), f.room.ID, 0)
	must(t, err)
	if len(list) != 100 {
		t.Fatalf("message count = %d", len(list))
	}
	for index, message := range list {
		if message.Seq != int64(index+1) {
			t.Fatalf("gap or duplicate at %d: %d", index, message.Seq)
		}
	}
	room, err := f.rooms.GetRoom(t.Context(), f.room.ID)
	must(t, err)
	if room.NextSeq != 101 {
		t.Fatalf("next_seq = %d", room.NextSeq)
	}
}

func TestMessageFailureRollsBackSequenceAndCrossRoomSender(t *testing.T) {
	f := newFixture(t)
	first, err := f.messages.AppendMessage(t.Context(), chatroom.RoomMessage{ID: "unique", RoomID: f.room.ID, SenderKind: "user", ContentMarkdown: "one"})
	must(t, err)
	_, err = f.messages.AppendMessage(t.Context(), chatroom.RoomMessage{ID: first.ID, RoomID: f.room.ID, SenderKind: "user"})
	if !errors.Is(err, chatroom.ErrConflict) {
		t.Fatalf("duplicate message = %v", err)
	}
	_, err = f.messages.AppendMessage(t.Context(), chatroom.RoomMessage{RoomID: f.room.ID, SenderKind: "invalid"})
	if !errors.Is(err, chatroom.ErrInvalidArgument) {
		t.Fatalf("invalid sender = %v", err)
	}
	other, err := f.rooms.CreateRoom(t.Context(), chatroom.Room{ProjectID: f.project.ID, Title: "Other"})
	must(t, err)
	_, err = f.messages.AppendMessage(t.Context(), chatroom.RoomMessage{RoomID: other.ID, SenderKind: "agent", SenderAgentID: f.agent.ID})
	if !errors.Is(err, chatroom.ErrNotFound) {
		t.Fatalf("cross-room sender accepted: %v", err)
	}
	next, err := f.messages.AppendMessage(t.Context(), chatroom.RoomMessage{RoomID: f.room.ID, SenderKind: "user"})
	must(t, err)
	if next.Seq != 2 {
		t.Fatalf("failed writes consumed sequence: %d", next.Seq)
	}
}

func TestInvalidRecipientRollsBackWholeSubmission(t *testing.T) {
	f := newFixture(t)
	_, err := f.messages.AppendMessages(t.Context(), []chatroom.RoomMessage{
		{ID: "input", RoomID: f.room.ID, SenderKind: "user", ContentMarkdown: "check"},
		{RoomID: f.room.ID, SenderKind: "agent", SenderAgentID: f.agent.ID, ReplyToMessageID: "input", Status: "queued"},
		{RoomID: f.room.ID, SenderKind: "agent", SenderAgentID: "removed", ReplyToMessageID: "input", Status: "queued"},
	})
	if !errors.Is(err, chatroom.ErrNotFound) {
		t.Fatalf("append with missing member: %v", err)
	}
	rows, err := f.messages.MessagesAfter(t.Context(), f.room.ID, 0)
	must(t, err)
	room, err := f.rooms.GetRoom(t.Context(), f.room.ID)
	must(t, err)
	if len(rows) != 0 || room.NextSeq != 1 {
		t.Fatalf("partial submission persisted: %d rows, next_seq=%d", len(rows), room.NextSeq)
	}
}

func TestMessagesDecodeTraceConflictAndStrictCursor(t *testing.T) {
	f := newFixture(t)
	first, err := f.messages.AppendMessage(t.Context(), chatroom.RoomMessage{RoomID: f.room.ID, SenderKind: "agent", SenderAgentID: f.agent.ID, Status: "streaming"})
	must(t, err)
	first.ContentMarkdown = "answer"
	first.TraceSteps = []agentruntime.NormalizedStreamEvent{{Type: agentruntime.ToolStep, Name: "edit"}}
	first.TouchedFiles = []string{"README.md"}
	first.ConflictAlert = &chatroom.FileConflictAlert{Files: []string{"README.md"}, RoomAgentIDs: []string{f.agent.ID, "peer"}}
	first.Status = "completed"
	first, err = f.messages.UpdateMessage(t.Context(), first)
	must(t, err)
	_, err = f.messages.AppendMessage(t.Context(), chatroom.RoomMessage{RoomID: f.room.ID, SenderKind: "user", ContentMarkdown: "later"})
	must(t, err)
	all, err := f.messages.MessagesAfter(t.Context(), f.room.ID, 0)
	must(t, err)
	if len(all[0].TraceSteps) != 1 || all[0].ConflictAlert == nil || all[0].ConflictAlert.Files[0] != "README.md" || all[0].TouchedFiles[0] != "README.md" {
		t.Fatalf("message JSON lost: %+v", all[0])
	}
	delta, err := f.messages.MessagesAfter(t.Context(), f.room.ID, first.Seq)
	must(t, err)
	if len(delta) != 1 || delta[0].Seq != first.Seq+1 || delta[0].TraceSteps == nil || delta[0].TouchedFiles == nil {
		t.Fatalf("cursor or arrays = %+v", delta)
	}
	_, err = f.messages.MessagesAfter(t.Context(), f.room.ID, -1)
	if !errors.Is(err, chatroom.ErrInvalidArgument) {
		t.Fatalf("negative cursor = %v", err)
	}
}
