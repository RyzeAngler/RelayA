package drivers

import (
	"encoding/json"
	"testing"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
)

func TestSharedCodexOnlyPublishesCurrentTurnAndDeduplicatesFinalText(t *testing.T) {
	var events []agentruntime.NormalizedStreamEvent
	state := codexEventState{thread: "t", turn: "current", text: map[string]string{}, emit: func(e agentruntime.NormalizedStreamEvent) error { events = append(events, e); return nil }}
	for _, frame := range []rpcFrame{
		{Method: "item/agentMessage/delta", Params: json.RawMessage(`{"threadId":"other","turnId":"current","itemId":"m","delta":"wrong thread"}`)},
		{Method: "item/agentMessage/delta", Params: json.RawMessage(`{"threadId":"t","turnId":"stale","itemId":"m","delta":"previous turn"}`)},
		{Method: "item/agentMessage/delta", Params: json.RawMessage(`{"threadId":"t","turnId":"current","itemId":"m","delta":"hello"}`)},
		{Method: "item/completed", Params: json.RawMessage(`{"threadId":"t","turnId":"current","item":{"type":"agentMessage","id":"m","text":"hello world"}}`)},
	} {
		terminal, err := state.consume(frame)
		if err != nil || terminal {
			t.Fatalf("premature termination: %v %v", terminal, err)
		}
	}
	if len(events) != 2 || events[0].Text != "hello" || events[1].Text != " world" {
		t.Fatalf("incorrect event attribution or duplicate text: %+v", events)
	}
	stop, err := state.consume(rpcFrame{Method: "turn/completed", Params: json.RawMessage(`{"threadId":"t","turn":{"id":"current","status":"failed","error":{"message":"backend failed"}}}`)})
	if !stop || err == nil || len(events) != 2 {
		t.Fatalf("failed turn reported completion: %v %v %+v", stop, err, events)
	}
}
