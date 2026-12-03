package orchestrator_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

func TestLatePeerReplyAppearsInRoomWithoutBeingAddedToAnotherAgentsPrompt(t *testing.T) {
	slowStarted := make(chan struct{})
	releaseSlow := make(chan struct{})
	slow := &fakeDriver{kind: agentruntime.Codex, run: func(ctx context.Context, _ agentruntime.TurnRequest, emit func(agentruntime.NormalizedStreamEvent) error) error {
		if err := emit(agentruntime.NormalizedStreamEvent{Type: agentruntime.SessionStarted, ProviderSessionID: "slow-session"}); err != nil {
			return err
		}
		close(slowStarted)
		select {
		case <-releaseSlow:
		case <-ctx.Done():
			return ctx.Err()
		}
		return emitAll(emit, agentruntime.NormalizedStreamEvent{Type: agentruntime.TextDelta, Text: "late-peer-answer"}, agentruntime.NormalizedStreamEvent{Type: agentruntime.Completed})
	}}
	var requestsMu sync.Mutex
	requests := []agentruntime.TurnRequest{}
	fast := &fakeDriver{kind: agentruntime.Antigravity, run: func(_ context.Context, request agentruntime.TurnRequest, emit func(agentruntime.NormalizedStreamEvent) error) error {
		requestsMu.Lock()
		requests = append(requests, request)
		requestsMu.Unlock()
		return emitAll(emit, agentruntime.NormalizedStreamEvent{Type: agentruntime.SessionStarted, ProviderSessionID: "fast-session"}, agentruntime.NormalizedStreamEvent{Type: agentruntime.TextDelta, Text: "fast-own-response"}, agentruntime.NormalizedStreamEvent{Type: agentruntime.Completed})
	}}
	f := prepare(t, slow, fast)
	if _, err := f.o.PostMessage(context.Background(), f.room.ID, application.PostMessageRequest{ContentMarkdown: "parallel round", MentionAll: true}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-slowStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("slow agent did not start")
	}
	f.finished(t, 1)
	var placeholder chatroom.RoomMessage
	messages, err := f.messages.MessagesAfter(context.Background(), f.room.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, message := range messages {
		if message.SenderAgentID == f.agents[0].ID {
			placeholder = message
		}
	}
	second, err := f.o.PostMessage(context.Background(), f.room.ID, application.PostMessageRequest{ContentMarkdown: "second request", AgentIDs: []string{f.agents[1].ID}})
	if err != nil {
		t.Fatal(err)
	}
	f.finished(t, 2)
	if second.Seq <= placeholder.Seq {
		t.Fatal("fixture did not advance cursor beyond streaming placeholder")
	}
	close(releaseSlow)
	messages = f.finished(t, 3)
	var terminal chatroom.RoomMessage
	for _, message := range messages {
		if message.ID == placeholder.ID {
			terminal = message
		}
	}
	if terminal.Seq <= second.Seq || terminal.Status != "completed" {
		t.Fatalf("late peer retained stale sequence: placeholder=%d cursor=%d terminal=%+v", placeholder.Seq, second.Seq, terminal)
	}
	if _, err := f.o.PostMessage(context.Background(), f.room.ID, application.PostMessageRequest{ContentMarkdown: "third request", AgentIDs: []string{f.agents[1].ID}}); err != nil {
		t.Fatal(err)
	}
	f.finished(t, 4)
	requestsMu.Lock()
	defer requestsMu.Unlock()
	if len(requests) != 3 {
		t.Fatalf("lost fast request: %d", len(requests))
	}
	if requests[2].Prompt != "third request" {
		t.Fatalf("room history altered the third prompt: %q", requests[2].Prompt)
	}
	found := false
	for _, event := range f.events.events() {
		if event.Type == "message.updated" && event.Message != nil && event.Message.ID == terminal.ID && event.Message.Seq == terminal.Seq {
			found = true
		}
	}
	if !found {
		t.Fatal("SSE did not broadcast the new committed sequence")
	}
}
