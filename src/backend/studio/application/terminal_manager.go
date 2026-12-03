package application

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"path/filepath"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

const terminalTicketLifetime = 30 * time.Second

var ErrTerminalTicket = errors.New("TERMINAL_TICKET_INVALID")

type TerminalOpened struct {
	ID        string `json:"terminal_id"`
	Path      string `json:"ws_path"`
	Command   string `json:"command"`
	SessionID string `json:"session_id"`
}

type TerminalSessionManager struct {
	leases   TerminalLeaseSource
	commands TerminalCommandResolver
	launcher TerminalLauncher
	logger   *slog.Logger
	mu       sync.Mutex
	sessions map[string]*TerminalSession
	byID     map[string]*TerminalSession
	closed   bool
	startup  sync.WaitGroup
}

func NewTerminalSessionManager(leases TerminalLeaseSource, commands TerminalCommandResolver, launcher TerminalLauncher, logger *slog.Logger) (*TerminalSessionManager, error) {
	if leases == nil || commands == nil || launcher == nil || logger == nil {
		return nil, errors.New("terminal manager requires leases, commands, launcher and logger")
	}
	return &TerminalSessionManager{leases: leases, commands: commands, launcher: launcher, logger: logger, sessions: make(map[string]*TerminalSession), byID: make(map[string]*TerminalSession)}, nil
}

func (manager *TerminalSessionManager) Open(ctx context.Context, agentID string, size TerminalSize) (opened TerminalOpened, result error) {
	if !size.Valid() {
		return opened, fmt.Errorf("%w: invalid terminal dimensions", chatroom.ErrInvalidArgument)
	}
	manager.mu.Lock()
	if manager.closed {
		manager.mu.Unlock()
		return opened, errors.New("terminal manager is shutting down")
	}
	manager.startup.Add(1)
	manager.mu.Unlock()
	defer manager.startup.Done()
	target, release, err := manager.leases.AcquireTerminal(ctx, agentID)
	if err != nil {
		return opened, err
	}
	defer func() {
		if release != nil {
			result = errors.Join(result, release())
		}
	}()
	command, err := manager.commands.ResolveTerminal(ctx, target)
	if err != nil {
		return opened, err
	}
	if command.Release != nil {
		leaseRelease := release
		release = func() error { return errors.Join(command.Release(), leaseRelease()) }
	}
	if err := ctx.Err(); err != nil {
		return opened, err
	}
	process, err := manager.launcher.Start(command, size)
	if err != nil {
		return opened, err
	}
	session := newTerminalSession(process, agentID)
	manager.register(session, release)
	release = nil
	path := "/api/studio/v1/terminals/" + session.id + "/ws?ticket=" + url.QueryEscape(session.ticket)
	return TerminalOpened{ID: session.id, Path: path, Command: filepath.Base(command.Executable), SessionID: target.Agent.ProviderSessionID}, nil
}

func (manager *TerminalSessionManager) register(session *TerminalSession, release func() error) {
	manager.mu.Lock()
	manager.sessions[session.id], manager.byID[session.id] = session, session
	session.timer = time.AfterFunc(terminalTicketLifetime, func() { manager.reapUnclaimed(session) })
	manager.mu.Unlock()
	go session.run(func() error {
		err := release()
		manager.mu.Lock()
		delete(manager.sessions, session.id)
		delete(manager.byID, session.id)
		session.timer.Stop()
		manager.mu.Unlock()
		return err
	}, manager.logger)
}

func (manager *TerminalSessionManager) Claim(id, ticket string) (*TerminalSession, error) {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	session := manager.byID[id]
	if manager.closed || session == nil || ticket == "" || subtle.ConstantTimeCompare([]byte(session.ticket), []byte(ticket)) != 1 {
		return nil, ErrTerminalTicket
	}
	delete(manager.byID, id)
	session.timer.Stop()
	return session, nil
}

func (manager *TerminalSessionManager) reapUnclaimed(session *TerminalSession) {
	manager.mu.Lock()
	if manager.byID[session.id] != session {
		manager.mu.Unlock()
		return
	}
	delete(manager.byID, session.id)
	manager.mu.Unlock()
	if err := session.Close(); err != nil {
		manager.logger.Error("expire unclaimed terminal", "terminal", session.id, "error", err)
	}
}

func (manager *TerminalSessionManager) CloseAgent(ctx context.Context, agentID string) error {
	manager.mu.Lock()
	var sessions []*TerminalSession
	for _, s := range manager.sessions {
		if s.agentID == agentID {
			sessions = append(sessions, s)
		}
	}
	manager.mu.Unlock()
	if len(sessions) == 0 {
		return chatroom.ErrNotFound
	}
	var result error
	for _, s := range sessions {
		result = errors.Join(result, s.Shutdown(ctx))
	}
	return result
}

func (manager *TerminalSessionManager) CloseViewer(ctx context.Context, id string) error {
	manager.mu.Lock()
	s := manager.sessions[id]
	delete(manager.byID, id)
	manager.mu.Unlock()
	if s == nil {
		return nil
	}
	return s.Shutdown(ctx)
}

func (manager *TerminalSessionManager) Shutdown(ctx context.Context) error {
	manager.mu.Lock()
	manager.closed = true
	manager.mu.Unlock()
	manager.startup.Wait()
	manager.mu.Lock()
	sessions := make([]*TerminalSession, 0, len(manager.sessions))
	for _, session := range manager.sessions {
		delete(manager.byID, session.id)
		session.timer.Stop()
		sessions = append(sessions, session)
	}
	manager.mu.Unlock()
	var result error
	for _, session := range sessions {
		result = errors.Join(result, session.Close())
	}
	for _, session := range sessions {
		result = errors.Join(result, session.Shutdown(ctx))
	}
	return result
}

func terminalIdentity() string {
	return uuid.NewString()
}
