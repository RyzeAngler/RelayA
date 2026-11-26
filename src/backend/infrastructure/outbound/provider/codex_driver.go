package provider

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/relaya/relaya/src/backend/application"
	"github.com/relaya/relaya/src/backend/domain/agent"
	"github.com/relaya/relaya/src/backend/domain/identity"
)

// CodexDriver adapts the Codex CLI streaming JSON execution protocol.
type CodexDriver struct{}

func (CodexDriver) Provider() agent.Provider { return agent.ProviderCodex }

func (CodexDriver) ExternalType() string { return agent.ProviderCodex.ExternalType() }

func (CodexDriver) DefaultCommand() string { return "codex" }

func (CodexDriver) Capabilities() agent.Capabilities {
	return agent.Capabilities{Start: true, Resume: true, Cancel: true, StreamEvents: true}
}

func (CodexDriver) StartInvocation(job application.ExecutionJob, _ identity.SessionID) Invocation {
	args := []string{"exec", "--skip-git-repo-check", "--json"}
	if job.WorkingDir != "" {
		args = append(args, "-C", job.WorkingDir)
	}
	args = append(args, "-")
	return Invocation{Args: args}
}

func (CodexDriver) ResumeInvocation(_ application.ExecutionJob, session agent.Session) Invocation {
	args := []string{"exec", "resume", "--json", "--skip-git-repo-check", session.ProviderSessionID, "-"}
	return Invocation{ProviderSessionID: session.ProviderSessionID, Args: args}
}

func (CodexDriver) ParseLine(line []byte) ParsedLine {
	var value struct {
		Type     string `json:"type"`
		ThreadID string `json:"thread_id"`
		Message  string `json:"message"`
		Error    struct {
			Message string `json:"message"`
		} `json:"error"`
		Item struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"item"`
	}
	if err := json.Unmarshal(line, &value); err != nil {
		return ParsedLine{ErrorCode: "PROVIDER_STREAM_PROTOCOL_ERROR", Error: fmt.Sprintf("provider emitted invalid JSONL: %v", err)}
	}
	parsed := ParsedLine{ProviderSessionID: value.ThreadID}
	switch value.Type {
	case "thread.started":
		return parsed
	case "turn.completed":
		parsed.Terminal = true
		return parsed
	case "item.completed":
		if value.Item.Type == "agent_message" {
			parsed.FinalOutput = value.Item.Text
		}
		parsed.Progress = value.Item.Type
	case "turn.failed", "error":
		parsed.ErrorCode = "CODEX_FAILED"
		parsed.Error = strings.TrimSpace(value.Error.Message)
		if parsed.Error == "" {
			parsed.Error = strings.TrimSpace(value.Message)
		}
	default:
		if value.Message != "" {
			parsed.Progress = value.Message
		}
	}
	return parsed
}

var _ Driver = CodexDriver{}
