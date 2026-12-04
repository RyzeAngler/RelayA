package restapi

import (
	"context"
	"net/http"

	"github.com/suxuan/suxuan/src/backend/studio/application"
)

type SessionMemory interface {
	List(context.Context, string, string) ([]application.MemoryEntry, error)
	Append(context.Context, string, string, application.MemoryRequest) (application.MemoryEntry, error)
}

func (s *Server) registerMemoryRoutes(mux *http.ServeMux) {
	const memory = "/api/studio/v1/rooms/{id}/sessions/{session}/memory"
	mux.HandleFunc("GET "+memory, func(w http.ResponseWriter, r *http.Request) {
		records, err := s.runtime.Memory.List(r.Context(), r.PathValue("id"), r.PathValue("session"))
		s.result(w, map[string]any{"entries": records}, err)
	})
	mux.HandleFunc("POST "+memory, func(w http.ResponseWriter, r *http.Request) {
		var input application.MemoryRequest
		if s.decodeRuntimeInput(w, r, &input) {
			record, err := s.runtime.Memory.Append(r.Context(), r.PathValue("id"), r.PathValue("session"), input)
			s.result(w, record, err)
		}
	})
}
