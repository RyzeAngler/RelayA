package drivers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
)

type codexEventState struct {
	thread, turn string
	emit         func(agentruntime.NormalizedStreamEvent) error
	text         map[string]string
	usageTotal   json.RawMessage
}

func (s *codexEventState) consume(f rpcFrame) (bool, error) {
	switch f.Method {
	case "turn/started", "turn/completed", "item/started", "item/completed", "item/agentMessage/delta", "item/commandExecution/outputDelta", "item/mcpToolCall/progress", "item/fileChange/outputDelta", "thread/tokenUsage/updated", "error":
	default:
		return false, nil
	}
	var p struct {
		ThreadID, TurnID, ItemID, Delta, Message string
		Error                                    struct{ Message string }
		Turn                                     struct {
			ID, Status string
			Error      *struct{ Message string }
		}
		Item struct {
			Type, ID, Text, Command, Server, Tool string
			Changes                               []struct{ Path string }
		}
		TokenUsage struct{ Last, Total json.RawMessage }
	}
	if err := json.Unmarshal(f.Params, &p); err != nil {
		return false, err
	}
	if p.TurnID == "" {
		p.TurnID = p.Turn.ID
	}
	if p.ThreadID != s.thread || p.TurnID != s.turn {
		return false, nil
	}
	e := agentruntime.NormalizedStreamEvent{ProviderSessionID: s.thread, Name: f.Method}
	switch f.Method {
	case "error":
		// A terminal failure is confirmed by turn/completed.
		e.Type, e.Text = agentruntime.ToolStep, p.Error.Message
	case "turn/completed":
		switch p.Turn.Status {
		case "completed":
			e.Type = agentruntime.Completed
		case "interrupted":
			if err := s.emit(agentruntime.NormalizedStreamEvent{Type: agentruntime.Cancelled, ProviderSessionID: s.thread}); err != nil {
				return true, err
			}
			return true, context.Canceled
		case "failed":
			if p.Turn.Error == nil {
				return true, errors.New("Codex turn failed")
			}
			return true, fmt.Errorf("Codex: %s", p.Turn.Error.Message)
		default:
			return false, fmt.Errorf("Codex turn/completed: unknown status %q", p.Turn.Status)
		}
		return true, s.emit(e)
	case "item/agentMessage/delta":
		s.text[p.ItemID] += p.Delta
		e.Type, e.Text = agentruntime.TextDelta, p.Delta
	case "item/started", "item/completed":
		switch p.Item.Type {
		case "agentMessage":
			if f.Method != "item/completed" {
				return false, nil
			}
			if !strings.HasPrefix(p.Item.Text, s.text[p.Item.ID]) {
				return false, errors.New("Codex final message diverged from streamed text")
			}
			rest := strings.TrimPrefix(p.Item.Text, s.text[p.Item.ID])
			if rest == "" {
				return false, nil
			}
			e.Text, e.Type = rest, agentruntime.TextDelta
		case "userMessage", "reasoning", "contextCompaction":
			return false, nil
		default:
			e.Type, e.CapabilityKind, e.Name = agentruntime.ToolStep, "tool", p.Item.Type
			if p.Item.Command != "" {
				e.Name = p.Item.Command
			}
			if p.Item.Type == "mcpToolCall" {
				e.CapabilityKind, e.Name = "mcp", p.Item.Server+"/"+p.Item.Tool
			}
			for _, c := range p.Item.Changes {
				e.TouchedFiles = append(e.TouchedFiles, c.Path)
			}
			if f.Method == "item/started" {
				e.CapabilityKind = "runtime"
			}
			e.RawJSON = f.Params
		}
	case "thread/tokenUsage/updated":
		if string(p.TokenUsage.Total) == string(s.usageTotal) || len(p.TokenUsage.Last) == 0 {
			return false, nil
		}
		s.usageTotal = p.TokenUsage.Total
		e.Type, e.UsageKind, e.RawJSON = agentruntime.RawUsage, "single_request", p.TokenUsage.Last
	case "turn/started":
		e.Type = agentruntime.ToolStep
		e.RawJSON, _ = json.Marshal(map[string]string{"turn_id": s.turn, "thread_id": s.thread})
	default:
		e.Type, e.Text, e.RawJSON = agentruntime.ToolStep, p.Delta, f.Params
	}
	return false, s.emit(e)
}
