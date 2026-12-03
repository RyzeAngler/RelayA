package application

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"time"
)

type TerminalExit struct {
	Code  int
	Error error
}

type TerminalSession struct {
	id, agentID, ticket string
	process             TerminalProcess
	timer               *time.Timer
	output              chan []byte
	stopping            chan struct{}
	done                chan struct{}
	stop                sync.Once
	closeErr            error
	exit                TerminalExit
}

func newTerminalSession(process TerminalProcess, agentID string) *TerminalSession {
	return &TerminalSession{id: terminalIdentity(), agentID: agentID, ticket: terminalIdentity(), process: process, output: make(chan []byte, 64), stopping: make(chan struct{}), done: make(chan struct{})}
}

func (session *TerminalSession) Output() <-chan []byte { return session.output }

func (session *TerminalSession) Write(data []byte) (int, error) { return session.process.Write(data) }

func (session *TerminalSession) Resize(size TerminalSize) error { return session.process.Resize(size) }

func (session *TerminalSession) Close() error {
	session.stop.Do(func() {
		close(session.stopping)
		session.closeErr = session.process.Close()
	})
	return session.closeErr
}

func (session *TerminalSession) Shutdown(ctx context.Context) error {
	if err := session.Close(); err != nil {
		return err
	}
	return session.Exit(ctx).Error
}

func (session *TerminalSession) Exit(ctx context.Context) TerminalExit {
	select {
	case <-session.done:
		return session.exit
	case <-ctx.Done():
		return TerminalExit{Code: -1, Error: ctx.Err()}
	}
}

func (session *TerminalSession) run(release func() error, logger *slog.Logger) {
	readDone := make(chan error, 1)
	go func() { readDone <- session.readOutput() }()
	code, waitErr := session.process.Wait()
	readErr := <-readDone
	closeErr := session.Close()
	releaseErr := release()
	exitErr := errors.Join(waitErr, readErr, closeErr, releaseErr)
	if exitErr != nil {
		logger.Error("terminal closed with errors", "terminal", session.id, "error", exitErr)
	}
	session.exit = TerminalExit{Code: code, Error: exitErr}
	close(session.done)
}

func (session *TerminalSession) readOutput() error {
	defer close(session.output)
	buffer := make([]byte, 4096)
	for {
		length, err := session.process.Read(buffer)
		if length > 0 {
			select {
			case session.output <- append([]byte(nil), buffer[:length]...):
			case <-session.stopping:
			}
		}
		if err != nil {
			select {
			case <-session.stopping:
				return nil
			default:
				if errors.Is(err, io.EOF) {
					return nil
				}
				return err
			}
		}
	}
}
