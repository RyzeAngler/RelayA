// Package localrpc provides Studio's private lifecycle and read-only JSON-RPC endpoint.
package localrpc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"sync"
	"time"

	"github.com/suxuan/suxuan/src/backend/pkg/localapi"
	"github.com/suxuan/suxuan/src/backend/studio/application"
)

// Server owns its listener and all active connections until Serve returns.
type Server struct {
	endpoint string
	health   application.HealthChecker
	shutdown context.CancelFunc
	logger   *slog.Logger
	reader   application.StudioReadOnlyReader
}

// New requires an endpoint, health use case, shutdown callback, and logger.
func New(endpoint string, health application.HealthChecker, shutdown context.CancelFunc, logger *slog.Logger) (*Server, error) {
	if endpoint == "" || health == nil || shutdown == nil || logger == nil {
		return nil, errors.New("studio IPC endpoint, health checker, shutdown and logger are required")
	}
	return &Server{endpoint: endpoint, health: health, shutdown: shutdown, logger: logger}, nil
}

// NewReadOnly constructs the production endpoint with complete read dependencies.
func NewReadOnly(endpoint string, health application.HealthChecker, reader application.StudioReadOnlyReader, shutdown context.CancelFunc, logger *slog.Logger) (*Server, error) {
	if reader == nil {
		return nil, errors.New("studio read-only reader is required")
	}
	server, err := New(endpoint, health, shutdown, logger)
	if err != nil {
		return nil, err
	}
	server.reader = reader
	return server, nil
}

// Serve blocks until cancellation and waits for connection handlers to finish.
func (s *Server) Serve(ctx context.Context) error {
	listener, err := listenEndpoint(s.endpoint)
	if err != nil {
		return fmt.Errorf("listen studio IPC: %w", err)
	}
	ctx, cancel := context.WithCancel(ctx)
	var handlers sync.WaitGroup
	defer handlers.Wait()
	defer cancel()
	defer s.closeListener(listener)
	stop := context.AfterFunc(ctx, func() { s.closeListener(listener) })
	defer stop()
	for {
		connection, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("accept studio IPC: %w", err)
		}
		handlers.Add(1)
		go func() {
			defer handlers.Done()
			s.handleConnection(ctx, connection)
		}()
	}
}

func (s *Server) closeListener(listener net.Listener) {
	if err := listener.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
		s.logger.Error("close studio IPC listener failed", "error", err)
	}
}

func (s *Server) handleConnection(ctx context.Context, connection net.Conn) {
	closeConnection := func() {
		if err := connection.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			s.logger.Debug("close studio IPC connection failed", "error", err)
		}
	}
	defer closeConnection()
	stop := context.AfterFunc(ctx, closeConnection)
	defer stop()
	if err := connection.SetDeadline(time.Now().Add(30 * time.Second)); err != nil {
		s.logger.Error("set studio IPC deadline failed", "error", err)
		return
	}
	scanner := bufio.NewScanner(connection)
	scanner.Buffer(make([]byte, 4096), 64*1024)
	if !scanner.Scan() {
		if err := scanner.Err(); err != nil && ctx.Err() == nil {
			s.logger.Debug("read studio IPC request failed", "error", err)
		}
		return
	}
	var request localapi.Request
	var response localapi.Response
	var shutdown bool
	if err := json.Unmarshal(scanner.Bytes(), &request); err != nil {
		response = localapi.Response{JSONRPC: "2.0", Error: &localapi.Error{Code: "INVALID_JSON", Message: "invalid JSON request"}}
	} else {
		requestCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
		response, shutdown = s.respond(requestCtx, request)
		cancel()
	}
	if err := json.NewEncoder(connection).Encode(response); err != nil {
		s.logger.Debug("write studio IPC response failed", "error", err)
		return
	}
	if shutdown {
		s.shutdown()
	}
}

func (s *Server) respond(ctx context.Context, request localapi.Request) (localapi.Response, bool) {
	response := localapi.Response{JSONRPC: "2.0", ID: request.ID}
	if request.JSONRPC != "2.0" || request.ID == "" {
		response.Error = &localapi.Error{Code: "INVALID_REQUEST", Message: "JSON-RPC 2.0 request ID is required"}
		return response, false
	}
	switch request.Method {
	case "system.health":
		if err := s.health.CheckHealth(ctx); err != nil {
			s.logger.Error("studio IPC health check failed", "error", err)
			response.Error = &localapi.Error{Code: "UNAVAILABLE", Message: "studio database is unavailable"}
		} else {
			response.Result = map[string]string{"status": "ok", "service": "suxuan-studio"}
		}
	case "studio.read_consensus", "studio.read_messages", "studio.read_git_diff":
		response.Result, response.Error = s.readMethod(ctx, request)
	case "system.shutdown":
		response.Result = map[string]string{"status": "shutting_down"}
		return response, true
	default:
		response.Error = &localapi.Error{Code: "METHOD_NOT_FOUND", Message: "unknown studio method"}
	}
	return response, false
}
