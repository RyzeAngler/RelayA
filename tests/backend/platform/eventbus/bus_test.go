package eventbus_test

import (
	"testing"
	"time"

	"github.com/relaya/relaya/src/backend/application"
	"github.com/relaya/relaya/src/backend/platform/eventbus"
)

func TestSubscribeResourcesClosesSlowSubscriberForReplay(t *testing.T) {
	bus := eventbus.New()
	_, stream, unsubscribe, expired := bus.SubscribeResources("", 1)
	if expired {
		t.Fatal("new subscription unexpectedly expired")
	}
	defer unsubscribe()

	first := application.ResourceEvent{EventID: "event-1", Type: "task.updated", ResourceType: "task", ResourceID: "task-1", Revision: 1, OccurredAt: time.Unix(1, 0).UTC()}
	second := application.ResourceEvent{EventID: "event-2", Type: "task.updated", ResourceType: "task", ResourceID: "task-1", Revision: 2, OccurredAt: time.Unix(2, 0).UTC()}
	bus.PublishResource(first)
	bus.PublishResource(second)

	if got := <-stream; got != first {
		t.Fatalf("first buffered event = %#v, want %#v", got, first)
	}
	if _, open := <-stream; open {
		t.Fatal("slow subscriber remained open after an event overflow")
	}

	history, replay, replayUnsubscribe, expired := bus.SubscribeResources(first.EventID, 1)
	defer replayUnsubscribe()
	if expired || len(history) != 1 || history[0] != second {
		t.Fatalf("replay history = %#v, expired=%t; want second event", history, expired)
	}
	if replay == nil {
		t.Fatal("replay stream is nil")
	}
}
