package provider

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/relaya/relaya/src/backend/application"
	"github.com/relaya/relaya/src/backend/domain/agent"
	"github.com/relaya/relaya/src/backend/domain/identity"
	"github.com/relaya/relaya/src/backend/domain/result"
)

// CommandRunner adapts the installed Codex and Claude CLIs to the normalized
// provider session protocol. Both commands run in streaming JSON mode so the
// provider-native session ID is captured instead of inferred from "last".
type CommandRunner struct {
	MaxOutputBytes int64
	active         sync.Map // map[identity.SessionID]activeProcess
}

type activeProcess struct {
	command *exec.Cmd
	cancel  context.CancelFunc
}

func NewCommandRunner() *CommandRunner { return &CommandRunner{} }

func (r *CommandRunner) Start(ctx context.Context, job application.ExecutionJob, sessionID identity.SessionID) (application.ProviderSessionHandle, <-chan application.ProviderEvent, error) {
	switch job.AgentType {
	case "codex":
		args := []string{"exec", "--skip-git-repo-check", "--json"}
		if job.WorkingDir != "" {
			args = append(args, "-C", job.WorkingDir)
		}
		args = append(args, "-")
		return r.launch(ctx, job, sessionID, "codex", "", args, job.Prompt)
	case "claude":
		providerSessionID := string(sessionID)
		args := []string{"-p", "--verbose", "--output-format", "stream-json", "--session-id", providerSessionID}
		return r.launch(ctx, job, sessionID, "claude", providerSessionID, args, job.Prompt)
	default:
		return application.ProviderSessionHandle{}, nil, fmt.Errorf("unsupported agent type %q", job.AgentType)
	}
}

func (r *CommandRunner) Resume(ctx context.Context, job application.ExecutionJob, session agent.Session) (application.ProviderSessionHandle, <-chan application.ProviderEvent, error) {
	if strings.TrimSpace(session.ProviderSessionID) == "" {
		return application.ProviderSessionHandle{}, nil, application.ErrSessionNotResumable
	}
	prompt := strings.TrimSpace(job.ResumePrompt)
	if prompt == "" {
		prompt = "Continue the assigned RelayA task and return the final result."
	}
	switch job.AgentType {
	case "codex":
		args := []string{"exec", "resume", "--json", "--skip-git-repo-check", session.ProviderSessionID, "-"}
		return r.launch(ctx, job, session.ID, "codex", session.ProviderSessionID, args, prompt)
	case "claude":
		args := []string{"-p", "--verbose", "--output-format", "stream-json", "--resume", session.ProviderSessionID}
		return r.launch(ctx, job, session.ID, "claude", session.ProviderSessionID, args, prompt)
	default:
		return application.ProviderSessionHandle{}, nil, fmt.Errorf("unsupported agent type %q", job.AgentType)
	}
}

func (r *CommandRunner) Cancel(_ context.Context, session agent.Session) error {
	value, found := r.active.Load(session.ID)
	if !found {
		return nil
	}
	process := value.(activeProcess)
	process.cancel()
	if process.command.Process != nil {
		_ = process.command.Process.Kill()
	}
	return nil
}

func (r *CommandRunner) launch(ctx context.Context, job application.ExecutionJob, sessionID identity.SessionID, providerType, providerSessionID string, args []string, prompt string) (application.ProviderSessionHandle, <-chan application.ProviderEvent, error) {
	if strings.TrimSpace(job.Command) == "" {
		return application.ProviderSessionHandle{}, nil, errors.New("agent command is empty")
	}
	timeout := job.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Minute
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	command := exec.CommandContext(runCtx, job.Command, args...)
	command.Stdin = strings.NewReader(prompt)
	if job.WorkingDir != "" {
		command.Dir = job.WorkingDir
	}
	stdout, err := command.StdoutPipe()
	if err != nil {
		cancel()
		return application.ProviderSessionHandle{}, nil, err
	}
	limit := r.MaxOutputBytes
	if limit <= 0 {
		limit = 4 * 1024 * 1024
	}
	stderr := &limitedBuffer{remaining: limit / 4}
	command.Stderr = stderr
	if err := command.Start(); err != nil {
		cancel()
		return application.ProviderSessionHandle{}, nil, fmt.Errorf("start %s: %w", providerType, err)
	}
	r.active.Store(sessionID, activeProcess{command: command, cancel: cancel})
	events := make(chan application.ProviderEvent, 128)
	handle := application.ProviderSessionHandle{ProviderSessionID: providerSessionID, PID: command.Process.Pid}
	go r.consume(runCtx, cancel, sessionID, providerType, providerSessionID, command, stdout, stderr, events, limit)
	return handle, events, nil
}

func (r *CommandRunner) consume(ctx context.Context, cancel context.CancelFunc, sessionID identity.SessionID, providerType, initialProviderSessionID string, command *exec.Cmd, stdout io.Reader, stderr *limitedBuffer, events chan<- application.ProviderEvent, outputLimit int64) {
	defer close(events)
	defer cancel()
	defer r.active.Delete(sessionID)

	providerSessionID := initialProviderSessionID
	startedSent := false
	terminalError := ""
	terminalCode := ""
	finalOutput := &limitedBuffer{remaining: outputLimit}
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := append([]byte(nil), scanner.Bytes()...)
		var parsed parsedProviderLine
		if providerType == "codex" {
			parsed = parseCodexLine(line)
		} else {
			parsed = parseClaudeLine(line)
		}
		if parsed.ProviderSessionID != "" {
			providerSessionID = parsed.ProviderSessionID
		}
		if !startedSent && providerSessionID != "" {
			if !sendProviderEvent(ctx, events, application.ProviderEvent{Type: application.ProviderSessionStarted, ProviderSessionID: providerSessionID, OccurredAt: time.Now().UTC()}) {
				return
			}
			startedSent = true
		}
		if parsed.FinalOutput != "" {
			_, _ = finalOutput.Write([]byte(parsed.FinalOutput))
		}
		if parsed.Progress != "" {
			if !sendProviderEvent(ctx, events, application.ProviderEvent{Type: application.ProviderProgress, ProviderSessionID: providerSessionID, Message: parsed.Progress, OccurredAt: time.Now().UTC()}) {
				return
			}
		}
		if parsed.Error != "" {
			terminalError = parsed.Error
			terminalCode = parsed.ErrorCode
		}
	}
	if err := scanner.Err(); err != nil && ctx.Err() == nil {
		terminalCode = "PROVIDER_STREAM_ERROR"
		terminalError = err.Error()
	}
	waitErr := command.Wait()
	if ctx.Err() != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			terminalCtx, terminalCancel := context.WithTimeout(context.Background(), time.Second)
			sendProviderEvent(terminalCtx, events, application.ProviderEvent{Type: application.ProviderFailed, ProviderSessionID: providerSessionID, Code: "PROVIDER_TIMEOUT", Message: "agent execution timed out", OccurredAt: time.Now().UTC()})
			terminalCancel()
		}
		return
	}
	if waitErr != nil && terminalError == "" {
		terminalCode = "PROVIDER_PROCESS_FAILED"
		terminalError = strings.TrimSpace(stderr.String())
		if terminalError == "" {
			terminalError = waitErr.Error()
		}
	}
	if terminalError != "" {
		if terminalCode == "" {
			terminalCode = "PROVIDER_FAILED"
		}
		sendProviderEvent(ctx, events, application.ProviderEvent{Type: application.ProviderFailed, ProviderSessionID: providerSessionID, Code: terminalCode, Message: terminalError, OccurredAt: time.Now().UTC()})
		return
	}
	summary := strings.TrimSpace(finalOutput.String())
	if summary == "" {
		summary = "Agent completed without textual output."
	}
	sendProviderEvent(ctx, events, application.ProviderEvent{Type: application.ProviderCompleted, ProviderSessionID: providerSessionID, Result: result.Bundle{Summary: summary, Items: []result.Item{}}, OccurredAt: time.Now().UTC()})
}

type parsedProviderLine struct {
	ProviderSessionID string
	Progress          string
	FinalOutput       string
	ErrorCode         string
	Error             string
}

func parseCodexLine(line []byte) parsedProviderLine {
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
		return parsedProviderLine{Progress: strings.TrimSpace(string(line))}
	}
	parsed := parsedProviderLine{ProviderSessionID: value.ThreadID}
	switch value.Type {
	case "thread.started":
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

func parseClaudeLine(line []byte) parsedProviderLine {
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
		return parsedProviderLine{Progress: strings.TrimSpace(string(line))}
	}
	parsed := parsedProviderLine{ProviderSessionID: value.SessionID}
	switch value.Type {
	case "system":
		parsed.Progress = value.Subtype
	case "assistant":
		parsed.Progress = claudeMessageText(value.Message)
	case "result":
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

func sendProviderEvent(ctx context.Context, target chan<- application.ProviderEvent, value application.ProviderEvent) bool {
	select {
	case target <- value:
		return true
	case <-ctx.Done():
		return false
	}
}

// Run preserves compatibility for callers that only need a final bundle.
func (r *CommandRunner) Run(ctx context.Context, job application.ExecutionJob) (result.Bundle, error) {
	handle, events, err := r.Start(ctx, job, identity.NewSessionID())
	if err != nil {
		return result.Bundle{}, err
	}
	_ = handle
	for event := range events {
		switch event.Type {
		case application.ProviderCompleted:
			return event.Result, nil
		case application.ProviderFailed:
			return result.Bundle{}, fmt.Errorf("%s: %s", event.Code, event.Message)
		}
	}
	return result.Bundle{}, errors.New("provider stream closed without a result")
}

type limitedBuffer struct {
	buffer    bytes.Buffer
	remaining int64
}

func (w *limitedBuffer) Write(value []byte) (int, error) {
	original := len(value)
	if w.remaining <= 0 {
		return original, nil
	}
	if int64(len(value)) > w.remaining {
		value = value[:w.remaining]
	}
	_, err := w.buffer.Write(value)
	w.remaining -= int64(len(value))
	if err != nil && !errors.Is(err, io.EOF) {
		return 0, err
	}
	return original, nil
}

func (w *limitedBuffer) String() string { return w.buffer.String() }

var _ application.ProviderAdapter = (*CommandRunner)(nil)
var _ application.AgentRunner = (*CommandRunner)(nil)
