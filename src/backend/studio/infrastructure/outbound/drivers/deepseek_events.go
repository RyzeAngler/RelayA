package drivers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
)

type deepseekTurnState struct {
	sessionID, storageHint       string
	announced, inTurn, completed bool
	terminalError                error
	terminalRaw                  json.RawMessage
	children                     map[string]bool
	inbox                        map[string][]string
	claimed                      []string
	turns                        int
	nativeTurn                   int
	finalText                    string
	receipt                      string
	lastSequence                 int
	lastEvent                    json.RawMessage
	emit                         func(agentruntime.NormalizedStreamEvent) error
}

func (s *deepseekTurnState) announce() error {
	if s.announced {
		return nil
	}
	s.announced = true
	return s.emit(agentruntime.NormalizedStreamEvent{Type: agentruntime.SessionStarted, ProviderSessionID: s.sessionID, NativeStorageHint: s.storageHint})
}

func (s *deepseekTurnState) consume(frame deepseekFrame, raw json.RawMessage) error {
	if !s.inTurn {
		return nil
	}
	if frame.Method == "subagent.started" {
		var params struct{ ParentSessionID, ChildSessionID string }
		if err := json.Unmarshal(frame.Params, &params); err != nil {
			return err
		}
		if params.ParentSessionID == s.sessionID || s.children[params.ParentSessionID] {
			s.children[params.ChildSessionID] = true
		}
	}
	if frame.Method != "session.event" {
		return nil
	}
	var params struct {
		SessionID string `json:"sessionId"`
		Event     struct {
			Type string          `json:"type"`
			Seq  int             `json:"seq"`
			Data json.RawMessage `json:"data"`
		} `json:"event"`
	}
	if err := json.Unmarshal(frame.Params, &params); err != nil {
		return fmt.Errorf("decode deepseek event: %w", err)
	}
	if params.SessionID != s.sessionID && !s.children[params.SessionID] {
		return nil
	}
	root := params.SessionID == s.sessionID
	if root && params.Event.Seq > 0 {
		if params.Event.Seq == s.lastSequence && string(s.lastEvent) == string(raw) {
			return nil
		}
		if params.Event.Seq <= s.lastSequence {
			return fmt.Errorf("%w: out-of-order DeepSeek event", agentruntime.ErrUnconfirmed)
		}
		s.lastSequence, s.lastEvent = params.Event.Seq, raw
	}
	if err := s.announce(); err != nil {
		return err
	}
	event := agentruntime.NormalizedStreamEvent{Type: agentruntime.ToolStep, ProviderSessionID: s.sessionID, Name: params.Event.Type, CapabilityKind: "runtime", RawJSON: raw}
	switch params.Event.Type {
	case "agent/inbox/spliced":
		if root {
			if err := s.splice(params.Event.Data); err != nil {
				return err
			}
		}
	case "turn/start":
		if root {
			var start struct{ Turn int }
			if err := json.Unmarshal(params.Event.Data, &start); err != nil {
				return err
			}
			s.nativeTurn = start.Turn
			s.turns++
			if s.turns > 1 {
				return fmt.Errorf("%w: multiple native turns during one DeepSeek submission", agentruntime.ErrUnconfirmed)
			}
		}
	case "assistant/message":
		return s.assistantMessage(params.Event.Data, event, root && s.turns == 1 && s.terminalRaw == nil)
	case "tool/call":
		var call struct{ Name, Arguments string }
		if err := json.Unmarshal(params.Event.Data, &call); err != nil {
			return err
		}
		event.Name, event.CapabilityKind = call.Name, deepseekCapability(call.Name)
		event.TouchedFiles = deepseekTouchedFiles(call.Name, call.Arguments)
	case "turn/end":
		if params.SessionID == s.sessionID {
			s.recordTerminal(params.Event.Data, raw)
		}
	}
	return s.emit(event)
}

func (s *deepseekTurnState) assistantMessage(data json.RawMessage, event agentruntime.NormalizedStreamEvent, primary bool) error {
	var message struct {
		Message struct {
			Content []struct{ Type, Text string } `json:"content"`
		} `json:"message"`
		Usage json.RawMessage `json:"usage"`
	}
	if err := json.Unmarshal(data, &message); err != nil {
		return err
	}
	var latest strings.Builder
	for _, block := range message.Message.Content {
		if primary && block.Type == "text" && block.Text != "" {
			latest.WriteString(block.Text)
			text := event
			text.Type, text.Text = agentruntime.TextDelta, block.Text
			if err := s.emit(text); err != nil {
				return err
			}
		}
	}
	if primary {
		s.finalText = latest.String()
	}
	if len(message.Usage) > 0 && string(message.Usage) != "null" {
		event.Type, event.UsageKind = agentruntime.RawUsage, "single_request"
		return s.emit(event)
	}
	return nil
}

func (s *deepseekTurnState) recordTerminal(data, raw json.RawMessage) {
	var terminal struct {
		Turn   int
		Reason struct {
			Reason struct{ Kind, Reason string }
			Kind   string
			Error  struct{ Code, Message string }
		}
	}
	if err := json.Unmarshal(data, &terminal); err != nil {
		s.terminalError = err
		return
	}
	if s.terminalRaw != nil || s.turns != 1 || terminal.Turn != s.nativeTurn {
		s.completed = false
		s.terminalError = fmt.Errorf("%w: conflicting DeepSeek turn/end", agentruntime.ErrUnconfirmed)
		return
	}
	s.terminalRaw = raw
	s.completed = terminal.Reason.Kind == "completed"
	if s.completed {
		s.terminalError = nil
		return
	}
	if terminal.Reason.Kind == "error" {
		s.terminalError = fmt.Errorf("deepseek turn failed (%s): %s", terminal.Reason.Error.Code, terminal.Reason.Error.Message)
		return
	}
	switch terminal.Reason.Kind {
	case "aborted":
		if terminal.Reason.Reason.Kind == "user" {
			s.terminalError = context.Canceled
		} else {
			s.terminalError = fmt.Errorf("%w: DeepSeek aborted (%s %s)", agentruntime.ErrInterrupted, terminal.Reason.Reason.Kind, terminal.Reason.Reason.Reason)
		}
	case "interrupted", "forked":
		s.terminalError = fmt.Errorf("%w: DeepSeek %s", agentruntime.ErrInterrupted, terminal.Reason.Kind)
	case "blocked":
		s.terminalError = fmt.Errorf("%w: DeepSeek blocked", agentruntime.ErrAwaitingInput)
	case "max-tokens":
		s.terminalError = fmt.Errorf("%w: DeepSeek max-tokens", agentruntime.ErrLimitReached)
	default:
		s.terminalError = fmt.Errorf("%w: deepseek turn ended with %q", agentruntime.ErrUnconfirmed, terminal.Reason.Kind)
	}
}

func deepseekCapability(name string) string {
	if strings.HasPrefix(name, "mcp") {
		return "mcp"
	}
	if strings.Contains(name, "skill") {
		return "skill"
	}
	return "tool"
}

func deepseekTouchedFiles(name, arguments string) []string {
	if name != "write" && name != "edit" && name != "str_replace_editor" {
		return nil
	}
	var args map[string]json.RawMessage
	if err := json.Unmarshal([]byte(arguments), &args); err != nil {
		return nil
	}
	for _, key := range []string{"path", "file_path", "filePath"} {
		var path string
		if json.Unmarshal(args[key], &path) == nil && path != "" {
			return []string{path}
		}
	}
	return nil
}

// Reconstruct the two SDK inboxes from their durable splices. Only removal
// by the active turn proves a prompt was consumed; enqueue alone does not.
func (s *deepseekTurnState) splice(data json.RawMessage) error {
	var event struct {
		Target, Outcome     string
		Start, RemovedCount int
		Inserted            []struct{ ID string }
	}
	if err := json.Unmarshal(data, &event); err != nil {
		return err
	}
	if s.inbox == nil {
		s.inbox = map[string][]string{}
	}
	if event.Target != "next-turn" && event.Target != "next-step" {
		return errors.Join(agentruntime.ErrUnconfirmed, errors.New("unknown DeepSeek inbox"))
	}
	queue := s.inbox[event.Target]
	if event.Start < 0 || event.Start > len(queue) || event.RemovedCount < 0 || event.RemovedCount > len(queue)-event.Start {
		return fmt.Errorf("%w: DeepSeek inbox baseline is unavailable", agentruntime.ErrUnconfirmed)
	}
	end := event.Start + event.RemovedCount
	if s.turns == 1 && s.terminalRaw == nil && event.Outcome != "canceled" && len(event.Inserted) == 0 {
		s.claimed = append(s.claimed, queue[event.Start:end]...)
	}
	ids := make([]string, 0, len(event.Inserted))
	for _, m := range event.Inserted {
		if m.ID == "" {
			return fmt.Errorf("%w: DeepSeek inbox message has no ID", agentruntime.ErrUnconfirmed)
		}
		ids = append(ids, m.ID)
	}
	s.inbox[event.Target] = slices.Replace(queue, event.Start, end, ids...)
	return nil
}
