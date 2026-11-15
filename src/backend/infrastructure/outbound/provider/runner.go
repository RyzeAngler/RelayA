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
	"sync/atomic"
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
	cancel          context.CancelFunc
	cancelRequested *atomic.Bool
	tree            processTree
	termination     *processTermination
	processExited   <-chan struct{}
	done            <-chan struct{}
	cleanup         *processCleanup
}

type processCleanup struct {
	done chan struct{}
	mu   sync.RWMutex
	err  error
}

func newProcessCleanup() *processCleanup {
	return &processCleanup{done: make(chan struct{})}
}

func (c *processCleanup) complete(err error) {
	c.mu.Lock()
	c.err = err
	close(c.done)
	c.mu.Unlock()
}

func (c *processCleanup) wait(ctx context.Context) error {
	select {
	case <-c.done:
		c.mu.RLock()
		defer c.mu.RUnlock()
		return c.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// processTermination serializes the one process-tree termination sequence for
// an active provider session. The run context watcher and an explicit Cancel
// request can observe the same cancellation at the same time; both must share
// one result instead of concurrently signaling or closing the same process
// tree.
type processTermination struct {
	once sync.Once
	done chan struct{}
	mu   sync.RWMutex
	err  error
}

func newProcessTermination() *processTermination {
	return &processTermination{done: make(chan struct{})}
}

func (t *processTermination) start(run func() error) {
	t.once.Do(func() {
		go func() {
			err := run()
			t.mu.Lock()
			t.err = err
			close(t.done)
			t.mu.Unlock()
		}()
	})
}

func (t *processTermination) wait(ctx context.Context) error {
	select {
	case <-t.done:
		t.mu.RLock()
		defer t.mu.RUnlock()
		return t.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func NewCommandRunner() *CommandRunner { return &CommandRunner{} }

// Capabilities returns the operations implemented by this concrete provider
// adapter. The detector consumes this boundary so persistence never derives
// capabilities from a provider string in SQLite.
func (r *CommandRunner) Capabilities(provider agent.Provider) (agent.Capabilities, error) {
	switch provider {
	case agent.ProviderCodex, agent.ProviderClaudeCode:
		return agent.Capabilities{Start: true, Resume: true, Cancel: true, StreamEvents: true}, nil
	default:
		return agent.Capabilities{}, fmt.Errorf("unsupported provider %q", provider)
	}
}

func (r *CommandRunner) Start(ctx context.Context, job application.ExecutionJob, sessionID identity.SessionID) (application.ProviderSessionHandle, <-chan application.ProviderEvent, error) {
	switch job.Provider {
	case agent.ProviderCodex:
		args := []string{"exec", "--skip-git-repo-check", "--json"}
		if job.WorkingDir != "" {
			args = append(args, "-C", job.WorkingDir)
		}
		args = append(args, "-")
		return r.launch(ctx, job, sessionID, "codex", "", args, job.Prompt)
	case agent.ProviderClaudeCode:
		providerSessionID := string(sessionID)
		args := []string{"-p", "--verbose", "--output-format", "stream-json", "--session-id", providerSessionID}
		return r.launch(ctx, job, sessionID, "claude", providerSessionID, args, job.Prompt)
	default:
		return application.ProviderSessionHandle{}, nil, fmt.Errorf("unsupported provider %q", job.Provider)
	}
}

func (r *CommandRunner) Resume(ctx context.Context, job application.ExecutionJob, session agent.Session) (application.ProviderSessionHandle, <-chan application.ProviderEvent, error) {
	if strings.TrimSpace(session.ProviderSessionID) == "" {
		return application.ProviderSessionHandle{}, nil, application.ErrSessionNotResumable
	}
	prompt := strings.TrimSpace(job.Prompt)
	if prompt == "" {
		return application.ProviderSessionHandle{}, nil, errors.New("provider resume prompt is empty")
	}
	switch job.Provider {
	case agent.ProviderCodex:
		args := []string{"exec", "resume", "--json", "--skip-git-repo-check", session.ProviderSessionID, "-"}
		return r.launch(ctx, job, session.ID, "codex", session.ProviderSessionID, args, prompt)
	case agent.ProviderClaudeCode:
		args := []string{"-p", "--verbose", "--output-format", "stream-json", "--resume", session.ProviderSessionID}
		return r.launch(ctx, job, session.ID, "claude", session.ProviderSessionID, args, prompt)
	default:
		return application.ProviderSessionHandle{}, nil, fmt.Errorf("unsupported provider %q", job.Provider)
	}
}

func (r *CommandRunner) Cancel(ctx context.Context, session agent.Session) error {
	value, found := r.active.Load(session.ID)
	if !found {
		if session.PID <= 0 {
			return application.ErrSessionNotActive
		}
		alive, err := processAlive(session.PID)
		if err != nil {
			return fmt.Errorf("inspect provider session %s process %d: %w", session.ID, session.PID, err)
		}
		if alive {
			return application.ErrSessionProcessUntracked
		}
		return nil
	}
	process, ok := value.(activeProcess)
	if !ok {
		return fmt.Errorf("active provider session %s has an invalid process handle", session.ID)
	}
	process.cancelRequested.Store(true)
	process.cancel()
	process.termination.start(func() error {
		return terminateProcessTree(process.tree, process.processExited)
	})
	if terminationErr := process.termination.wait(ctx); terminationErr != nil {
		return fmt.Errorf("cancel provider session %s: %w", session.ID, terminationErr)
	}
	if waitErr := waitForProcessExit(ctx, process.done); waitErr != nil {
		return fmt.Errorf("cancel provider session %s: %w", session.ID, waitErr)
	}
	if cleanupErr := process.cleanup.wait(ctx); cleanupErr != nil {
		return fmt.Errorf("cancel provider session %s cleanup: %w", session.ID, cleanupErr)
	}
	return nil
}

const (
	providerCancelGracePeriod = 2 * time.Second
	providerCancelExitTimeout = 5 * time.Second
)

func waitForProcessExit(ctx context.Context, done <-chan struct{}) error {
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *CommandRunner) launch(ctx context.Context, job application.ExecutionJob, sessionID identity.SessionID, providerType, providerSessionID string, args []string, prompt string) (application.ProviderSessionHandle, <-chan application.ProviderEvent, error) {
	if strings.TrimSpace(job.Command) == "" {
		return application.ProviderSessionHandle{}, nil, errors.New("agent command is empty")
	}
	if strings.TrimSpace(prompt) == "" {
		return application.ProviderSessionHandle{}, nil, errors.New("provider prompt is empty")
	}
	timeout := job.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Minute
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	command := exec.CommandContext(runCtx, job.Command, args...)
	// The process-tree monitor owns cancellation to avoid racing a parent-only kill.
	command.Cancel = nil
	tree, err := newProcessTree(command)
	if err != nil {
		cancel()
		return application.ProviderSessionHandle{}, nil, fmt.Errorf("prepare %s process tree: %w", providerType, err)
	}
	command.Stdin = strings.NewReader(prompt)
	if job.WorkingDir != "" {
		command.Dir = job.WorkingDir
	}
	stdout, err := command.StdoutPipe()
	if err != nil {
		cancel()
		closeErr := tree.Close()
		return application.ProviderSessionHandle{}, nil, errors.Join(err, closeErr)
	}
	limit := r.MaxOutputBytes
	if limit <= 0 {
		limit = 4 * 1024 * 1024
	}
	stderr := &limitedBuffer{remaining: limit / 4}
	command.Stderr = stderr
	if err := command.Start(); err != nil {
		cancel()
		closeErr := tree.Close()
		return application.ProviderSessionHandle{}, nil, errors.Join(fmt.Errorf("start %s: %w", providerType, err), closeErr)
	}
	if err := tree.Attach(command); err != nil {
		cancel()
		killErr := tree.Kill()
		waitErr := command.Wait()
		closeErr := tree.Close()
		return application.ProviderSessionHandle{}, nil, errors.Join(fmt.Errorf("attach %s process tree: %w", providerType, err), killErr, waitErr, closeErr)
	}
	events := make(chan application.ProviderEvent, 128)
	handle := application.ProviderSessionHandle{ProviderSessionID: providerSessionID, PID: command.Process.Pid}
	done := make(chan struct{})
	processExited := make(chan struct{})
	terminationErrors := make(chan error, 1)
	watchDone := make(chan struct{})
	cleanup := newProcessCleanup()
	cancelRequested := &atomic.Bool{}
	termination := newProcessTermination()
	r.active.Store(sessionID, activeProcess{cancel: cancel, cancelRequested: cancelRequested, tree: tree, termination: termination, processExited: processExited, done: done, cleanup: cleanup})
	go monitorProcessTree(runCtx, processExited, tree, termination, terminationErrors, watchDone)
	go r.consume(runCtx, cancel, sessionID, providerType, providerSessionID, command, stdout, stderr, events, limit, done, processExited, tree, terminationErrors, watchDone, cancelRequested, cleanup)
	return handle, events, nil
}

func monitorProcessTree(ctx context.Context, processExited <-chan struct{}, tree processTree, termination *processTermination, terminationErrors chan<- error, watchDone chan<- struct{}) {
	defer close(watchDone)
	select {
	case <-processExited:
		return
	case <-ctx.Done():
	}

	termination.start(func() error { return terminateProcessTree(tree, processExited) })
	if err := termination.wait(context.Background()); err != nil {
		terminationErrors <- err
	}
}

func terminateProcessTree(tree processTree, processExited <-chan struct{}) error {
	if err := tree.Terminate(); err != nil && !isProcessGone(err) {
		killErr := tree.Kill()
		if killErr != nil && !isProcessGone(killErr) {
			return errors.Join(fmt.Errorf("terminate process tree: %w", err), fmt.Errorf("force kill process tree: %w", killErr))
		}
		return waitForProcessExitAfterKill(processExited)
	}
	graceTimer := time.NewTimer(providerCancelGracePeriod)
	defer graceTimer.Stop()
	select {
	case <-processExited:
		return nil
	case <-graceTimer.C:
		if err := tree.Kill(); err != nil && !isProcessGone(err) {
			return fmt.Errorf("force kill process tree: %w", err)
		}
	}
	return waitForProcessExitAfterKill(processExited)
}

func waitForProcessExitAfterKill(processExited <-chan struct{}) error {
	exitTimer := time.NewTimer(providerCancelExitTimeout)
	defer exitTimer.Stop()
	select {
	case <-processExited:
		return nil
	case <-exitTimer.C:
		return errors.New("provider process tree did not exit after force kill")
	}
}

func (r *CommandRunner) consume(ctx context.Context, cancel context.CancelFunc, sessionID identity.SessionID, providerType, initialProviderSessionID string, command *exec.Cmd, stdout io.Reader, stderr *limitedBuffer, events chan<- application.ProviderEvent, outputLimit int64, done chan<- struct{}, processExited chan<- struct{}, tree processTree, terminationErrors <-chan error, watchDone <-chan struct{}, cancelRequested *atomic.Bool, cleanup *processCleanup) {
	defer close(events)
	defer cancel()
	defer r.active.Delete(sessionID)
	defer close(done)
	var cleanupErr error
	defer func() { cleanup.complete(cleanupErr) }()

	providerSessionID := initialProviderSessionID
	startedSent := false
	terminalEventSeen := false
	terminalError := ""
	terminalCode := ""
	finalOutput := &limitedBuffer{remaining: outputLimit}
	deliveryStopped := false
	emit := func(event application.ProviderEvent) {
		if deliveryStopped {
			return
		}
		if !sendProviderEvent(ctx, events, event) {
			deliveryStopped = true
		}
	}
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	lineNumber := 0
	for scanner.Scan() {
		lineNumber++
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
		if parsed.ErrorCode == "PROVIDER_STREAM_PROTOCOL_ERROR" {
			parsed.Error = fmt.Sprintf("%s provider emitted invalid JSONL at line %d (%s): %s", providerType, lineNumber, summarizeProviderLine(line), parsed.Error)
		}
		if !startedSent && providerSessionID != "" {
			emit(application.ProviderEvent{Type: application.ProviderSessionStarted, ProviderSessionID: providerSessionID, OccurredAt: time.Now().UTC()})
			startedSent = true
		}
		if parsed.FinalOutput != "" {
			if finalOutput.Len() > 0 {
				if _, err := finalOutput.Write([]byte("\n\n")); err != nil {
					terminalCode = "PROVIDER_OUTPUT_ERROR"
					terminalError = err.Error()
				}
			}
			if _, err := finalOutput.Write([]byte(parsed.FinalOutput)); err != nil {
				terminalCode = "PROVIDER_OUTPUT_ERROR"
				terminalError = err.Error()
			}
		}
		if parsed.Terminal {
			terminalEventSeen = true
		}
		if parsed.Progress != "" {
			emit(application.ProviderEvent{Type: application.ProviderProgress, ProviderSessionID: providerSessionID, Message: parsed.Progress, OccurredAt: time.Now().UTC()})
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
	close(processExited)
	<-watchDone
	var treeErr error
	select {
	case treeErr = <-terminationErrors:
	default:
	}
	closeErr := tree.Close()
	cleanupErr = errors.Join(treeErr, closeErr)
	if ctx.Err() != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			terminalCtx, terminalCancel := context.WithTimeout(context.Background(), time.Second)
			if treeErr != nil {
				emit(application.ProviderEvent{Type: application.ProviderFailed, ProviderSessionID: providerSessionID, Code: "PROVIDER_PROCESS_TERMINATION_FAILED", Message: treeErr.Error(), OccurredAt: time.Now().UTC()})
			} else if closeErr != nil {
				emit(application.ProviderEvent{Type: application.ProviderFailed, ProviderSessionID: providerSessionID, Code: "PROVIDER_PROCESS_CLEANUP_FAILED", Message: closeErr.Error(), OccurredAt: time.Now().UTC()})
			} else {
				if !sendProviderEvent(terminalCtx, events, application.ProviderEvent{Type: application.ProviderFailed, ProviderSessionID: providerSessionID, Code: "PROVIDER_TIMEOUT", Message: "agent execution timed out", OccurredAt: time.Now().UTC()}) {
					deliveryStopped = true
				}
			}
			terminalCancel()
		} else if cancelRequested.Load() && cleanupErr == nil {
			terminalCtx, terminalCancel := context.WithTimeout(context.Background(), time.Second)
			if !sendProviderEvent(terminalCtx, events, application.ProviderEvent{Type: application.ProviderCancelled, ProviderSessionID: providerSessionID, OccurredAt: time.Now().UTC()}) {
				deliveryStopped = true
			}
			terminalCancel()
		}
		return
	}
	if treeErr != nil {
		emit(application.ProviderEvent{Type: application.ProviderFailed, ProviderSessionID: providerSessionID, Code: "PROVIDER_PROCESS_TERMINATION_FAILED", Message: treeErr.Error(), OccurredAt: time.Now().UTC()})
		return
	}
	if closeErr != nil {
		emit(application.ProviderEvent{Type: application.ProviderFailed, ProviderSessionID: providerSessionID, Code: "PROVIDER_PROCESS_CLEANUP_FAILED", Message: closeErr.Error(), OccurredAt: time.Now().UTC()})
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
		emit(application.ProviderEvent{Type: application.ProviderFailed, ProviderSessionID: providerSessionID, Code: terminalCode, Message: terminalError, OccurredAt: time.Now().UTC()})
		return
	}
	if finalOutput.Truncated() {
		emit(application.ProviderEvent{Type: application.ProviderFailed, ProviderSessionID: providerSessionID, Code: "PROVIDER_OUTPUT_TOO_LARGE", Message: "provider output exceeded configured limit", OccurredAt: time.Now().UTC()})
		return
	}
	if !terminalEventSeen {
		emit(application.ProviderEvent{Type: application.ProviderFailed, ProviderSessionID: providerSessionID, Code: "PROVIDER_OUTPUT_MISSING", Message: "provider exited successfully without a terminal event", OccurredAt: time.Now().UTC()})
		return
	}
	summary := strings.TrimSpace(finalOutput.String())
	if summary == "" {
		emit(application.ProviderEvent{Type: application.ProviderFailed, ProviderSessionID: providerSessionID, Code: "PROVIDER_OUTPUT_MISSING", Message: "provider exited successfully without final textual output", OccurredAt: time.Now().UTC()})
		return
	}
	emit(application.ProviderEvent{Type: application.ProviderCompleted, ProviderSessionID: providerSessionID, Result: result.Bundle{Summary: summary, Items: []result.Item{}}, OccurredAt: time.Now().UTC()})
}

type parsedProviderLine struct {
	ProviderSessionID string
	Progress          string
	FinalOutput       string
	Terminal          bool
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
		return parsedProviderLine{ErrorCode: "PROVIDER_STREAM_PROTOCOL_ERROR", Error: fmt.Sprintf("provider emitted invalid JSONL: %v", err)}
	}
	parsed := parsedProviderLine{ProviderSessionID: value.ThreadID}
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
		return parsedProviderLine{ErrorCode: "PROVIDER_STREAM_PROTOCOL_ERROR", Error: fmt.Sprintf("provider emitted invalid JSONL: %v", err)}
	}
	parsed := parsedProviderLine{ProviderSessionID: value.SessionID}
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

func sendProviderEvent(ctx context.Context, target chan<- application.ProviderEvent, value application.ProviderEvent) bool {
	select {
	case target <- value:
		return true
	case <-ctx.Done():
		return false
	}
}

type limitedBuffer struct {
	buffer    bytes.Buffer
	remaining int64
	truncated bool
}

func (w *limitedBuffer) Write(value []byte) (int, error) {
	original := len(value)
	if w.remaining <= 0 {
		if len(value) > 0 {
			w.truncated = true
		}
		return original, nil
	}
	if int64(len(value)) > w.remaining {
		w.truncated = true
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

func (w *limitedBuffer) Len() int { return w.buffer.Len() }

func (w *limitedBuffer) Truncated() bool { return w.truncated }

func summarizeProviderLine(line []byte) string {
	value := strings.TrimSpace(string(line))
	const limit = 256
	if len(value) > limit {
		return value[:limit] + "..."
	}
	return value
}

var _ application.ProviderAdapter = (*CommandRunner)(nil)
