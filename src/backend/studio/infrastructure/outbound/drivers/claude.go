package drivers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
)

type ClaudeDriver struct{ config CommandConfig }

func NewClaude(config CommandConfig) (*ClaudeDriver, error) {
	normalized, err := normalizeConfig(config)
	if err != nil {
		return nil, err
	}
	return &ClaudeDriver{normalized}, nil
}
func (*ClaudeDriver) ModelSettingsCatalog(ctx context.Context) (agentruntime.ModelCatalog, error) {
	return agentruntime.ModelCatalog{CustomAllowed: true}, ctx.Err()
}

func (*ClaudeDriver) AgentType() agentruntime.AgentType { return agentruntime.Claude }
func (driver *ClaudeDriver) Describe(ctx context.Context) (agentruntime.CatalogEntry, error) {
	return describeCommand(ctx, driver.config, agentruntime.CatalogEntry{AgentType: agentruntime.Claude, NativeStorageHint: filepath.Join(nativeHome(driver.config, "HOME", ""), ".claude"), InstallHint: "安装 Claude Code CLI 后重新扫描", VisibilityBoundary: "仅从项目目录启动本机 Claude Code；不读取账户或存储凭据。"})
}
func (driver *ClaudeDriver) RunTurn(ctx context.Context, request agentruntime.TurnRequest, emit func(agentruntime.NormalizedStreamEvent) error) error {
	args := []string{"--print", "--verbose", "--output-format", "stream-json"}
	if request.ProviderSessionID != "" {
		args = append(args, "--resume", request.ProviderSessionID)
	}
	if request.NoFileEditHint {
		args = append(args, "--permission-mode", "plan")
	}
	if request.Model != "" {
		args = append(args, "--model", request.Model)
	}
	if request.FastMode || request.ReasoningEffort != "" {
		return errors.New("unsupported Claude turn override")
	}
	return runStructuredTurn(ctx, request, processRequest{config: driver.config, args: args, input: request.Prompt, workingDir: request.WorkingDir}, "~/.claude", parseClaude, emit)
}
func parseClaude(raw json.RawMessage, stream *turnStream) error {
	var frame struct {
		Type, Subtype, Result string
		Session               string   `json:"session_id"`
		Parent                *string  `json:"parent_tool_use_id"`
		StopReason            string   `json:"stop_reason"`
		Errors                []string `json:"errors"`
		Denials               []struct {
			Tool string `json:"tool_name"`
		} `json:"permission_denials"`
		IsError *bool `json:"is_error"`
		Usage   json.RawMessage
		Message struct {
			Content []struct{ Type, Name, Text string }
		}
	}
	if err := json.Unmarshal(raw, &frame); err != nil {
		return err
	}
	if frame.Parent != nil && *frame.Parent != "" {
		return stream.publish(agentruntime.NormalizedStreamEvent{Type: agentruntime.ToolStep, Name: "claude/subagent", CapabilityKind: "runtime", RawJSON: raw})
	}
	if err := stream.acceptSession(frame.Session, raw); err != nil {
		return err
	}
	switch frame.Type {
	case "system":
		if frame.Subtype == "api_retry" {
			return stream.publish(agentruntime.NormalizedStreamEvent{Type: agentruntime.ToolStep, CapabilityKind: "runtime", Name: "retrying", RawJSON: raw})
		}
		if frame.Subtype == "init" {
			stream.initialized = frame.Session != ""
		}
	case "assistant":
		for _, block := range frame.Message.Content {
			switch block.Type {
			case "text":
				if err := stream.publishText("", block.Text, false, raw); err != nil {
					return err
				}
			case "tool_use":
				if err := stream.publish(agentruntime.NormalizedStreamEvent{Type: agentruntime.ToolStep, CapabilityKind: "tool", Name: block.Name, RawJSON: raw}); err != nil {
					return err
				}
			}
		}
	case "result":
		if frame.IsError == nil || frame.Subtype == "success" && (!stream.initialized || frame.Session == "") {
			return fmt.Errorf("%w: Claude result missing init, session_id or is_error", agentruntime.ErrUnconfirmed)
		}
		stream.terminal, stream.terminalRaw = true, raw
		if *frame.IsError || frame.Subtype != "success" {
			message := strings.Join(frame.Errors, ", ")
			if message == "" {
				message = frame.Result
			}
			stream.terminalErr = fmt.Errorf("Claude result %s: %s", frame.Subtype, message)
			switch frame.Subtype {
			case "error_max_turns", "error_max_budget_usd", "error_max_structured_output_retries":
				stream.terminalErr = errors.Join(agentruntime.ErrLimitReached, stream.terminalErr)
			}
			return nil
		}
		if frame.StopReason == "tool_deferred" {
			stream.terminalErr = fmt.Errorf("%w: Claude tool_deferred", agentruntime.ErrAwaitingInput)
			return nil
		}
		for _, denial := range frame.Denials {
			if err := stream.publish(agentruntime.NormalizedStreamEvent{Type: agentruntime.ToolStep, Name: denial.Tool, CapabilityKind: "runtime", Text: "Claude 拒绝工具调用"}); err != nil {
				return err
			}
		}
		stream.finalText = frame.Result
		if len(frame.Usage) > 0 && string(frame.Usage) != "null" {
			if err := stream.publish(agentruntime.NormalizedStreamEvent{Type: agentruntime.RawUsage, UsageKind: "turn_total", RawJSON: raw}); err != nil {
				return err
			}
		}
		stream.terminal, stream.terminalRaw = true, raw
	}
	return nil
}
