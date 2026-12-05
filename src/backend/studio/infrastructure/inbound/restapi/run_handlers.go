package restapi

import (
	"context"
	"net/http"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

type RoomRuns interface {
	SubmitRun(context.Context, string, application.PostMessageRequest) (chatroom.Run, error)
	ListRuns(context.Context, string) ([]chatroom.Run, error)
	ArtifactAt(context.Context, string, string, string, string) (string, error)
	Configure(context.Context, string, application.OrchestrationPatch) (chatroom.Room, error)
}

func (s *Server) registerRunRoutes(mux *http.ServeMux) {
	const room = "/api/studio/v1/rooms/{id}"
	mux.HandleFunc("GET "+room+"/runs", func(w http.ResponseWriter, r *http.Request) {
		runs, err := s.runtime.Runs.ListRuns(r.Context(), r.PathValue("id"))
		s.result(w, map[string]any{"runs": runs}, err)
	})
	mux.HandleFunc("POST "+room+"/runs", func(w http.ResponseWriter, r *http.Request) {
		var input application.PostMessageRequest
		if !s.decodeRuntimeInput(w, r, &input) {
			return
		}
		run, err := s.runtime.Runs.SubmitRun(r.Context(), r.PathValue("id"), input)
		s.result(w, run, err)
	})
	mux.HandleFunc("GET "+room+"/runs/{run}/turns/{turn}/artifact", func(w http.ResponseWriter, r *http.Request) {
		content, err := s.runtime.Runs.ArtifactAt(r.Context(), r.PathValue("id"), r.PathValue("run"), r.PathValue("turn"), r.URL.Query().Get("path"))
		s.result(w, map[string]string{"content": content}, err)
	})
	mux.HandleFunc("PATCH "+room+"/orchestration", func(w http.ResponseWriter, r *http.Request) {
		var input application.OrchestrationPatch
		if !s.decodeRuntimeInput(w, r, &input) {
			return
		}
		room, err := s.runtime.Runs.Configure(r.Context(), r.PathValue("id"), input)
		s.result(w, room, err)
	})
}
