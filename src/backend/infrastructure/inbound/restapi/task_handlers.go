package restapi

import (
	"context"
	"github.com/suxuan/suxuan/src/backend/application"
	"github.com/suxuan/suxuan/src/backend/domain/identity"
	"github.com/suxuan/suxuan/src/backend/domain/task"
	"net/http"
)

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
	s.taskExecution(w, r, s.service.ExecuteTask)
}

func (s *Server) taskAcceptAndExecute(w http.ResponseWriter, r *http.Request) {
	s.taskExecution(w, r, s.service.AcceptAndExecuteTask)
}

type taskExecutionAction func(context.Context, identity.TaskID, identity.AgentID, string, uint64) (application.TaskDetailView, error)

func (s *Server) taskExecution(w http.ResponseWriter, r *http.Request, execute taskExecutionAction) {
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
		value, err := execute(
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
