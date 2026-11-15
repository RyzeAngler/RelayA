// Package localrpc implements the local newline-delimited JSON-RPC server.
package localrpc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"

	"github.com/relaya/relaya/src/backend/pkg/localapi"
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
	defer listener.Close()
	defer cleanupEndpoint(listener, s.Endpoint)

	go func() {
		<-ctx.Done()
		_ = listener.Close()
	}()

	for {
		connection, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("accept localrpc connection: %w", err)
		}
		go s.handleConnection(ctx, connection)
	}
}

func (s *Server) handleConnection(ctx context.Context, connection net.Conn) {
	defer connection.Close()
	scanner := bufio.NewScanner(connection)
	scanner.Buffer(make([]byte, 4096), 4*1024*1024)
	encoder := json.NewEncoder(connection)
	for scanner.Scan() {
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
