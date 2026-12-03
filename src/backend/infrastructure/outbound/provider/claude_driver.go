package provider

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/suxuan/suxuan/src/backend/application"
	"github.com/suxuan/suxuan/src/backend/domain/agent"
	"github.com/suxuan/suxuan/src/backend/domain/identity"
)

// ClaudeDriver adapts the Claude Code CLI stream-json execution protocol.
type ClaudeDriver struct{}

func (ClaudeDriver) Provider() agent.Provider { return agent.ProviderClaudeCode }

func (ClaudeDriver) ExternalType() string { return agent.ProviderClaudeCode.ExternalType() }

func (ClaudeDriver) DefaultCommand() string { return "claude" }

func (ClaudeDriver) Capabilities() agent.Capabilities {
	return agent.Capabilities{Start: true, Resume: true, Cancel: true, StreamEvents: true}
}

func (ClaudeDriver) StartInvocation(_ application.ExecutionJob, sessionID identity.SessionID) Invocation {
	providerSessionID := string(sessionID)
	args := []string{"-p", "--verbose", "--output-format", "stream-json", "--session-id", providerSessionID}
	return Invocation{ProviderSessionID: providerSessionID, Args: args}
}

func (ClaudeDriver) ResumeInvocation(_ application.ExecutionJob, session agent.Session) Invocation {
	args := []string{"-p", "--verbose", "--output-format", "stream-json", "--resume", session.ProviderSessionID}
	return Invocation{ProviderSessionID: session.ProviderSessionID, Args: args}
}

func (ClaudeDriver) ParseLine(line []byte) ParsedLine {
	var value struct {
		Type      string          `json:"type"`
		Subtype   string          `json:"subtype"`
		SessionID string          `json:"session_id"`
		Result    string          `json:"result"`
		IsError   bool            `json:"is_error"`
		Message   json.RawMessage `json:"message"`
		Errors    []string        `json:"errors"`
	}
	if err := json.Unmarshal(line, &value); err != nil {
		return ParsedLine{ErrorCode: "PROVIDER_STREAM_PROTOCOL_ERROR", Error: fmt.Sprintf("provider emitted invalid JSONL: %v", err)}
	}
	parsed := ParsedLine{ProviderSessionID: value.SessionID}
	switch value.Type {
	case "system":
		parsed.Progress = value.Subtype
	case "assistant":
		parsed.Progress = claudeMessageText(value.Message)
	case "result":
		parsed.Terminal = true
		if value.IsError || value.Subtype == "error" {
			parsed.ErrorCode = "CLAUDE_FAILED"
			parsed.Error = strings.TrimSpace(value.Result)
			if parsed.Error == "" {
				parsed.Error = strings.Join(value.Errors, "; ")
			}
		} else {
			parsed.FinalOutput = value.Result
		}
	}
	return parsed
}

func claudeMessageText(raw json.RawMessage) string {
	var message struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &message) != nil {
		return ""
	}
	parts := make([]string, 0, len(message.Content))
	for _, content := range message.Content {
		if content.Type == "text" && strings.TrimSpace(content.Text) != "" {
			parts = append(parts, strings.TrimSpace(content.Text))
		}
	}
	return strings.Join(parts, "\n")
}

var _ Driver = ClaudeDriver{}
