package restapi

import (
	"net/http"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/usage"
)

func (s *Server) registerUsageRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/studio/v1/usage/overview", s.usageOverview)
	mux.HandleFunc("GET /api/studio/v1/usage/agents/{type}/summary", s.usageSummary)
	mux.HandleFunc("GET /api/studio/v1/usage/agents/{type}/capabilities", s.usageCapabilities)
	mux.HandleFunc("POST /api/studio/v1/usage/refresh", s.refreshUsage)
}
func (s *Server) usageOverview(w http.ResponseWriter, r *http.Request) {
	v, err := s.runtime.Usage.Overview(r.Context())
	s.result(w, v, err)
}
func (s *Server) usageFilter(w http.ResponseWriter, r *http.Request) (usage.Filter, bool) {
	kind := r.PathValue("type")
	if agentruntime.ValidateAgentType(agentruntime.AgentType(kind)) != nil {
		s.writeJSON(w, http.StatusBadRequest, 10001, "unknown usage agent", nil)
		return usage.Filter{}, false
	}
	filter := usage.Filter{AgentType: kind, ProjectID: r.URL.Query().Get("project_id"), RoomAgentID: r.URL.Query().Get("room_agent_id"), Kind: r.URL.Query().Get("kind")}
	if filter.Kind != "" && filter.Kind != "tool" && filter.Kind != "mcp" && filter.Kind != "skill" && filter.Kind != "rule" {
		s.writeJSON(w, http.StatusBadRequest, 10001, "unknown capability kind", nil)
		return filter, false
	}
	return filter, true
}
func (s *Server) usageSummary(w http.ResponseWriter, r *http.Request) {
	filter, ok := s.usageFilter(w, r)
	if !ok {
		return
	}
	v, err := s.runtime.Usage.Summary(r.Context(), filter)
	s.result(w, v, err)
}
func (s *Server) usageCapabilities(w http.ResponseWriter, r *http.Request) {
	filter, ok := s.usageFilter(w, r)
	if !ok {
		return
	}
	v, err := s.runtime.Usage.Capabilities(r.Context(), filter)
	s.result(w, map[string]any{"agent_type": filter.AgentType, "items": v}, err)
}
func (s *Server) refreshUsage(w http.ResponseWriter, r *http.Request) {
	v, err := s.runtime.Usage.Refresh(r.Context())
	s.result(w, v, err)
}
