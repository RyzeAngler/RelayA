package restapi

import (
	"net/http"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
)

type NativeInteractionService interface {
	Pending(string) []agentruntime.NativeInteraction
	Answer(string, string, agentruntime.InteractionAnswer) error
}

func (s *Server) registerNativeInteractionRoutes(mux *http.ServeMux) {
	if s.runtime.Interactions == nil {
		return
	}
	const endpoint = "/api/studio/v1/rooms/{room}/native-interactions"
	mux.HandleFunc("GET "+endpoint, func(w http.ResponseWriter, r *http.Request) {
		s.result(w, s.runtime.Interactions.Pending(r.PathValue("room")), nil)
	})
	mux.HandleFunc("POST "+endpoint+"/{interaction}/answer", func(w http.ResponseWriter, r *http.Request) {
		var answer agentruntime.InteractionAnswer
		if s.decodeRuntimeInput(w, r, &answer) {
			s.result(w, nil, s.runtime.Interactions.Answer(r.PathValue("room"), r.PathValue("interaction"), answer))
		}
	})
}
