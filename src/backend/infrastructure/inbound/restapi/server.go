package restapi

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"

	"github.com/suxuan/suxuan/src/backend/application"
	"github.com/suxuan/suxuan/src/backend/domain/identity"
	"github.com/suxuan/suxuan/src/backend/pkg/httpcors"
)

type EventSource interface {
	SubscribeResources(afterID string, buffer int) ([]application.ResourceEvent, <-chan application.ResourceEvent, func(), bool)
}

type Config struct {
	Address         string
	Token           string
	StaticDir       string
	AppVersion      string
	ProtocolVersion string
	AllowedOrigin   string
	Logger          *slog.Logger
}

type Server struct {
	config           Config
	service          DesktopFacade
	idempotency      application.IdempotencyRepository
	idempotencyLocks keyedLocker
	events           EventSource
	handler          http.Handler
}

func New(config Config, service DesktopFacade, idempotency application.IdempotencyRepository, events EventSource) *Server {
	if config.Logger == nil {
		config.Logger = slog.Default()
	}
	server := &Server{config: config, service: service, idempotency: idempotency, events: events}
	server.handler = server.routes()
	return server
}

func (s *Server) Handler() http.Handler { return s.handler }

func (s *Server) Serve(ctx context.Context) error {
	if s.config.Address == "" {
		return errors.New("REST address is required")
	}
	if s.config.Token == "" {
		return errors.New("REST API token is required")
	}
	host, _, err := net.SplitHostPort(s.config.Address)
	if err != nil || host != "127.0.0.1" {
		return errors.New("REST server must bind to 127.0.0.1")
	}
	if s.config.AllowedOrigin != "" {
		if err := httpcors.ValidateOrigin(s.config.AllowedOrigin); err != nil {
			return fmt.Errorf("REST allowed origin: %w", err)
		}
	}
	listener, err := net.Listen("tcp", s.config.Address)
	if err != nil {
		return fmt.Errorf("listen Hub REST: %w", err)
	}
	return s.serveHTTP(ctx, listener)
}

func (s *Server) serveHTTP(ctx context.Context, listener net.Listener) (result error) {
	requests := new(requestLifecycle)
	defer requests.closeAndWait()
	serveCtx, cancel := context.WithCancel(ctx)
	httpServer := &http.Server{
		Handler:           requests.handler(s.handler),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second,
		WriteTimeout: 0, IdleTimeout: 60 * time.Second,
		BaseContext: func(net.Listener) context.Context { return serveCtx },
	}
	defer func() { requests.close(); cancel(); result = errors.Join(result, httpServer.Close()) }()
	shutdownDone := make(chan error, 1)
	stop := context.AfterFunc(serveCtx, func() {
		requests.close()
		shutdownCtx, stopShutdown := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer stopShutdown()
		shutdownErr := httpServer.Shutdown(shutdownCtx)
		if shutdownErr != nil {
			shutdownErr = errors.Join(shutdownErr, httpServer.Close())
		}
		shutdownDone <- shutdownErr
	})
	serveErr := httpServer.Serve(listener)
	requests.close()
	cancel()
	if !stop() {
		if shutdownErr := <-shutdownDone; shutdownErr != nil {
			return fmt.Errorf("shutdown Hub REST: %w", shutdownErr)
		}
	}
	if errors.Is(serveErr, http.ErrServerClosed) {
		return ctx.Err()
	}
	return fmt.Errorf("serve Hub REST: %w", serveErr)
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/health", s.health)
	mux.HandleFunc("/api/v1/local-node", s.localNode)
	mux.HandleFunc("/api/v1/overview", s.overview)
	mux.HandleFunc("/api/v1/team/members", s.teamMembers)
	mux.HandleFunc("/api/v1/team/members/{person_id}", s.teamMember)
	mux.HandleFunc("/api/v1/tasks", s.tasks)
	mux.HandleFunc("/api/v1/tasks/{task_id}", s.taskResource)
	mux.HandleFunc("/api/v1/tasks/{task_id}/attempts", s.taskAttempts)
	mux.HandleFunc("/api/v1/tasks/{task_id}/accept-and-execute", s.taskAcceptAndExecute)
	mux.HandleFunc("/api/v1/tasks/{task_id}/cancel", s.cancelTask)
	mux.HandleFunc("/api/v1/local-agents", s.localAgents)
	mux.HandleFunc("/api/v1/local-agents/{agent_id}", s.localAgent)
	mux.HandleFunc("/api/v1/agent-detections", s.agentDetections)
	mux.HandleFunc("/api/v1/settings", s.settings)
	mux.HandleFunc("/api/v1/connection", s.connection)
	mux.HandleFunc("/api/v1/profile/avatar", s.avatar)
	mux.HandleFunc("/api/v1/media/{media_id}", s.media)
	mux.HandleFunc("/api/v1/artifacts/{artifact_id}", s.artifact)
	mux.HandleFunc("/api/v1/events/stream", s.eventStream)
	if s.config.StaticDir == "" {
		mux.HandleFunc("/", s.notFound)
	} else {
		mux.HandleFunc("/", s.staticFile)
	}
	return s.recoverMiddleware(s.requestIDMiddleware(s.corsMiddleware(s.authMiddleware(mux))))
}

// staticFile serves the packaged React application and falls back to
// index.html for client-side routes. API routes are registered separately
// above, so the desktop bundle can use the same origin for UI and API calls.
func (s *Server) staticFile(w http.ResponseWriter, r *http.Request) {
	if isAPIPath(r.URL.Path) {
		s.notFound(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", http.MethodGet+", "+http.MethodHead)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	relative := filepath.Clean(filepath.FromSlash(strings.TrimPrefix(r.URL.Path, "/")))
	if relative == ".." || strings.HasPrefix(relative, ".."+string(os.PathSeparator)) {
		http.NotFound(w, r)
		return
	}
	if relative == "." || relative == "" {
		relative = "index.html"
	}

	candidate := filepath.Join(s.config.StaticDir, relative)
	if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
		http.ServeFile(w, r, candidate)
		return
	}
	if filepath.Ext(relative) != "" {
		http.NotFound(w, r)
		return
	}
	http.ServeFile(w, r, filepath.Join(s.config.StaticDir, "index.html"))
}

type contextKey string

const requestIDKey contextKey = "request-id"

func (s *Server) requestIDMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestID := r.Header.Get("X-Request-ID")
		if requestID == "" || len(requestID) > 128 {
			requestID = "req_" + string(identity.NewEventID())
		}
		w.Header().Set("X-Request-ID", requestID)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), requestIDKey, requestID)))
	})
}

func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/health" {
			next.ServeHTTP(w, r)
			return
		}
		// The packaged SPA and its assets must be loadable before frontend code
		// can attach the API token to fetch requests. API routes remain protected
		// by the token below.
		if s.config.StaticDir != "" && !isAPIPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		if !s.localOriginAllowed(r) {
			value := &APIError{Code: CodeForbidden, HTTPStatus: http.StatusForbidden, Message: "request origin is not allowed"}
			writeEnvelope(w, value.HTTPStatus, failureEnvelope(requestID(r), value))
			return
		}
		if s.config.Token == "" {
			value := &APIError{Code: CodeUnauthenticated, HTTPStatus: http.StatusUnauthorized, Message: "local session credential is unavailable"}
			writeEnvelope(w, value.HTTPStatus, failureEnvelope(requestID(r), value))
			return
		}
		expected := "Bearer " + s.config.Token
		provided := r.Header.Get("Authorization")
		if len(expected) != len(provided) || subtle.ConstantTimeCompare([]byte(expected), []byte(provided)) != 1 {
			value := &APIError{Code: CodeUnauthenticated, HTTPStatus: http.StatusUnauthorized, Message: "invalid local session credential"}
			writeEnvelope(w, value.HTTPStatus, failureEnvelope(requestID(r), value))
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isAPIPath(path string) bool {
	return path == "/api" || strings.HasPrefix(path, "/api/")
}

func (s *Server) localOriginAllowed(r *http.Request) bool {
	if s.config.Address == "" {
		return true
	}
	host, port, err := net.SplitHostPort(s.config.Address)
	if err != nil {
		return false
	}
	if r.Host != net.JoinHostPort(host, port) {
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	allowedOrigin := s.config.AllowedOrigin
	if allowedOrigin == "" {
		allowedOrigin = "http://" + net.JoinHostPort(host, port)
	}
	return origin == allowedOrigin
}

func (s *Server) recoverMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if recovered := recover(); recovered != nil {
				s.config.Logger.Error("REST handler panic", "request_id", requestID(r), "panic", recovered, "stack", string(debug.Stack()))
				value := &APIError{Code: CodeInternalError, HTTPStatus: http.StatusInternalServerError, Message: "internal server error"}
				writeEnvelope(w, value.HTTPStatus, failureEnvelope(requestID(r), value))
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func requestID(r *http.Request) string {
	value, _ := r.Context().Value(requestIDKey).(string)
	if value == "" {
		return "unknown"
	}
	return value
}

func (s *Server) requireMethod(w http.ResponseWriter, r *http.Request, allowed ...string) bool {
	for _, method := range allowed {
		if r.Method == method {
			return true
		}
	}
	w.Header().Set("Allow", strings.Join(allowed, ", "))
	value := &APIError{Code: CodeMethodNotAllowed, HTTPStatus: http.StatusMethodNotAllowed, Message: "method not allowed"}
	writeEnvelope(w, value.HTTPStatus, failureEnvelope(requestID(r), value))
	return false
}

func (s *Server) notFound(w http.ResponseWriter, r *http.Request) {
	value := &APIError{Code: CodeResourceNotFound, HTTPStatus: http.StatusNotFound, Message: "route not found"}
	writeEnvelope(w, value.HTTPStatus, failureEnvelope(requestID(r), value))
}

func (s *Server) writeError(w http.ResponseWriter, r *http.Request, err error) {
	value := mapError(err)
	if value.Code == CodeInternalError {
		s.config.Logger.Error("REST request failed", "request_id", requestID(r), "method", r.Method, "path", r.URL.Path, "error", err)
	}
	writeEnvelope(w, value.HTTPStatus, failureEnvelope(requestID(r), value))
}

func invalidArgument(message string, details ...FieldError) *APIError {
	return &APIError{Code: CodeInvalidArgument, HTTPStatus: http.StatusBadRequest, Message: message, Details: details}
}

func invalidJSON(err error) *APIError {
	return &APIError{Code: CodeInvalidJSON, HTTPStatus: http.StatusBadRequest, Message: fmt.Sprintf("invalid JSON: %v", err)}
}
