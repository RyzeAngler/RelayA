package localrpc

import (
	"context"
	"errors"
	"sync"

	"github.com/relaya/relaya/src/backend/pkg/localapi"
)

// MethodHandler handles one named Local API method.
type MethodHandler func(context.Context, localapi.Request) (any, *localapi.Error)

// Router dispatches Local API methods without coupling transport to use cases.
type Router struct {
	mu       sync.RWMutex
	handlers map[string]MethodHandler
}

// NewRouter constructs an empty method router.
func NewRouter() *Router {
	return &Router{handlers: make(map[string]MethodHandler)}
}

// Register adds or replaces a method handler.
func (r *Router) Register(method string, handler MethodHandler) error {
	if method == "" || handler == nil {
		return errors.New("localrpc method and handler are required")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.handlers[method] = handler
	return nil
}

// Handle validates and dispatches one JSON-RPC request.
func (r *Router) Handle(ctx context.Context, request localapi.Request) (any, *localapi.Error) {
	if request.JSONRPC != "2.0" {
		return nil, &localapi.Error{Code: "INVALID_REQUEST", Message: "jsonrpc must be 2.0"}
	}
	r.mu.RLock()
	handler, ok := r.handlers[request.Method]
	r.mu.RUnlock()
	if !ok {
		return nil, &localapi.Error{Code: "METHOD_NOT_FOUND", Message: request.Method}
	}
	return handler(ctx, request)
}

var _ Handler = (*Router)(nil)
