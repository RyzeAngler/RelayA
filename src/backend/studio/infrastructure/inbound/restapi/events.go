package restapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

func (s *Server) eventsHandler(w http.ResponseWriter, r *http.Request) {
	events, unsubscribe := s.runtime.Events.Subscribe()
	defer unsubscribe()
	controller := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache, no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	if !s.writeHeartbeat(w, controller) {
		return
	}
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case event, ok := <-events:
			if !ok {
				return
			}
			data, err := json.Marshal(event)
			if err != nil {
				s.config.Logger.Error("encode studio event failed", "error", err)
				return
			}
			if err := controller.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
				s.config.Logger.Debug("set studio event write deadline failed", "error", err)
			}
			if _, err := fmt.Fprintf(w, "id: %s\nevent: %s\ndata: %s\n\n", event.ID, event.Type, data); err != nil {
				s.config.Logger.Debug("write studio event failed", "error", err)
				return
			}
			if err := controller.Flush(); err != nil {
				s.config.Logger.Debug("flush studio event failed", "error", err)
				return
			}
		case <-ticker.C:
			if !s.writeHeartbeat(w, controller) {
				return
			}
		}
	}
}

func (s *Server) writeHeartbeat(w http.ResponseWriter, controller *http.ResponseController) bool {
	if err := controller.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
		s.config.Logger.Debug("set studio SSE write deadline failed", "error", err)
	}
	if _, err := fmt.Fprint(w, ": suxuan-studio heartbeat\n\n"); err != nil {
		s.config.Logger.Debug("write studio SSE heartbeat failed", "error", err)
		return false
	}
	if err := controller.Flush(); err != nil {
		s.config.Logger.Debug("flush studio SSE heartbeat failed", "error", err)
		return false
	}
	return true
}
