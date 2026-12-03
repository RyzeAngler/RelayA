package drivers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"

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
		Session               string `json:"session_id"`
		IsError               bool   `json:"is_error"`
		Usage                 json.RawMessage
		Message               struct {
			Content []struct{ Type, Name, Text string }
		}
	}
	if err := json.Unmarshal(raw, &frame); err != nil {
		return err
	}
	if err := stream.acceptSession(frame.Session, raw); err != nil {
		return err
	}
	switch frame.Type {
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
		if frame.IsError || frame.Subtype != "success" {
			return fmt.Errorf("Claude result %s: %s", frame.Subtype, frame.Result)
		}
		if len(frame.Usage) > 0 && string(frame.Usage) != "null" {
			if err := stream.publish(agentruntime.NormalizedStreamEvent{Type: agentruntime.RawUsage, UsageKind: "turn_total", RawJSON: raw}); err != nil {
				return err
			}
		}
		stream.terminal, stream.terminalRaw = true, raw
	}
	return nil
}
