package drivers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
)

func TestNativeResultFrames(t *testing.T) {
	tests := []struct {
		name, body, final string
		expected          error
	}{
		{"claude/final", `{"type":"result","subtype":"success","is_error":false,"session_id":"s","result":"only final"}`, "only final", nil},
		{"claude/deferred", `{"type":"result","subtype":"success","is_error":false,"session_id":"s","stop_reason":"tool_deferred"}`, "", agentruntime.ErrAwaitingInput},
		{"claude/limit", `{"type":"result","subtype":"error_max_turns","is_error":true,"session_id":"s","errors":["reached 3"]}`, "", agentruntime.ErrLimitReached},
		{"claude/incomplete", `{"type":"result","subtype":"success","session_id":"s","result":"ignored"}`, "", agentruntime.ErrUnconfirmed},
		{"agy/cancel", `{"event":"result","result":{"status":"CANCELED"}}`, "", context.Canceled},
		{"agy/interrupted", `{"event":"result","result":{"status":"INTERRUPTED"}}`, "", agentruntime.ErrInterrupted},
		{"agy/wait", `{"event":"result","result":{"status":"WAITING"}}`, "", agentruntime.ErrAwaitingInput},
		{"agy/running", `{"event":"result","result":{"status":"RUNNING"}}`, "", agentruntime.ErrUnconfirmed},
		{"agy/unknown", `{"event":"result","result":{"status":"FUTURE"}}`, "", agentruntime.ErrUnconfirmed},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := turnStream{texts: map[string]string{}, emit: func(agentruntime.NormalizedStreamEvent) error { return nil }}
			parse, init := parseAntigravity, `{"event":"init","conversation_id":"s"}`
			if strings.HasPrefix(tc.name, "claude") {
				parse, init = parseClaude, `{"type":"system","subtype":"init","session_id":"s"}`
			}
			if err := parse([]byte(init), &s); err != nil {
				t.Fatal(err)
			}
			err := errors.Join(parse([]byte(tc.body), &s), s.terminalErr)
			if !errors.Is(err, tc.expected) || s.finalText != tc.final {
				t.Fatalf("final=%q, err=%v", s.finalText, err)
			}
			if tc.expected == nil && !s.terminal {
				t.Fatal("native success had no terminal")
			}
			if tc.name == "claude/limit" && !strings.Contains(err.Error(), "reached 3") {
				t.Fatal("lost native errors array")
			}
		})
	}
}

func TestCodexRecoversOnlyMatchingTerminalTurn(t *testing.T) {
	record := json.RawMessage(`{"thread":{"id":"t","turns":[{"id":"previous","status":"completed","items":[{"type":"userMessage","clientId":"old"}]},{"id":"current","status":"completed","items":[{"type":"userMessage","clientId":"submission"},{"type":"agentMessage","phase":"commentary","text":"progress"},{"type":"agentMessage","phase":"final_answer","text":"handoff"}]}]}}`)
	for _, tc := range []struct {
		turn, sub string
		ok        bool
	}{{"current", "", true}, {"", "submission", true}, {"", "missing", false}, {"other", "submission", false}, {"", "", false}} {
		var result agentruntime.NormalizedStreamEvent
		s := codexEventState{thread: "t", turn: tc.turn, emit: func(e agentruntime.NormalizedStreamEvent) error { result = e; return nil }}
		err := s.recoverRecord(record, tc.sub, io.EOF)
		if tc.ok {
			if err != nil || result.Type != agentruntime.Completed || result.FinalText != "handoff" {
				t.Fatalf("%+v: %v %v", tc, result, err)
			}
		} else if !errors.Is(err, agentruntime.ErrUnconfirmed) || result.Type != "" {
			t.Fatalf("unattributed turn completed: %v %v", result, err)
		}
	}
}

func TestCodexPhaseAndItemSnapshots(t *testing.T) {
	var events []agentruntime.NormalizedStreamEvent
	s := codexEventState{thread: "t", turn: "u", text: map[string]string{}, emit: func(e agentruntime.NormalizedStreamEvent) error { events = append(events, e); return nil }}
	for _, phase := range []string{"commentary", "future", "final_answer"} {
		for _, method := range []string{"item/started", "item/completed"} {
			_, err := s.consume(rpcFrame{Method: method, Params: json.RawMessage(fmt.Sprintf(`{"threadId":"t","turnId":"u","item":{"id":"%s","type":"agentMessage","phase":"%s","text":"%s body"}}`, phase, phase, phase))})
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	done, err := s.consume(rpcFrame{Method: "turn/completed", Params: json.RawMessage(`{"threadId":"t","turn":{"id":"u","status":"completed"}}`)})
	if err != nil || !done || len(events) != 4 || events[0].Phase != "commentary" || events[1].Phase != "unknown" || events[3].FinalText != "final_answer body" {
		t.Fatalf("events=%+v error=%v", events, err)
	}
}

func TestDeepSeekHumanResponsesExpireWithNativeOwner(t *testing.T) {
	var wire bytes.Buffer
	var pending application.NativeInteractions
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	p := newDeepseekPeer(strings.NewReader(""), &wire, &deepseekTurnState{sessionID: "s", inTurn: true, emit: func(e agentruntime.NormalizedStreamEvent) error {
		if e.Type != agentruntime.WaitingForInput {
			t.Errorf("pending event=%+v", e)
		}
		return nil
	}})
	p.responses = deepseekResponses{ctx: ctx, interact: pending.Request("room", "agent"), stop: cancel, pending: make(map[string]*deepseekInteraction)}
	frame := deepseekFrame{ID: json.RawMessage("42"), Method: "approval/request", Params: json.RawMessage(`{"sessionId":"s","toolName":"write","reason":"edit README"}`)}
	if err := p.serverRequest(frame); err != nil {
		t.Fatal(err)
	}
	requests := pending.Pending("room")
	if len(requests) != 1 || requests[0].Kind != "approval" || !strings.Contains(requests[0].Title, "README") {
		t.Fatalf("lost approval: %v", requests)
	}
	id := requests[0].ID
	answer := agentruntime.InteractionAnswer{Outcome: "allowed-once"}
	if pending.Answer("other", id, answer) == nil || pending.Answer("room", id, agentruntime.InteractionAnswer{Outcome: "always"}) == nil {
		t.Fatal("wrong room or widened permission accepted")
	}
	if err := pending.Answer("room", id, answer); err != nil {
		t.Fatal(err)
	}
	p.responses.writers.Wait()
	if !strings.Contains(wire.String(), `"outcome":"allowed-once"`) || pending.Answer("room", id, answer) == nil {
		t.Fatal("approval was lost or reusable")
	}
	frame.ID = json.RawMessage("43")
	frame.Method = "user-question/ask"
	frame.Params = json.RawMessage(`{"sessionId":"s","requestId":"q","questions":[{"id":"i","question":"which?"}]}`)
	if err := p.serverRequest(frame); err != nil {
		t.Fatal(err)
	}
	id = pending.Pending("room")[0].ID
	if err := p.handleNotification(deepseekFrame{Method: "user-question.cancelled", Params: json.RawMessage(`{"sessionId":"s","requestId":"q"}`)}, nil); err != nil {
		t.Fatal(err)
	}
	p.responses.writers.Wait()
	if len(pending.Pending("room")) != 0 || pending.Answer("room", id, agentruntime.InteractionAnswer{Outcome: "cancelled"}) == nil || strings.Contains(wire.String(), `"id":43`) {
		t.Fatal("withdrawn question accepted a late answer")
	}
	frame.ID = json.RawMessage("44")
	if err := p.serverRequest(frame); err != nil {
		t.Fatal(err)
	}
	id = pending.Pending("room")[0].ID
	answer = agentruntime.InteractionAnswer{Answers: []agentruntime.QuestionAnswer{{ID: "i", Selected: []string{}, Custom: "version B"}}}
	if err := pending.Answer("room", id, answer); err != nil {
		t.Fatal(err)
	}
	p.responses.writers.Wait()
	if !strings.Contains(wire.String(), `"custom":"version B"`) {
		t.Fatal("structured answer did not reach the SDK")
	}
}

func TestNativeTerminationAfterStudioCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	agy := turnStream{initialized: true, texts: map[string]string{}, emit: func(agentruntime.NormalizedStreamEvent) error { return nil }}
	raw := json.RawMessage(`{"event":"result","result":{"status":"ERROR","error":"interrupted"}}`)
	if err := parseAntigravity(raw, &agy); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(agy.nativeError(t.Context()), agentruntime.ErrInterrupted) || agy.nativeError(ctx) != context.Canceled {
		t.Fatal("agy did not distinguish native interrupt from Studio cancellation")
	}
	agy.terminalErr = errors.New("provider authentication failed")
	if agy.nativeError(ctx) != agy.terminalErr {
		t.Fatal("cancellation hid a concurrent provider failure")
	}
	dsh := deepseekTurnState{receipt: "current", claimed: []string{"current"}}
	if !errors.Is(dsh.waitResult(t.Context()), agentruntime.ErrUnconfirmed) || dsh.waitResult(ctx) != context.Canceled {
		t.Fatal("dsh idle after termination did not respect caller intent")
	}
	dsh.terminalError = errors.New("SDK failure")
	if dsh.waitResult(ctx) != dsh.terminalError {
		t.Fatal("cancellation hid a native failure")
	}
}
