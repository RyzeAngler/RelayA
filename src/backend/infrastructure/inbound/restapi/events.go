package restapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/relaya/relaya/src/backend/application"
)

func (s *Server) eventStream(w http.ResponseWriter, r *http.Request) {
	if !s.requireMethod(w, r, http.MethodGet) {
		return
	}
	if !strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
		s.writeError(w, r, &APIError{Code: CodeUnsupportedMediaType, HTTPStatus: http.StatusNotAcceptable, Message: "Accept must include text/event-stream"})
		return
	}
	if s.events == nil {
		s.writeError(w, r, &APIError{Code: CodeServiceUnavailable, HTTPStatus: http.StatusServiceUnavailable, Message: "event stream is unavailable"})
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		s.writeError(w, r, &APIError{Code: CodeServiceUnavailable, HTTPStatus: http.StatusServiceUnavailable, Message: "streaming is unavailable"})
		return
	}
	filters := splitCSV(r.URL.Query().Get("types"))
	history, stream, unsubscribe, expired := s.events.SubscribeResources(r.Header.Get("Last-Event-ID"), 128)
	if expired {
		value := &APIError{Code: CodeEventCursorExpired, HTTPStatus: http.StatusGone, Message: "event cursor expired; reload resource snapshots"}
		writeEnvelope(w, value.HTTPStatus, failureEnvelope(requestID(r), value))
		return
	}
	defer unsubscribe()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	for _, value := range history {
		if matchesEvent(value.Type, filters) {
			writeSSE(w, requestID(r), value)
		}
	}
	flusher.Flush()
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case value, open := <-stream:
			if !open {
				return
			}
			if !matchesEvent(value.Type, filters) {
				continue
			}
			writeSSE(w, requestID(r), value)
			flusher.Flush()
		case <-heartbeat.C:
			_, _ = fmt.Fprintf(w, ": heartbeat %d\n\n", time.Now().Unix())
			flusher.Flush()
		}
	}
}

func writeSSE(w http.ResponseWriter, requestID string, value application.ResourceEvent) {
	encoded, err := json.Marshal(successEnvelope(requestID, value))
	if err != nil {
		return
	}
	_, _ = fmt.Fprintf(w, "id: %s\nevent: %s\ndata: %s\n\n", sanitizeSSE(value.EventID), sanitizeSSE(value.Type), encoded)
}

func matchesEvent(eventType string, filters []string) bool {
	if len(filters) == 0 {
		return true
	}
	for _, filter := range filters {
		if filter == eventType || (strings.HasSuffix(filter, "*") && strings.HasPrefix(eventType, strings.TrimSuffix(filter, "*"))) {
			return true
		}
	}
	return false
}

func sanitizeSSE(value string) string {
	value = strings.ReplaceAll(value, "\r", "")
	return strings.ReplaceAll(value, "\n", "")
}
