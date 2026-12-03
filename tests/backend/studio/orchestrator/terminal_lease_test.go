package orchestrator_test

import (
	"context"
	"errors"
	"testing"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

func TestNativeViewerCanAttachDuringChatAndPostFollowup(t *testing.T) {
	started := make(chan struct{}, 2)
	driver := &fakeDriver{kind: agentruntime.Codex, run: func(ctx context.Context, _ agentruntime.TurnRequest, emit func(agentruntime.NormalizedStreamEvent) error) error {
		if err := emit(agentruntime.NormalizedStreamEvent{Type: agentruntime.SessionStarted, ProviderSessionID: "native-session"}); err != nil {
			return err
		}
		started <- struct{}{}
		<-ctx.Done()
		return ctx.Err()
	}}
	s := prepare(t, driver)
	ctx := t.Context()
	id := s.agents[0].ID
	if _, _, err := s.o.AcquireTerminal(ctx, id); !errors.Is(err, chatroom.ErrSessionUnbound) {
		t.Fatalf("unbound: %v", err)
	}
	post := application.PostMessageRequest{ContentMarkdown: "initial", MentionAll: true}
	if _, err := s.o.PostMessage(ctx, s.room.ID, post); err != nil {
		t.Fatal(err)
	}
	<-started
	view, release, err := s.o.AcquireTerminal(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if view.Agent.ProviderSessionID != "native-session" || view.Agent.TurnStatus != "running" {
		t.Fatalf("wrong live turn: %+v", view.Agent)
	}
	if err := view.Submit(ctx, "native-client-item", "native followup"); err != nil {
		t.Fatal(err)
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
	agent, err := s.rooms.GetRoomAgent(ctx, id)
	if err != nil || agent.TurnStatus != "running" {
		t.Fatalf("detaching interrupted turn: %+v %v", agent, err)
	}
	if err := s.o.CancelAgent(ctx, id); err != nil {
		t.Fatal(err)
	}
	s.finished(t, 2)
}
