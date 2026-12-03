package orchestrator_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

type failBufferedTextStore struct{ application.MessageStore }

func (s failBufferedTextStore) UpdateMessage(ctx context.Context, m chatroom.RoomMessage) (chatroom.RoomMessage, error) {
	if m.Status == "streaming" && m.ContentMarkdown == "first second" {
		return chatroom.RoomMessage{}, errors.New("buffered write failed")
	}
	return s.MessageStore.UpdateMessage(ctx, m)
}

func TestStreamFlushDuringProviderPause(t *testing.T) {
	for _, failure := range []string{"none", "store", "publish"} {
		t.Run(failure, func(t *testing.T) {
			release := make(chan struct{})
			var f *fixture
			driver := &fakeDriver{kind: agentruntime.Codex, run: func(ctx context.Context, _ agentruntime.TurnRequest, emit func(agentruntime.NormalizedStreamEvent) error) error {
				if err := emit(agentruntime.NormalizedStreamEvent{Type: agentruntime.TextDelta, Text: "first", ProviderSessionID: "native"}); err != nil {
					return err
				}
				if failure == "publish" {
					f.events.mu.Lock()
					f.events.failType = "stream.event"
					f.events.mu.Unlock()
				}
				if err := emit(agentruntime.NormalizedStreamEvent{Type: agentruntime.TextDelta, Text: " second"}); err != nil {
					return err
				}
				select {
				case <-release:
					return emit(agentruntime.NormalizedStreamEvent{Type: agentruntime.Completed})
				case <-ctx.Done():
					return ctx.Err()
				}
			}}
			f = prepare(t, driver)
			o := f.o
			if failure == "store" {
				o = instrumentedOrchestrator(t, f, failBufferedTextStore{f.messages}, f.rooms, driver)
			}
			if _, err := o.PostMessage(t.Context(), f.room.ID, application.PostMessageRequest{ContentMarkdown: "stream", MentionAll: true}); err != nil {
				t.Fatal(err)
			}
			if failure == "none" {
				// Keep the provider paused until both the snapshot and its broadcast
				// contain the second chunk. A final flush cannot satisfy this check.
				eventually(t, func() bool {
					for _, e := range f.events.events() {
						if e.Type == "stream.event" && e.StreamEvent != nil && e.StreamEvent.Text == " second" && e.Message.Status == "streaming" {
							m, err := f.messages.MessageByID(t.Context(), f.room.ID, e.Message.ID)
							return err == nil && m.Status == "streaming" && m.ContentMarkdown == "first second"
						}
					}
					return false
				})
				close(release)
			}
			rows := f.finished(t, 1)
			reply := rows[1]
			if reply.ContentMarkdown != "first second" {
				t.Fatalf("lost buffered text: %+v", reply)
			}
			if failure != "none" {
				want := "buffered write failed"
				if failure == "publish" {
					want = "fixture room event unavailable"
				}
				last := reply.TraceSteps[len(reply.TraceSteps)-1]
				if reply.Status != "failed" || last.Type != agentruntime.Failed || !strings.Contains(last.Error, want) {
					t.Fatalf("flush failure missing from terminal result: %+v", reply)
				}
				return
			}
			var text strings.Builder
			for _, step := range reply.TraceSteps {
				if step.Type == agentruntime.TextDelta {
					text.WriteString(step.Text)
				}
			}
			if reply.Status != "completed" || text.String() != "first second" {
				t.Fatalf("duplicate or missing flush: %+v", reply)
			}
		})
	}
}
