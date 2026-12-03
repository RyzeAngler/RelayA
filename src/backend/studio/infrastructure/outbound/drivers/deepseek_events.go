package drivers

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
)

type deepseekTurnState struct {
	sessionID, storageHint       string
	announced, inTurn, completed bool
	terminalError                error
	terminalRaw                  json.RawMessage
	children                     map[string]bool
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
			Data json.RawMessage `json:"data"`
		} `json:"event"`
	}
	if err := json.Unmarshal(frame.Params, &params); err != nil {
		return fmt.Errorf("decode deepseek event: %w", err)
	}
	if params.SessionID != s.sessionID && !s.children[params.SessionID] {
		return nil
	}
	if err := s.announce(); err != nil {
		return err
	}
	event := agentruntime.NormalizedStreamEvent{Type: agentruntime.ToolStep, ProviderSessionID: s.sessionID, Name: params.Event.Type, CapabilityKind: "runtime", RawJSON: raw}
	switch params.Event.Type {
	case "assistant/message":
		return s.assistantMessage(params.Event.Data, event, params.SessionID == s.sessionID)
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
	for _, block := range message.Message.Content {
		if primary && block.Type == "text" && block.Text != "" {
			text := event
			text.Type, text.Text = agentruntime.TextDelta, block.Text
			if err := s.emit(text); err != nil {
				return err
			}
		}
	}
	if len(message.Usage) > 0 && string(message.Usage) != "null" {
		event.Type, event.UsageKind = agentruntime.RawUsage, "single_request"
		return s.emit(event)
	}
	return nil
}

func (s *deepseekTurnState) recordTerminal(data, raw json.RawMessage) {
	var terminal struct {
		Reason struct {
			Kind  string
			Error struct{ Code, Message string }
		}
	}
	if err := json.Unmarshal(data, &terminal); err != nil {
		s.terminalError = err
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
	s.terminalError = fmt.Errorf("deepseek turn ended with %q", terminal.Reason.Kind)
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
