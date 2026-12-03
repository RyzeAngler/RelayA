package restapi

import (
	"errors"
	"net/http"

	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

func (s *Server) registerWorkspaceRoutes(mux *http.ServeMux) {
	root := "/api/studio/v1"
	mux.HandleFunc("GET "+root+"/projects", s.listProjects)
	mux.HandleFunc("POST "+root+"/projects", s.createProject)
	mux.HandleFunc("GET "+root+"/projects/{id}", s.getProject)
	mux.HandleFunc("GET "+root+"/projects/{id}/diff", s.projectDiff)
	mux.HandleFunc("PATCH "+root+"/projects/{id}", s.updateProject)
	mux.HandleFunc("DELETE "+root+"/projects/{id}", s.deleteProject)
	mux.HandleFunc("GET "+root+"/projects/{id}/rooms", s.listRooms)
	mux.HandleFunc("POST "+root+"/projects/{id}/rooms", s.createRoom)
	mux.HandleFunc("GET "+root+"/rooms/{id}", s.getRoom)
	mux.HandleFunc("PATCH "+root+"/rooms/{id}", s.renameRoom)
	mux.HandleFunc("DELETE "+root+"/rooms/{id}", s.deleteRoom)
	mux.HandleFunc("POST "+root+"/rooms/{id}/new-session", s.resetRoomSession)
	mux.HandleFunc("GET "+root+"/rooms/{id}/agents", s.listRoomAgents)
	mux.HandleFunc("POST "+root+"/rooms/{id}/agents", s.addRoomAgent)
	mux.HandleFunc("DELETE "+root+"/room-agents/{id}", s.removeRoomAgent)
	mux.HandleFunc("PATCH "+root+"/room-agents/{id}", s.patchRoomAgent)
	mux.HandleFunc("GET "+root+"/rooms/{id}/messages", s.listMessages)
	mux.HandleFunc("POST "+root+"/rooms/{id}/messages", s.postMessage)
	mux.HandleFunc("POST "+root+"/rooms/{id}/cancel", s.cancelRoom)
	mux.HandleFunc("POST "+root+"/room-agents/{id}/stop-turn", s.stopTurn)
	mux.HandleFunc("POST "+root+"/room-agents/{id}/new-session", s.newSession)
	mux.HandleFunc("GET "+root+"/rooms/{id}/git-diff", s.gitDiff)
	mux.HandleFunc("GET "+root+"/projects/{id}/consensus", s.listConsensus)
	mux.HandleFunc("POST "+root+"/projects/{id}/consensus", s.createConsensus)
	mux.HandleFunc("PATCH "+root+"/consensus/{id}", s.updateConsensus)
	mux.HandleFunc("DELETE "+root+"/consensus/{id}", s.deleteConsensus)
}
func (s *Server) result(w http.ResponseWriter, data any, err error) {
	if err != nil {
		s.runtimeError(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, 0, "OK", data)
}
func (s *Server) listProjects(w http.ResponseWriter, r *http.Request) {
	values, err := s.runtime.Workspace.ListProjects(r.Context())
	s.result(w, map[string]any{"projects": values}, err)
}
func (s *Server) createProject(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Name     string  `json:"name"`
		RootPath string  `json:"root_path"`
		Budget   float64 `json:"budget_limit_usd"`
	}
	if !s.decodeRuntimeInput(w, r, &input) {
		return
	}
	value, err := s.runtime.Workspace.CreateProject(r.Context(), chatroom.Project{Name: input.Name, RootPath: input.RootPath, BudgetLimitUSD: input.Budget})
	s.created(w, value, err)
}
func (s *Server) created(w http.ResponseWriter, data any, err error) {
	if err != nil {
		s.runtimeError(w, err)
		return
	}
	s.writeJSON(w, http.StatusCreated, 0, "OK", data)
}
func (s *Server) getProject(w http.ResponseWriter, r *http.Request) {
	v, err := s.runtime.Workspace.GetProject(r.Context(), r.PathValue("id"))
	s.result(w, v, err)
}
func (s *Server) projectDiff(w http.ResponseWriter, r *http.Request) {
	s.readProjectDiff(w, r, r.PathValue("id"))
}
func (s *Server) readProjectDiff(w http.ResponseWriter, r *http.Request, projectID string) {
	project, err := s.runtime.Workspace.GetProject(r.Context(), projectID)
	if err != nil {
		s.runtimeError(w, err)
		return
	}
	diff, err := s.runtime.Diffs.ReadDiff(r.Context(), project.RootPath)
	if errors.Is(err, chatroom.ErrNotGitRepository) {
		diff = chatroom.GitDiff{}
		err = nil
	}
	s.result(w, diff, err)
}
func (s *Server) updateProject(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Name   *string  `json:"name"`
		Budget *float64 `json:"budget_limit_usd"`
	}
	if !s.decodeRuntimeInput(w, r, &input) {
		return
	}
	v, err := s.runtime.Workspace.GetProject(r.Context(), r.PathValue("id"))
	if err != nil {
		s.runtimeError(w, err)
		return
	}
	if input.Name != nil {
		v.Name = *input.Name
	}
	if input.Budget != nil {
		v.BudgetLimitUSD = *input.Budget
	}
	v, err = s.runtime.Workspace.UpdateProject(r.Context(), v)
	s.result(w, v, err)
}
func (s *Server) deleteProject(w http.ResponseWriter, r *http.Request) {
	s.result(w, map[string]string{"id": r.PathValue("id")}, s.runtime.Workspace.DeleteProject(r.Context(), r.PathValue("id")))
}
