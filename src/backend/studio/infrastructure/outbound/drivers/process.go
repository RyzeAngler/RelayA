package drivers

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/suxuan/suxuan/src/backend/pkg/processcmd"
	"github.com/suxuan/suxuan/src/backend/pkg/processenv"
	"github.com/suxuan/suxuan/src/backend/pkg/proctree"
)

// CommandConfig never changes HOME or a provider's native configuration home.
// An empty Environment inherits the caller's complete process environment.
type CommandConfig struct {
	UserAdapterDir, BundledAdapterDir string
	Executable                        string
	Environment                       []string
	ThreadSource                      string
	Provider                          string
}

type processRequest struct {
	config        CommandConfig
	args          []string
	workingDir    string
	input         string
	stdin         io.Reader
	direct        bool
	includeStderr bool // CLI help may be written on either stream.
}

func normalizeConfig(config CommandConfig) (CommandConfig, error) {
	if strings.TrimSpace(config.Executable) == "" {
		return config, errors.New("studio driver executable is required")
	}
	if len(config.Environment) == 0 {
		config.Environment = os.Environ()
	}
	config.Environment = processenv.WithoutManagementTokens(config.Environment)
	return config, nil
}

// runProcess owns process-tree cancellation. os.Pipe is deliberately managed by
// this function so command.Wait cannot close stdout before its final events are read.
func runProcess(ctx context.Context, request processRequest, consume func(json.RawMessage) error) (result error) {
	return runCommand(ctx, request, func(reader io.Reader) error {
		return scanProcessOutput(reader, consume)
	})
}

func runCommand(ctx context.Context, request processRequest, read func(io.Reader) error) (result error) {
	return runCommandWithCancellation(ctx, ctx, request, read)
}

func runCommandWithCancellation(ctx, userContext context.Context, request processRequest, read func(io.Reader) error) (result error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	executable, err := resolveExecutable(request.config)
	if err != nil {
		return err
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		return fmt.Errorf("create studio driver output pipe: %w", err)
	}
	defer func() { result = errors.Join(result, reader.Close()) }()
	command := exec.Command(executable, request.args...)
	command.Dir, command.Env = request.workingDir, processenv.WithoutManagementTokens(request.config.Environment)
	command.Stdin, command.Stdout = strings.NewReader(request.input), writer
	if request.stdin != nil {
		command.Stdin = request.stdin
	}
	diagnostics := &diagnosticBuffer{}
	command.Stderr = diagnostics
	if request.includeStderr {
		command.Stderr = writer
	}
	command.WaitDelay = time.Second
	if !request.direct {
		if err := processcmd.Prepare(command); err != nil {
			return errors.Join(err, writer.Close())
		}
	}
	tree, err := proctree.New(command)
	if err != nil {
		return errors.Join(err, writer.Close())
	}
	defer func() { result = errors.Join(result, tree.Close()) }()
	if err := command.Start(); err != nil {
		return errors.Join(fmt.Errorf("start studio driver: %w", err), writer.Close())
	}
	if err := tree.Attach(command); err != nil {
		return errors.Join(err, command.Process.Kill(), command.Wait(), writer.Close())
	}
	return collectProcess(ctx, userContext, command, tree, reader, writer, diagnostics, read)
}

func collectProcess(ctx, userContext context.Context, command *exec.Cmd, tree proctree.Tree, reader, writer *os.File, diagnostics *diagnosticBuffer, read func(io.Reader) error) error {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	finished := make(chan error, 1)
	go func() { finished <- ownProcessLifetime(runCtx, userContext, command, tree) }()
	if err := writer.Close(); err != nil {
		cancel()
		return errors.Join(fmt.Errorf("close parent output writer: %w", err), <-finished)
	}
	streamErr := read(reader)
	if streamErr != nil {
		cancel()
	}
	processErr := <-finished
	if processErr != nil {
		processErr = fmt.Errorf("studio driver exited: %w; %s", processErr, diagnostics.String())
	}
	return errors.Join(context.Cause(ctx), streamErr, processErr)
}

func ownProcessLifetime(ctx, userContext context.Context, command *exec.Cmd, tree proctree.Tree) error {
	waited := make(chan error, 1)
	go func() { waited <- command.Wait() }()
	select {
	case err := <-waited:
		return errors.Join(err, treeSignal(tree.Kill()))
	case <-ctx.Done():
	}
	termSignal := tree.Terminate()
	termErr := treeSignal(termSignal)
	timer := time.NewTimer(500 * time.Millisecond)
	defer timer.Stop()
	select {
	case err := <-waited:
		killSignal := tree.Kill()
		return errors.Join(cancelledProcessExit(err, userContext, termSignal == nil || killSignal == nil), termErr, treeSignal(killSignal))
	case <-timer.C:
		killSignal := tree.Kill()
		return errors.Join(cancelledProcessExit(<-waited, userContext, termSignal == nil || killSignal == nil), termErr, treeSignal(killSignal))
	}
}

func cancelledProcessExit(err error, userContext context.Context, signalled bool) error {
	var exit *exec.ExitError
	if signalled && errors.Is(userContext.Err(), context.Canceled) && errors.As(err, &exit) {
		return nil
	}
	return err
}

func treeSignal(err error) error {
	if proctree.IsProcessGone(err) {
		return nil
	}
	return err
}

func scanProcessOutput(reader io.Reader, consume func(json.RawMessage) error) error {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 64*1024), 8*1024*1024)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		if !json.Valid(line) {
			return errors.New("studio driver emitted invalid JSONL")
		}
		if err := consume(append(json.RawMessage(nil), line...)); err != nil {
			return err
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("read studio driver stream: %w", err)
	}
	return nil
}

type diagnosticBuffer struct {
	mu    sync.Mutex
	value []byte
}

func (b *diagnosticBuffer) Write(data []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.value = append(b.value, data...)
	if len(b.value) > 16*1024 {
		b.value = b.value[len(b.value)-16*1024:]
	}
	return len(data), nil
}

func (b *diagnosticBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.TrimSpace(string(b.value))
}
