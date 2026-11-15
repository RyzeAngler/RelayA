package restapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/relaya/relaya/src/backend/application"
	"github.com/relaya/relaya/src/backend/domain/identity"
	"github.com/relaya/relaya/src/backend/domain/task"
)

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	if !s.requireMethod(w, r, http.MethodGet) {
		return
	}
	writeEnvelope(w, http.StatusOK, successEnvelope(requestID(r), map[string]any{
		"status": "online", "api_version": "v1", "protocol_version": s.config.ProtocolVersion,
		"app_version": s.config.AppVersion, "server_time": time.Now().UTC(),
	}))
}

func (s *Server) localNode(w http.ResponseWriter, r *http.Request) {
	if !s.requireMethod(w, r, http.MethodGet) {
		return
	}
	value, err := s.service.LocalNode(r.Context())
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeEnvelope(w, http.StatusOK, successEnvelope(requestID(r), value))
}

func (s *Server) overview(w http.ResponseWriter, r *http.Request) {
	if !s.requireMethod(w, r, http.MethodGet) {
		return
	}
	recent, err := queryInt(r, "recent_task_limit", 5, 1, 20)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	online, err := queryInt(r, "online_member_limit", 6, 1, 20)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	value, err := s.service.Overview(r.Context(), recent, online)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeEnvelope(w, http.StatusOK, successEnvelope(requestID(r), value))
}

func (s *Server) teamMembers(w http.ResponseWriter, r *http.Request) {
	if !s.requireMethod(w, r, http.MethodGet) {
		return
	}
	page, err := queryInt(r, "page", 1, 1, int(^uint(0)>>1))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	pageSize, err := queryInt(r, "page_size", 20, 1, 100)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	filter := application.TeamMemberFilter{Query: r.URL.Query().Get("query"), PresenceStatus: r.URL.Query().Get("presence_status"), Page: page, PageSize: pageSize, Sort: r.URL.Query().Get("sort")}
	if raw := r.URL.Query().Get("can_receive_tasks"); raw != "" {
		parsed, parseErr := strconv.ParseBool(raw)
		if parseErr != nil {
			s.writeError(w, r, invalidArgument("can_receive_tasks must be a boolean", FieldError{Field: "can_receive_tasks", Reason: "must be true or false"}))
			return
		}
		filter.CanReceiveTasks = &parsed
	}
	value, err := s.service.TeamMembers(r.Context(), filter)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeEnvelope(w, http.StatusOK, successEnvelope(requestID(r), value))
}

func (s *Server) teamMember(w http.ResponseWriter, r *http.Request) {
	if !s.requireMethod(w, r, http.MethodGet) {
		return
	}
	value, err := s.service.TeamMember(r.Context(), r.PathValue("person_id"))
	if err != nil {
		if errors.Is(err, application.ErrNotFound) {
			err = &APIError{Code: CodeMemberNotFound, HTTPStatus: http.StatusNotFound, Message: "team member not found"}
		}
		s.writeError(w, r, err)
		return
	}
	writeEnvelope(w, http.StatusOK, successEnvelope(requestID(r), value))
}

func (s *Server) tasks(w http.ResponseWriter, r *http.Request) {
	if !s.requireMethod(w, r, http.MethodGet) {
		return
	}
	page, err := queryInt(r, "page", 1, 1, int(^uint(0)>>1))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	pageSize, err := queryInt(r, "page_size", 20, 1, 100)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	groups := splitCSV(r.URL.Query().Get("status_group"))
	filter := application.TaskListFilter{Mailbox: r.URL.Query().Get("mailbox"), StatusGroups: groups, Page: page, PageSize: pageSize, Sort: r.URL.Query().Get("sort")}
	value, err := s.service.Tasks(r.Context(), filter)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeEnvelope(w, http.StatusOK, successEnvelope(requestID(r), value))
}

func (s *Server) taskResource(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.getTask(w, r)
	case http.MethodPatch:
		s.patchTask(w, r)
	default:
		s.requireMethod(w, r, http.MethodGet, http.MethodPatch)
	}
}

func (s *Server) getTask(w http.ResponseWriter, r *http.Request) {
	include := false
	for _, value := range splitCSV(r.URL.Query().Get("include")) {
		if value == "eligible_agents" {
			include = true
		} else {
			s.writeError(w, r, invalidArgument("unsupported include value", FieldError{Field: "include", Reason: value}))
			return
		}
	}
	value, err := s.service.Task(r.Context(), r.PathValue("task_id"), include)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	w.Header().Set("ETag", quoteRevision(value.Revision))
	writeEnvelope(w, http.StatusOK, successEnvelope(requestID(r), value))
}

func (s *Server) patchTask(w http.ResponseWriter, r *http.Request) {
	expected, err := parseIfMatch(r)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	s.idempotentMutation(w, r, 64*1024, true, func(body []byte) (int, any, http.Header, error) {
		var request struct {
			Status string `json:"status"`
		}
		if err := decodeJSON(body, &request); err != nil {
			return 0, nil, nil, invalidJSON(err)
		}
		decision := application.TaskDecision{Status: task.Status(request.Status), ExpectedRevision: expected}
		value, err := s.service.DecideTask(r.Context(), identity.TaskID(r.PathValue("task_id")), decision)
		if err != nil {
			return 0, nil, nil, err
		}
		headers := make(http.Header)
		headers.Set("ETag", quoteRevision(value.Revision))
		return http.StatusOK, value, headers, nil
	})
}

func (s *Server) taskAttempts(w http.ResponseWriter, r *http.Request) {
	if !s.requireMethod(w, r, http.MethodPost) {
		return
	}
	expected, err := parseIfMatch(r)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	s.idempotentMutation(w, r, 64*1024, true, func(body []byte) (int, any, http.Header, error) {
		var request struct {
			AgentID          string `json:"agent_id"`
			LocalProjectPath string `json:"local_project_path"`
		}
		if err := decodeJSON(body, &request); err != nil {
			return 0, nil, nil, invalidJSON(err)
		}
		value, err := s.service.ExecuteTask(
			r.Context(),
			identity.TaskID(r.PathValue("task_id")),
			identity.AgentID(request.AgentID),
			request.LocalProjectPath,
			expected,
		)
		if err != nil {
			return 0, nil, nil, err
		}
		headers := make(http.Header)
		headers.Set("ETag", quoteRevision(value.Revision))
		return http.StatusOK, value, headers, nil
	})
}

func (s *Server) cancelTask(w http.ResponseWriter, r *http.Request) {
	if !s.requireMethod(w, r, http.MethodPost) {
		return
	}
	s.idempotentMutation(w, r, 1, false, func([]byte) (int, any, http.Header, error) {
		value, err := s.service.CancelTask(r.Context(), identity.TaskID(r.PathValue("task_id")))
		return http.StatusOK, value, nil, err
	})
}

func (s *Server) localAgents(w http.ResponseWriter, r *http.Request) {
	if !s.requireMethod(w, r, http.MethodGet) {
		return
	}
	items, err := s.service.LocalAgents(r.Context(), r.URL.Query().Get("agent_type"), false)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeEnvelope(w, http.StatusOK, successEnvelope(requestID(r), map[string]any{"items": items, "checked_at": time.Now().UTC()}))
}

func (s *Server) localAgent(w http.ResponseWriter, r *http.Request) {
	if !s.requireMethod(w, r, http.MethodGet) {
		return
	}
	value, err := s.service.LocalAgent(r.Context(), r.PathValue("agent_id"))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeEnvelope(w, http.StatusOK, successEnvelope(requestID(r), value))
}

func (s *Server) agentDetections(w http.ResponseWriter, r *http.Request) {
	if !s.requireMethod(w, r, http.MethodPost) {
		return
	}
	s.idempotentMutation(w, r, 64*1024, true, func(body []byte) (int, any, http.Header, error) {
		var request struct {
			AgentTypes []string `json:"agent_types"`
		}
		if err := decodeJSON(body, &request); err != nil {
			return 0, nil, nil, invalidJSON(err)
		}
		value, err := s.service.DetectAgents(r.Context(), request.AgentTypes)
		return http.StatusCreated, value, nil, err
	})
}

func (s *Server) settings(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		value, err := s.service.Settings(r.Context())
		if err != nil {
			s.writeError(w, r, err)
			return
		}
		w.Header().Set("ETag", quoteRevision(value.Revision))
		writeEnvelope(w, http.StatusOK, successEnvelope(requestID(r), value))
	case http.MethodPatch:
		expected, err := parseIfMatch(r)
		if err != nil {
			s.writeError(w, r, err)
			return
		}
		s.idempotentMutation(w, r, 128*1024, true, func(body []byte) (int, any, http.Header, error) {
			var patch application.SettingsPatch
			if err := decodeJSON(body, &patch); err != nil {
				return 0, nil, nil, invalidJSON(err)
			}
			value, err := s.service.UpdateSettings(r.Context(), expected, patch)
			if err != nil {
				return 0, nil, nil, err
			}
			headers := make(http.Header)
			headers.Set("ETag", quoteRevision(value.Settings.Revision))
			return http.StatusOK, value, headers, nil
		})
	default:
		s.requireMethod(w, r, http.MethodGet, http.MethodPatch)
	}
}

// connection exposes the loopback desktop's LAN discovery state. The shared
// key is write-only; GET returns only its fingerprint.
func (s *Server) connection(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		value, err := s.service.Connection(r.Context())
		if err != nil {
			s.writeError(w, r, err)
			return
		}
		w.Header().Set("ETag", quoteRevision(value.Revision))
		writeEnvelope(w, http.StatusOK, successEnvelope(requestID(r), value))
	case http.MethodPatch:
		s.idempotentMutation(w, r, 8*1024, true, func(body []byte) (int, any, http.Header, error) {
			var patch application.ConnectionPatch
			if err := decodeJSON(body, &patch); err != nil {
				return 0, nil, nil, invalidJSON(err)
			}
			value, err := s.service.UpdateConnectionKey(r.Context(), patch.Key)
			if err != nil {
				return 0, nil, nil, err
			}
			headers := make(http.Header)
			headers.Set("ETag", quoteRevision(value.Revision))
			return http.StatusOK, value, headers, nil
		})
	case http.MethodDelete:
		s.idempotentMutation(w, r, 1, false, func([]byte) (int, any, http.Header, error) {
			value, err := s.service.ClearConnectionKey(r.Context())
			if err != nil {
				return 0, nil, nil, err
			}
			headers := make(http.Header)
			headers.Set("ETag", quoteRevision(value.Revision))
			return http.StatusOK, value, headers, nil
		})
	default:
		s.requireMethod(w, r, http.MethodGet, http.MethodPatch, http.MethodDelete)
	}
}

func (s *Server) avatar(w http.ResponseWriter, r *http.Request) {
	if !s.requireMethod(w, r, http.MethodPut) {
		return
	}
	mediaType := strings.TrimSpace(strings.Split(r.Header.Get("Content-Type"), ";")[0])
	if mediaType != "image/png" && mediaType != "image/jpeg" && mediaType != "image/webp" {
		s.writeError(w, r, &APIError{Code: CodeUnsupportedMediaType, HTTPStatus: http.StatusUnsupportedMediaType, Message: "unsupported avatar media type"})
		return
	}
	s.idempotentMutation(w, r, 5*1024*1024, false, func(body []byte) (int, any, http.Header, error) {
		value, err := s.service.PutAvatar(r.Context(), mediaType, body)
		return http.StatusOK, value, nil, err
	})
}

func (s *Server) media(w http.ResponseWriter, r *http.Request) {
	if !s.requireMethod(w, r, http.MethodGet) {
		return
	}
	value, err := s.service.Media(r.Context(), r.PathValue("media_id"))
	if err != nil {
		if errors.Is(err, application.ErrNotFound) {
			err = &APIError{Code: CodeMediaNotFound, HTTPStatus: http.StatusNotFound, Message: "media not found"}
		}
		s.writeError(w, r, err)
		return
	}
	etag := `"sha256-` + value.SHA256 + `"`
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", value.MIMEType)
	w.Header().Set("Content-Length", strconv.FormatInt(value.SizeBytes, 10))
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.Header().Set("ETag", etag)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(value.Content)
}

func (s *Server) artifact(w http.ResponseWriter, r *http.Request) {
	if !s.requireMethod(w, r, http.MethodGet) {
		return
	}
	value, err := s.service.Artifact(r.Context(), r.PathValue("artifact_id"))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	defer value.Content.Close()
	etag := `"sha256-` + value.SHA256 + `"`
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", value.MIMEType)
	w.Header().Set("Content-Length", strconv.FormatInt(value.SizeBytes, 10))
	w.Header().Set("Content-Disposition", `attachment; filename*=UTF-8''`+url.PathEscape(value.Name))
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.Header().Set("ETag", etag)
	http.ServeContent(w, r, value.Name, value.UpdatedAt, value.Content)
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
		s.writeError(w, r, invalidArgument("request body is too large"))
		return
	}
	digest := sha256.Sum256(body)
	hash := hex.EncodeToString(digest[:])
	if s.idempotency != nil {
		s.idempotencyMu.Lock()
		defer s.idempotencyMu.Unlock()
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

func queryInt(r *http.Request, name string, defaultValue, minimum, maximum int) (int, error) {
	raw := r.URL.Query().Get(name)
	if raw == "" {
		return defaultValue, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < minimum || value > maximum {
		return 0, invalidArgument(fmt.Sprintf("%s is out of range", name), FieldError{Field: name, Reason: fmt.Sprintf("must be between %d and %d", minimum, maximum)})
	}
	return value, nil
}

func parseIfMatch(r *http.Request) (uint64, error) {
	raw := strings.TrimSpace(r.Header.Get("If-Match"))
	if raw == "" || strings.HasPrefix(raw, "W/") {
		return 0, invalidArgument("If-Match is required", FieldError{Field: "If-Match", Reason: "a strong resource revision is required"})
	}
	raw = strings.Trim(raw, `"`)
	value, err := strconv.ParseUint(raw, 10, 64)
	if err != nil || value == 0 {
		return 0, invalidArgument("If-Match is invalid", FieldError{Field: "If-Match", Reason: "must contain a positive integer revision"})
	}
	return value, nil
}

func quoteRevision(value uint64) string { return `"` + strconv.FormatUint(value, 10) + `"` }

func splitCSV(value string) []string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	parts := strings.Split(value, ",")
	result := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			result = append(result, trimmed)
		}
	}
	return result
}

func decodeJSON(body []byte, target any) error {
	decoder := json.NewDecoder(strings.NewReader(string(body)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if decoder.Decode(&struct{}{}) != io.EOF {
		return errors.New("request body must contain one JSON value")
	}
	return nil
}
