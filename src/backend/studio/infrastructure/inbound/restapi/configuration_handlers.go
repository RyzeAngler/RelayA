package restapi

import "net/http"

func (s *Server) registerConfigurationRoutes(mux *http.ServeMux) {
	retired := func(w http.ResponseWriter, _ *http.Request) {
		s.writeJSON(w, http.StatusGone, 10010, "机器级配置已停用。CLI 路径来自本机扫描，模型默认由 CLI 决定。", nil)
	}
	mux.HandleFunc("GET /api/studio/v1/agents/{type}/config", retired)
	mux.HandleFunc("PATCH /api/studio/v1/agents/{type}/config", retired)
}
