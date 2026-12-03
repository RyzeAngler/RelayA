// Package localrpc implements the local newline-delimited JSON-RPC server.
package localrpc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/suxuan/suxuan/src/backend/pkg/localapi"
)

// Handler handles one local API method.
type Handler interface {
	Handle(context.Context, localapi.Request) (any, *localapi.Error)
}

// Server serves local API requests over the platform's private local endpoint.
type Server struct {
	Endpoint string
	Handler  Handler
}

// Serve starts the server until ctx is cancelled or the listener fails.
func (s *Server) Serve(ctx context.Context) error {
	if s.Endpoint == "" || s.Handler == nil {
		return errors.New("localrpc endpoint and handler are required")
	}
	listener, err := listenEndpoint(s.Endpoint)
	if err != nil {
		return fmt.Errorf("listen localrpc: %w", err)
	}
	ctx, cancel := context.WithCancel(ctx)
	var handlers sync.WaitGroup
	defer handlers.Wait()
	defer cleanupEndpoint(listener, s.Endpoint)
	defer cancel()
	defer listener.Close()
	stop := context.AfterFunc(ctx, func() { _ = listener.Close() })
	defer stop()

	for {
		connection, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("accept localrpc connection: %w", err)
		}
		handlers.Add(1)
		go func() {
			defer handlers.Done()
			s.handleConnection(ctx, connection)
		}()
	}
}

func (s *Server) handleConnection(ctx context.Context, connection net.Conn) {
	defer connection.Close()
	stop := context.AfterFunc(ctx, func() {
		// Interrupt idle/partial reads immediately. A shutdown handler can cancel
		// its own parent, so allow its admitted response a bounded write window.
		_ = connection.SetReadDeadline(time.Now())
		_ = connection.SetWriteDeadline(time.Now().Add(time.Second))
	})
	defer stop()
	scanner := bufio.NewScanner(connection)
	scanner.Buffer(make([]byte, 4096), 4*1024*1024)
	encoder := json.NewEncoder(connection)
	for scanner.Scan() {
		if ctx.Err() != nil {
			return
		}
		var request localapi.Request
		if err := json.Unmarshal(scanner.Bytes(), &request); err != nil {
			_ = encoder.Encode(localapi.Response{JSONRPC: "2.0", Error: &localapi.Error{Code: "INVALID_JSON", Message: err.Error()}})
			continue
		}
		result, apiError := s.Handler.Handle(ctx, request)
		response := localapi.Response{JSONRPC: "2.0", ID: request.ID, Result: result, Error: apiError}
		if err := encoder.Encode(response); err != nil {
			return
		}
	}
}
