package restapi

import (
	"net/http"
	"strconv"

	"github.com/suxuan/suxuan/src/backend/studio/application"
)

func (s *Server) listMessages(w http.ResponseWriter, r *http.Request) {
	after := int64(0)
	if text := r.URL.Query().Get("after_seq"); text != "" {
		v, err := strconv.ParseInt(text, 10, 64)
		if err != nil || v < 0 {
			s.writeJSON(w, http.StatusBadRequest, 10001, "after_seq must be a nonnegative integer", nil)
			return
		}
		after = v
	}
	if _, err := s.runtime.Workspace.GetRoom(r.Context(), r.PathValue("id")); err != nil {
		s.runtimeError(w, err)
		return
	}
	v, err := s.runtime.Workspace.MessagesAfter(r.Context(), r.PathValue("id"), after)
	s.result(w, map[string]any{"messages": v}, err)
}
func (s *Server) postMessage(w http.ResponseWriter, r *http.Request) {
	var input application.PostMessageRequest
	if !s.decodeRuntimeInput(w, r, &input) {
		return
	}
	room, err := s.runtime.Workspace.GetRoom(r.Context(), r.PathValue("id"))
	if err != nil {
		s.runtimeError(w, err)
		return
	}
	if room.AlwaysUseHost || len(input.AgentIDs) > 0 || input.MentionAll {
		s.writeJSON(w, http.StatusBadRequest, 10001, "请通过 plans/draft 提交协作任务", nil)
		return
	}
	v, err := s.runtime.Workspace.PostMessage(r.Context(), r.PathValue("id"), input)
	s.created(w, v, err)
}
func (s *Server) cancelRoom(w http.ResponseWriter, r *http.Request) {
	if _, err := s.runtime.Workspace.GetRoom(r.Context(), r.PathValue("id")); err != nil {
		s.runtimeError(w, err)
		return
	}
	s.result(w, map[string]string{"id": r.PathValue("id")}, s.runtime.Workspace.CancelRoom(r.Context(), r.PathValue("id")))
}
func (s *Server) stopTurn(w http.ResponseWriter, r *http.Request) {
	s.result(w, map[string]string{"id": r.PathValue("id")}, s.runtime.Workspace.CancelAgent(r.Context(), r.PathValue("id")))
}
func (s *Server) newSession(w http.ResponseWriter, r *http.Request) {
	v, err := s.runtime.Workspace.NewSession(r.Context(), r.PathValue("id"))
	s.result(w, v, err)
}
func (s *Server) gitDiff(w http.ResponseWriter, r *http.Request) {
	room, err := s.runtime.Workspace.GetRoom(r.Context(), r.PathValue("id"))
	if err != nil {
		s.runtimeError(w, err)
		return
	}
	s.readProjectDiff(w, r, room.ProjectID)
}

func (s *Server) resetRoomSession(w http.ResponseWriter, r *http.Request) {
	var input struct {
		SessionID string `json:"session_id"`
	}
	if !s.decodeRuntimeInput(w, r, &input) {
		return
	}
	room, err := s.runtime.Workspace.ResetRoomSession(r.Context(), r.PathValue("id"), input.SessionID)
	s.result(w, room, err)
}
