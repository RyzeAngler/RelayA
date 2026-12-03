package restapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/suxuan/suxuan/src/backend/application"
)

type keyedLockEntry struct {
	mu   sync.Mutex
	refs int
}

// keyedLocker serializes concurrent mutations that share the same
// Idempotency-Key while allowing requests with distinct keys to proceed
// concurrently.
type keyedLocker struct {
	mu      sync.Mutex
	entries map[string]*keyedLockEntry
}

func (l *keyedLocker) Lock(key string) func() {
	l.mu.Lock()
	if l.entries == nil {
		l.entries = make(map[string]*keyedLockEntry)
	}
	entry, exists := l.entries[key]
	if !exists {
		entry = &keyedLockEntry{}
		l.entries[key] = entry
	}
	entry.refs++
	l.mu.Unlock()

	entry.mu.Lock()
	return func() {
		entry.mu.Unlock()
		l.mu.Lock()
		entry.refs--
		if entry.refs == 0 {
			delete(l.entries, key)
		}
		l.mu.Unlock()
	}
}

type mutationFunc func([]byte) (status int, data any, headers http.Header, err error)

func (s *Server) idempotentMutation(w http.ResponseWriter, r *http.Request, maxBody int64, requireJSON bool, operation mutationFunc) {
	key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if key == "" || len(key) > 200 {
		s.writeError(w, r, invalidArgument("Idempotency-Key is required", FieldError{Field: "Idempotency-Key", Reason: "required for write requests"}))
		return
	}
	if requireJSON {
		mediaType := strings.TrimSpace(strings.Split(r.Header.Get("Content-Type"), ";")[0])
		if mediaType != "application/json" {
			s.writeError(w, r, &APIError{Code: CodeUnsupportedMediaType, HTTPStatus: http.StatusUnsupportedMediaType, Message: "Content-Type must be application/json"})
			return
		}
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	if err != nil {
		s.writeError(w, r, invalidArgument("request body could not be read"))
		return
	}
	if int64(len(body)) > maxBody {
		s.writeError(w, r, &APIError{Code: CodeInvalidArgument, HTTPStatus: http.StatusRequestEntityTooLarge, Message: "request body is too large"})
		return
	}
	digest := sha256.Sum256(body)
	hash := hex.EncodeToString(digest[:])
	if s.idempotency != nil {
		unlock := s.idempotencyLocks.Lock(key)
		defer unlock()
		record, created, beginErr := s.idempotency.BeginIdempotency(r.Context(), application.IdempotencyRecord{
			Key: key, Method: r.Method, Path: r.URL.Path, RequestHash: hash, CreatedAt: time.Now().UTC(),
		})
		if beginErr != nil {
			s.writeError(w, r, beginErr)
			return
		}
		if !created {
			if record.Method != r.Method || record.Path != r.URL.Path || record.RequestHash != hash {
				s.writeError(w, r, application.ErrIdempotencyConflict)
				return
			}
			switch record.State {
			case application.IdempotencyStateCompleted:
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				w.Header().Set("Idempotency-Replayed", "true")
				w.WriteHeader(record.HTTPStatus)
				_, _ = w.Write(record.ResponseJSON)
				return
			case application.IdempotencyStateProcessing:
				s.writeError(w, r, application.ErrIdempotencyInProgress)
				return
			default:
				s.writeError(w, r, fmt.Errorf("idempotency key %s has invalid state %q", key, record.State))
				return
			}
		}
	}
	status, data, headers, operationErr := operation(body)
	var envelope Envelope
	if operationErr != nil {
		mapped := mapError(operationErr)
		status = mapped.HTTPStatus
		envelope = failureEnvelope(requestID(r), mapped)
	} else {
		envelope = successEnvelope(requestID(r), data)
	}
	encoded, encodeErr := encodeEnvelope(envelope)
	if encodeErr != nil {
		s.writeError(w, r, encodeErr)
		return
	}
	if s.idempotency != nil {
		record := application.IdempotencyRecord{Key: key, Method: r.Method, Path: r.URL.Path, RequestHash: hash, State: application.IdempotencyStateCompleted, HTTPStatus: status, ResponseJSON: encoded}
		if err := s.idempotency.CompleteIdempotency(context.WithoutCancel(r.Context()), record); err != nil {
			s.config.Logger.Error("persist idempotency response", "request_id", requestID(r), "error", err)
			s.writeError(w, r, fmt.Errorf("persist idempotency response: %w", err))
			return
		}
	}
	for name, values := range headers {
		for _, value := range values {
			w.Header().Add(name, value)
		}
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(encoded)
}
