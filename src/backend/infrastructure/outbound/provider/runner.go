package provider

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/suxuan/suxuan/src/backend/application"
	"github.com/suxuan/suxuan/src/backend/domain/agent"
	"github.com/suxuan/suxuan/src/backend/domain/identity"
	"github.com/suxuan/suxuan/src/backend/domain/result"
	"github.com/suxuan/suxuan/src/backend/pkg/processcmd"
	"github.com/suxuan/suxuan/src/backend/pkg/processenv"
)

// CommandRunner adapts registered provider CLIs to the normalized provider
// session protocol. Commands run in streaming JSON mode so the provider-native
// session ID is captured instead of inferred from "last".
type CommandRunner struct {
	MaxOutputBytes int64
	Registry       *Registry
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

// NewCommandRunner creates a CommandRunner backed by the default provider registry.
func NewCommandRunner() *CommandRunner {
	return &CommandRunner{Registry: DefaultRegistry()}
}

// NewCommandRunnerWithRegistry creates a CommandRunner backed by a custom provider registry.
func NewCommandRunnerWithRegistry(registry *Registry) *CommandRunner {
	if registry == nil {
		registry = DefaultRegistry()
	}
	return &CommandRunner{Registry: registry}
}

func (r *CommandRunner) registry() *Registry {
	if r != nil && r.Registry != nil {
		return r.Registry
	}
	return DefaultRegistry()
}

// Capabilities returns the operations implemented by the registered provider
// driver. The detector consumes this boundary so persistence never derives
// capabilities from a provider string in SQLite.
func (r *CommandRunner) Capabilities(provider agent.Provider) (agent.Capabilities, error) {
	driver, ok := r.registry().Lookup(provider)
	if !ok {
		return agent.Capabilities{}, fmt.Errorf("unsupported provider %q", provider)
	}
	return driver.Capabilities(), nil
}

func (r *CommandRunner) Start(ctx context.Context, job application.ExecutionJob, sessionID identity.SessionID) (application.ProviderSessionHandle, <-chan application.ProviderEvent, error) {
	driver, ok := r.registry().Lookup(job.Provider)
	if !ok {
		return application.ProviderSessionHandle{}, nil, fmt.Errorf("unsupported provider %q", job.Provider)
	}
	return r.launch(ctx, driver, job, sessionID, driver.StartInvocation(job, sessionID), job.Prompt)
}

func (r *CommandRunner) Resume(ctx context.Context, job application.ExecutionJob, session agent.Session) (application.ProviderSessionHandle, <-chan application.ProviderEvent, error) {
	if strings.TrimSpace(session.ProviderSessionID) == "" {
		return application.ProviderSessionHandle{}, nil, application.ErrSessionNotResumable
	}
	prompt := strings.TrimSpace(job.Prompt)
	if prompt == "" {
		return application.ProviderSessionHandle{}, nil, errors.New("provider resume prompt is empty")
	}
	driver, ok := r.registry().Lookup(job.Provider)
	if !ok {
		return application.ProviderSessionHandle{}, nil, fmt.Errorf("unsupported provider %q", job.Provider)
	}
	return r.launch(ctx, driver, job, session.ID, driver.ResumeInvocation(job, session), prompt)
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

func (r *CommandRunner) launch(ctx context.Context, driver Driver, job application.ExecutionJob, sessionID identity.SessionID, invocation Invocation, prompt string) (application.ProviderSessionHandle, <-chan application.ProviderEvent, error) {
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
	providerType := driver.ExternalType()
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	command := exec.CommandContext(runCtx, job.Command, invocation.Args...)
	command.Env = processenv.WithoutManagementTokens(nil)
	// The process-tree monitor owns cancellation to avoid racing a parent-only kill.
	command.Cancel = nil
	if job.WorkingDir != "" {
		command.Dir = job.WorkingDir
	}
	if err := processcmd.Prepare(command); err != nil {
		cancel()
		return application.ProviderSessionHandle{}, nil, err
	}
	tree, err := newProcessTree(command)
	if err != nil {
		cancel()
		return application.ProviderSessionHandle{}, nil, fmt.Errorf("prepare %s process tree: %w", providerType, err)
	}
	command.Stdin = strings.NewReader(prompt)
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
	if err := attachStartedProcess(command, tree); err != nil {
		cancel()
		return application.ProviderSessionHandle{}, nil, fmt.Errorf("attach %s process tree: %w", providerType, err)
	}
	events := make(chan application.ProviderEvent, 128)
	handle := application.ProviderSessionHandle{ProviderSessionID: invocation.ProviderSessionID, PID: command.Process.Pid}
	done := make(chan struct{})
	processExited := make(chan struct{})
	terminationErrors := make(chan error, 1)
	watchDone := make(chan struct{})
	cleanup := newProcessCleanup()
	cancelRequested := &atomic.Bool{}
	termination := newProcessTermination()
	r.active.Store(sessionID, activeProcess{
		cancel: cancel, cancelRequested: cancelRequested, tree: tree,
		termination: termination, processExited: processExited, done: done, cleanup: cleanup,
	})
	session := &runSession{
		runner:            r,
		ctx:               runCtx,
		cancel:            cancel,
		sessionID:         sessionID,
		driver:            driver,
		providerSessionID: invocation.ProviderSessionID,
		command:           command,
		stdout:            stdout,
		stderr:            stderr,
		events:            events,
		finalOutput:       &limitedBuffer{remaining: limit},
		done:              done,
		processExited:     processExited,
		tree:              tree,
		terminationErrors: terminationErrors,
		watchDone:         watchDone,
		cancelRequested:   cancelRequested,
		cleanup:           cleanup,
	}
	go monitorProcessTree(runCtx, processExited, tree, termination, terminationErrors, watchDone)
	go session.run()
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

type runSession struct {
	runner            *CommandRunner
	ctx               context.Context
	cancel            context.CancelFunc
	sessionID         identity.SessionID
	driver            Driver
	providerSessionID string
	command           *exec.Cmd
	stdout            io.Reader
	stderr            *limitedBuffer
	events            chan<- application.ProviderEvent
	finalOutput       *limitedBuffer
	done              chan<- struct{}
	processExited     chan<- struct{}
	tree              processTree
	terminationErrors <-chan error
	watchDone         <-chan struct{}
	cancelRequested   *atomic.Bool
	cleanup           *processCleanup

	startedSent       bool
	terminalEventSeen bool
	terminalCode      string
	terminalError     string
	deliveryStopped   bool
}

func (s *runSession) run() {
	defer close(s.events)
	defer s.cancel()
	defer s.runner.active.Delete(s.sessionID)
	defer close(s.done)
	var cleanupErr error
	defer func() { s.cleanup.complete(cleanupErr) }()

	s.readLines()

	waitErr := s.command.Wait()
	close(s.processExited)
	<-s.watchDone

	var treeErr error
	select {
	case treeErr = <-s.terminationErrors:
	default:
	}
	closeErr := s.tree.Close()
	cleanupErr = errors.Join(treeErr, closeErr)

	s.emitTerminal(waitErr, treeErr, closeErr, cleanupErr)
}

func (s *runSession) readLines() {
	scanner := bufio.NewScanner(s.stdout)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	lineNumber := 0
	for scanner.Scan() {
		lineNumber++
		line := append([]byte(nil), scanner.Bytes()...)
		s.handleLine(lineNumber, line)
	}
	if err := scanner.Err(); err != nil && s.ctx.Err() == nil {
		s.terminalCode = "PROVIDER_STREAM_ERROR"
		s.terminalError = err.Error()
	}
}

func (s *runSession) handleLine(lineNumber int, line []byte) {
	parsed := s.driver.ParseLine(line)
	if parsed.ProviderSessionID != "" {
		s.providerSessionID = parsed.ProviderSessionID
	}
	if parsed.ErrorCode == "PROVIDER_STREAM_PROTOCOL_ERROR" {
		parsed.Error = fmt.Sprintf("%s provider emitted invalid JSONL at line %d (%s): %s", s.driver.ExternalType(), lineNumber, summarizeProviderLine(line), parsed.Error)
	}
	if !s.startedSent && s.providerSessionID != "" {
		s.emit(application.ProviderEvent{Type: application.ProviderSessionStarted, ProviderSessionID: s.providerSessionID, OccurredAt: time.Now().UTC()})
		s.startedSent = true
	}
	if parsed.FinalOutput != "" {
		if s.finalOutput.Len() > 0 {
			if _, err := s.finalOutput.Write([]byte("\n\n")); err != nil {
				s.terminalCode = "PROVIDER_OUTPUT_ERROR"
				s.terminalError = err.Error()
			}
		}
		if _, err := s.finalOutput.Write([]byte(parsed.FinalOutput)); err != nil {
			s.terminalCode = "PROVIDER_OUTPUT_ERROR"
			s.terminalError = err.Error()
		}
	}
	if parsed.Terminal {
		s.terminalEventSeen = true
	}
	if parsed.Progress != "" {
		s.emit(application.ProviderEvent{Type: application.ProviderProgress, ProviderSessionID: s.providerSessionID, Message: parsed.Progress, OccurredAt: time.Now().UTC()})
	}
	if parsed.Error != "" {
		s.terminalError = parsed.Error
		s.terminalCode = parsed.ErrorCode
	}
}

func (s *runSession) emitTerminal(waitErr, treeErr, closeErr, cleanupErr error) {
	if s.ctx.Err() != nil {
		s.emitContextTermination(treeErr, closeErr, cleanupErr)
		return
	}
	if treeErr != nil {
		s.emit(application.ProviderEvent{Type: application.ProviderFailed, ProviderSessionID: s.providerSessionID, Code: "PROVIDER_PROCESS_TERMINATION_FAILED", Message: treeErr.Error(), OccurredAt: time.Now().UTC()})
		return
	}
	if closeErr != nil {
		s.emit(application.ProviderEvent{Type: application.ProviderFailed, ProviderSessionID: s.providerSessionID, Code: "PROVIDER_PROCESS_CLEANUP_FAILED", Message: closeErr.Error(), OccurredAt: time.Now().UTC()})
		return
	}
	if waitErr != nil && s.terminalError == "" {
		s.terminalCode = "PROVIDER_PROCESS_FAILED"
		s.terminalError = strings.TrimSpace(s.stderr.String())
		if s.terminalError == "" {
			s.terminalError = waitErr.Error()
		}
	}
	if s.terminalError != "" {
		if s.terminalCode == "" {
			s.terminalCode = "PROVIDER_FAILED"
		}
		s.emit(application.ProviderEvent{Type: application.ProviderFailed, ProviderSessionID: s.providerSessionID, Code: s.terminalCode, Message: s.terminalError, OccurredAt: time.Now().UTC()})
		return
	}
	if s.finalOutput.Truncated() {
		s.emit(application.ProviderEvent{Type: application.ProviderFailed, ProviderSessionID: s.providerSessionID, Code: "PROVIDER_OUTPUT_TOO_LARGE", Message: "provider output exceeded configured limit", OccurredAt: time.Now().UTC()})
		return
	}
	if !s.terminalEventSeen {
		s.emit(application.ProviderEvent{Type: application.ProviderFailed, ProviderSessionID: s.providerSessionID, Code: "PROVIDER_OUTPUT_MISSING", Message: "provider exited successfully without a terminal event", OccurredAt: time.Now().UTC()})
		return
	}
	summary := strings.TrimSpace(s.finalOutput.String())
	if summary == "" {
		s.emit(application.ProviderEvent{Type: application.ProviderFailed, ProviderSessionID: s.providerSessionID, Code: "PROVIDER_OUTPUT_MISSING", Message: "provider exited successfully without final textual output", OccurredAt: time.Now().UTC()})
		return
	}
	s.emit(application.ProviderEvent{Type: application.ProviderCompleted, ProviderSessionID: s.providerSessionID, Result: result.Bundle{Summary: summary, Items: []result.Item{}}, OccurredAt: time.Now().UTC()})
}

func (s *runSession) emitContextTermination(treeErr, closeErr, cleanupErr error) {
	if errors.Is(s.ctx.Err(), context.DeadlineExceeded) {
		switch {
		case treeErr != nil:
			s.emitWithTimeout(application.ProviderEvent{Type: application.ProviderFailed, ProviderSessionID: s.providerSessionID, Code: "PROVIDER_PROCESS_TERMINATION_FAILED", Message: treeErr.Error(), OccurredAt: time.Now().UTC()})
		case closeErr != nil:
			s.emitWithTimeout(application.ProviderEvent{Type: application.ProviderFailed, ProviderSessionID: s.providerSessionID, Code: "PROVIDER_PROCESS_CLEANUP_FAILED", Message: closeErr.Error(), OccurredAt: time.Now().UTC()})
		default:
			s.emitWithTimeout(application.ProviderEvent{Type: application.ProviderFailed, ProviderSessionID: s.providerSessionID, Code: "PROVIDER_TIMEOUT", Message: "agent execution timed out", OccurredAt: time.Now().UTC()})
		}
		return
	}
	if s.cancelRequested.Load() && cleanupErr == nil {
		s.emitWithTimeout(application.ProviderEvent{Type: application.ProviderCancelled, ProviderSessionID: s.providerSessionID, OccurredAt: time.Now().UTC()})
	}
}

func (s *runSession) emit(event application.ProviderEvent) {
	if s.deliveryStopped {
		return
	}
	if !sendProviderEvent(s.ctx, s.events, event) {
		s.deliveryStopped = true
	}
}

func (s *runSession) emitWithTimeout(event application.ProviderEvent) {
	terminalCtx, terminalCancel := context.WithTimeout(context.Background(), time.Second)
	defer terminalCancel()
	if !sendProviderEvent(terminalCtx, s.events, event) {
		s.deliveryStopped = true
	}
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
