package restapi

import (
	"net/http"

	"github.com/suxuan/suxuan/src/backend/pkg/httpcors"
)

func (s *Server) corsMiddleware(next http.Handler) http.Handler {
	origin := s.config.AllowedOrigin
	if origin == "" && s.config.Address != "" {
		origin = "http://" + s.config.Address
	}
	// In-memory handler fixtures have no bound address. Production Serve
	// requires a loopback address, which also supplies the default UI origin.
	if origin == "" {
		return next
	}
	cors, err := httpcors.New(origin)
	var wrapped http.Handler
	if err == nil {
		wrapped = cors(next)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err != nil || !s.localOriginAllowed(r) {
			w.Header().Add("Vary", "Origin")
			value := &APIError{
				Code: CodeForbidden, HTTPStatus: http.StatusForbidden,
				Message: "request origin is not allowed",
			}
			writeEnvelope(w, value.HTTPStatus, failureEnvelope(requestID(r), value))
			return
		}
		wrapped.ServeHTTP(w, r)
	})
}
