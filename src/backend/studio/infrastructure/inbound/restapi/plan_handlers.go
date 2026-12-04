package restapi

import (
	"context"
	"net/http"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

type PlanEditor interface {
	Draft(context.Context, string, application.DraftPlanRequest) (chatroom.ExecutionPlan, error)
	List(context.Context, string) ([]chatroom.ExecutionPlan, error)
	Edit(context.Context, string, string, int64, []chatroom.PlanNode) (chatroom.ExecutionPlan, error)
	Configure(context.Context, string, application.OrchestrationPatch) (chatroom.Room, error)
	Artifact(context.Context, string, string, string) (string, error)
	ArtifactAt(context.Context, string, string, string, string) (string, error)
}
type PlanExecution interface {
	Recheck(context.Context, string, string, string, []string) (chatroom.ExecutionPlan, error)
	ReadSessionCanvas(context.Context, string, string) (chatroom.Canvas, error)
	ConfirmRevision(context.Context, string, string, int64) (chatroom.ExecutionPlan, error)
	Cancel(context.Context, string, string) (chatroom.ExecutionPlan, error)
	Resume(context.Context, string, string, string, string, string) (chatroom.ExecutionPlan, error)
}

func (s *Server) registerPlanRoutes(mux *http.ServeMux) {
	const room = "/api/studio/v1/rooms/{id}"
	const plans = room + "/plans"
	mux.HandleFunc("GET "+room+"/sessions/{session}/canvas", func(w http.ResponseWriter, r *http.Request) {
		canvas, err := s.runtime.Scheduler.ReadSessionCanvas(r.Context(), r.PathValue("id"), r.PathValue("session"))
		s.result(w, canvas, err)
	})
	mux.HandleFunc("PATCH "+room+"/orchestration", s.configureOrchestration)
	mux.HandleFunc("POST "+plans+"/draft", s.createDraft)
	mux.HandleFunc("GET "+plans, func(w http.ResponseWriter, r *http.Request) {
		values, err := s.runtime.Planning.List(r.Context(), r.PathValue("id"))
		s.result(w, map[string]any{"plans": values}, err)
	})
	mux.HandleFunc("PATCH "+plans+"/{plan}", s.editDraft)
	mux.HandleFunc("POST "+plans+"/{plan}/resume", s.resumePlan)
	mux.HandleFunc("POST "+plans+"/{plan}/confirm", s.confirmPlan)
	mux.HandleFunc("POST "+plans+"/{plan}/cancel", s.cancelPlan)
	mux.HandleFunc("GET "+plans+"/{plan}/nodes/{node}/artifact", func(w http.ResponseWriter, r *http.Request) {
		var content string
		var err error
		if path := r.URL.Query().Get("path"); path != "" {
			content, err = s.runtime.Planning.ArtifactAt(r.Context(), r.PathValue("id"), r.PathValue("plan"), r.PathValue("node"), path)
		} else {
			content, err = s.runtime.Planning.Artifact(r.Context(), r.PathValue("id"), r.PathValue("plan"), r.PathValue("node"))
		}
		s.result(w, map[string]string{"content": content}, err)
	})
}

func (s *Server) confirmPlan(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Revision int64 `json:"revision"`
	}
	if !s.decodeRuntimeInput(w, r, &input) {
		return
	}
	if input.Revision < 1 {
		s.writeJSON(w, http.StatusBadRequest, 10001, "确认时需要提供已审阅的 revision", nil)
		return
	}
	plan, err := s.runtime.Scheduler.ConfirmRevision(r.Context(), r.PathValue("id"), r.PathValue("plan"), input.Revision)
	s.result(w, plan, err)
}

func (s *Server) cancelPlan(w http.ResponseWriter, r *http.Request) {
	plan, err := s.runtime.Scheduler.Cancel(r.Context(), r.PathValue("id"), r.PathValue("plan"))
	s.result(w, plan, err)
}
func (s *Server) createDraft(w http.ResponseWriter, r *http.Request) {
	var input application.DraftPlanRequest
	if s.decodeRuntimeInput(w, r, &input) {
		plan, err := s.runtime.Planning.Draft(r.Context(), r.PathValue("id"), input)
		s.result(w, plan, err)
	}
}
func (s *Server) editDraft(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Revision int64               `json:"revision"`
		Nodes    []chatroom.PlanNode `json:"nodes"`
	}
	if s.decodeRuntimeInput(w, r, &input) {
		plan, err := s.runtime.Planning.Edit(r.Context(), r.PathValue("id"), r.PathValue("plan"), input.Revision, input.Nodes)
		s.result(w, plan, err)
	}
}
func (s *Server) configureOrchestration(w http.ResponseWriter, r *http.Request) {
	var input application.OrchestrationPatch
	if !s.decodeRuntimeInput(w, r, &input) {
		return
	}
	room, err := s.runtime.Planning.Configure(r.Context(), r.PathValue("id"), input)
	s.result(w, room, err)
}
func (s *Server) resumePlan(w http.ResponseWriter, r *http.Request) {
	var input struct {
		NodeID string   `json:"node_id"`
		Action string   `json:"action"`
		Note   string   `json:"note"`
		Paths  []string `json:"paths,omitempty"`
	}
	if s.decodeRuntimeInput(w, r, &input) {
		var plan chatroom.ExecutionPlan
		var err error
		if input.Action == "recheck" {
			plan, err = s.runtime.Scheduler.Recheck(r.Context(), r.PathValue("id"), r.PathValue("plan"), input.NodeID, input.Paths)
		} else {
			plan, err = s.runtime.Scheduler.Resume(r.Context(), r.PathValue("id"), r.PathValue("plan"), input.NodeID, input.Action, input.Note)
		}
		s.result(w, plan, err)
	}
}
