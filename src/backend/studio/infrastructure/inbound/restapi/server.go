// Package restapi serves the private loopback-only Studio HTTP API.
package restapi

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/suxuan/suxuan/src/backend/pkg/httpcors"
	"github.com/suxuan/suxuan/src/backend/studio/application"
)

// Config binds the local endpoint to one UI origin and one session credential.
type Config struct {
	Address       string
	Token         string
	AllowedOrigin string
	Logger        *slog.Logger
}

// Server exposes local agent discovery and background-service management.
type Server struct {
	config   Config
	health   application.HealthChecker
	handler  http.Handler
	runtime  Runtime
	requests *requestLifecycle
}

// New requires all dependencies and rejects non-loopback addresses.
func New(config Config, health application.HealthChecker, runtime Runtime) (*Server, error) {
	if health == nil || config.Logger == nil || config.Token == "" ||
		runtime.Catalog == nil || runtime.Services == nil || runtime.Events == nil ||
		runtime.Memory == nil || runtime.Workspace == nil || runtime.Usage == nil || runtime.Diffs == nil || runtime.Planning == nil || runtime.Scheduler == nil {
		return nil, errors.New("studio health checker, runtime dependencies, logger and API token are required")
	}
	host, portText, err := net.SplitHostPort(config.Address)
	port, portErr := strconv.Atoi(portText)
	if err != nil || host != "127.0.0.1" || portErr != nil || port < 1 || port > 65535 {
		return nil, errors.New("studio REST address must be 127.0.0.1 with a valid port")
	}
	if config.AllowedOrigin == "" {
		config.AllowedOrigin = "http://" + config.Address
	}
	cors, err := httpcors.New(config.AllowedOrigin)
	if err != nil {
		return nil, fmt.Errorf("configure studio CORS: %w", err)
	}
	s := &Server{config: config, health: health, runtime: runtime, requests: new(requestLifecycle)}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/studio/v1/health", s.healthHandler)
	mux.HandleFunc("GET /api/studio/v1/events", s.eventsHandler)
	s.registerRuntimeRoutes(mux)
	s.registerWorkspaceRoutes(mux)
	s.registerPlanRoutes(mux)
	s.registerNativeInteractionRoutes(mux)
	s.registerMemoryRoutes(mux)
	s.registerUsageRoutes(mux)
	s.registerTerminalRoutes(mux)
	admitted := s.requests.handler(mux, func(w http.ResponseWriter, _ *http.Request) {
		s.writeJSON(w, http.StatusServiceUnavailable, 10005, "studio server is shutting down", nil)
	})
	s.handler = s.hostMiddleware(cors(s.authMiddleware(admitted, mux)))
	return s, nil
}

// Handler exposes the same security boundary used by Serve.
func (s *Server) Handler() http.Handler { return s.handler }

// Serve waits for in-flight requests to close during context cancellation.
func (s *Server) Serve(ctx context.Context) (result error) {
	defer s.requests.closeAndWait()
	listener, err := net.Listen("tcp", s.config.Address)
	if err != nil {
		return fmt.Errorf("listen studio REST: %w", err)
	}
	serveCtx, cancel := context.WithCancel(ctx)
	server := &http.Server{
		Handler: s.handler, ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second,
		BaseContext: func(net.Listener) context.Context { return serveCtx },
	}
	defer func() { s.requests.close(); cancel(); result = errors.Join(result, server.Close()) }()
	shutdownDone := make(chan error, 1)
	stop := context.AfterFunc(serveCtx, func() {
		s.requests.close()
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		shutdownErr := server.Shutdown(shutdownCtx)
		if shutdownErr != nil {
			shutdownErr = errors.Join(shutdownErr, server.Close())
		}
		shutdownDone <- shutdownErr
	})
	serveErr := server.Serve(listener)
	s.requests.close()
	cancel()
	if !stop() {
		if shutdownErr := <-shutdownDone; shutdownErr != nil {
			return fmt.Errorf("shutdown studio REST: %w", shutdownErr)
		}
	}
	if errors.Is(serveErr, http.ErrServerClosed) {
		return ctx.Err()
	}
	return fmt.Errorf("serve studio REST: %w", serveErr)
}

func (s *Server) hostMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != s.config.Address {
			w.Header().Add("Vary", "Origin")
			s.writeJSON(w, http.StatusForbidden, 10003, "request host is not allowed", nil)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) authMiddleware(next http.Handler, mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, pattern := mux.Handler(r)
		if r.Method == http.MethodGet && pattern == terminalSocketRoute {
			next.ServeHTTP(w, r)
			return
		}
		expected := "Bearer " + s.config.Token
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte(expected)) != 1 {
			s.writeJSON(w, http.StatusUnauthorized, 10002, "invalid local session credential", nil)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) healthHandler(w http.ResponseWriter, r *http.Request) {
	if err := s.health.CheckHealth(r.Context()); err != nil {
		s.config.Logger.Error("studio health check failed", "error", err)
		s.writeJSON(w, http.StatusServiceUnavailable, 10005, "studio database is unavailable", nil)
		return
	}
	s.writeJSON(w, http.StatusOK, 0, "OK", map[string]string{"status": "ok", "service": "suxuan-studio"})
}

func (s *Server) writeJSON(w http.ResponseWriter, status, code int, message string, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    any    `json:"data"`
	}{code, message, data}); err != nil {
		s.config.Logger.Debug("write studio response failed", "error", err)
	}
}
