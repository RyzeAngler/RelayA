package restapi

import (
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"net/http"
)

func (s *Server) checkAgentRelease(w http.ResponseWriter, r *http.Request) {
	if s.runtime.Releases == nil {
		s.writeJSON(w, http.StatusServiceUnavailable, 10009, "版本检查服务不可用", nil)
		return
	}
	snapshot, err := s.runtime.Catalog.CatalogSnapshot(r.Context(), false)
	if err != nil {
		s.runtimeError(w, err)
		return
	}
	for _, entry := range snapshot.Agents {
		if entry.AgentType != agentruntime.AgentType(r.PathValue("type")) || entry.Executable == "" {
			continue
		}
		result, err := s.runtime.Releases.Check(r.Context(), entry)
		if err != nil {
			s.writeJSON(w, http.StatusBadGateway, 10009, err.Error(), nil)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		s.writeJSON(w, http.StatusOK, 0, "OK", result)
		return
	}
	s.writeJSON(w, http.StatusNotFound, 10006, "未扫描到该 CLI", nil)
}
