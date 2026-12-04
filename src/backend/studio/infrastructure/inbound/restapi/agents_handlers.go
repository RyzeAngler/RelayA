package restapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
)

func (s *Server) registerRuntimeRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/studio/v1/agents/catalog", s.agentsCatalog)
	mux.HandleFunc("POST /api/studio/v1/agents/catalog/refresh", s.agentsCatalog)
	mux.HandleFunc("GET /api/studio/v1/agents/{type}/release", s.checkAgentRelease)
	mux.HandleFunc("GET /api/studio/v1/agents/{type}/models", s.agentModels)
	mux.HandleFunc("GET /api/studio/v1/background-services", s.listBackgroundServices)
	mux.HandleFunc("POST /api/studio/v1/background-services", s.registerBackgroundService)
	mux.HandleFunc("DELETE /api/studio/v1/background-services", s.deleteBackgroundService)
	mux.HandleFunc("GET /api/studio/v1/background-services/{id}", s.getBackgroundService)
	mux.HandleFunc("DELETE /api/studio/v1/background-services/{id}", s.deleteBackgroundService)
	mux.HandleFunc("POST /api/studio/v1/background-services/{id}/{action}", s.backgroundServiceAction)
	mux.HandleFunc("GET /api/studio/v1/background-services/discovered", s.discoverProcesses)
	mux.HandleFunc("POST /api/studio/v1/background-services/discovered/{pid}/terminate", s.terminateDiscoveredProcess)
}

func (s *Server) agentModels(w http.ResponseWriter, r *http.Request) {
	if s.runtime.Models == nil {
		s.writeJSON(w, http.StatusServiceUnavailable, 10009, "模型探测服务不可用", nil)
		return
	}
	value, err := s.runtime.Models.Models(r.Context(), agentruntime.AgentType(r.PathValue("type")), r.URL.Query().Get("refresh") == "1")
	s.result(w, value, err)
}

func (s *Server) agentsCatalog(w http.ResponseWriter, r *http.Request) {
	value, err := s.runtime.Catalog.CatalogSnapshot(r.Context(), r.Method == http.MethodPost)
	s.result(w, value, err)
}
func (s *Server) listBackgroundServices(w http.ResponseWriter, r *http.Request) {
	values, err := s.runtime.Services.List(r.Context())
	if err != nil {
		s.runtimeError(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, 0, "OK", map[string]any{"services": values})
}
func (s *Server) getBackgroundService(w http.ResponseWriter, r *http.Request) {
	value, err := s.runtime.Services.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.runtimeError(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, 0, "OK", value)
}

type serviceInput struct {
	Name       string   `json:"name"`
	Command    string   `json:"command"`
	Args       []string `json:"args"`
	WorkingDir string   `json:"working_dir"`
	PortHint   int      `json:"port_hint"`
}

func (s *Server) registerBackgroundService(w http.ResponseWriter, r *http.Request) {
	input := serviceInput{}
	if !s.decodeRuntimeInput(w, r, &input) {
		return
	}
	value, err := s.runtime.Services.Register(r.Context(), agentruntime.BackgroundService{
		Name: input.Name, Command: input.Command, Args: input.Args, WorkingDir: input.WorkingDir, PortHint: input.PortHint})
	if err != nil {
		s.runtimeError(w, err)
		return
	}
	s.writeJSON(w, http.StatusCreated, 0, "OK", value)
}
func (s *Server) deleteBackgroundService(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		var input struct {
			ID string `json:"id"`
		}
		if !s.decodeRuntimeInput(w, r, &input) {
			return
		}
		id = input.ID
	}
	if id == "" {
		s.writeJSON(w, http.StatusBadRequest, 10001, "service id is required", nil)
		return
	}
	if err := s.runtime.Services.Delete(r.Context(), id); err != nil {
		s.runtimeError(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, 0, "OK", map[string]string{"id": id})
}
func (s *Server) backgroundServiceAction(w http.ResponseWriter, r *http.Request) {
	actions := map[string]func(){
		"start": func() {
			value, err := s.runtime.Services.Start(r.Context(), r.PathValue("id"))
			s.writeServiceResult(w, value, err)
		},
		"stop": func() {
			value, err := s.runtime.Services.Stop(r.Context(), r.PathValue("id"))
			s.writeServiceResult(w, value, err)
		},
		"restart": func() {
			value, err := s.runtime.Services.Restart(r.Context(), r.PathValue("id"))
			s.writeServiceResult(w, value, err)
		},
	}
	action := actions[r.PathValue("action")]
	if action == nil {
		s.writeJSON(w, http.StatusNotFound, 10006, "unknown background service action", nil)
		return
	}
	action()
}
func (s *Server) writeServiceResult(w http.ResponseWriter, value agentruntime.BackgroundService, err error) {
	if err != nil {
		s.runtimeError(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, 0, "OK", value)
}
func (s *Server) discoverProcesses(w http.ResponseWriter, r *http.Request) {
	values, err := s.runtime.Services.Discover(r.Context())
	if err != nil {
		s.runtimeError(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, 0, "OK", map[string]any{"processes": values})
}
func (s *Server) terminateDiscoveredProcess(w http.ResponseWriter, r *http.Request) {
	pid, err := strconv.Atoi(r.PathValue("pid"))
	if err != nil || pid < 1 {
		s.writeJSON(w, http.StatusBadRequest, 10001, "positive process id is required", nil)
		return
	}
	var input struct {
		Identity  string `json:"identity"`
		Confirmed bool   `json:"confirmed"`
	}
	if !s.decodeRuntimeInput(w, r, &input) {
		return
	}
	if input.Identity == "" {
		s.writeJSON(w, http.StatusBadRequest, 10001, "process identity is required", nil)
		return
	}
	if err := s.runtime.Services.TerminateDiscovered(r.Context(), pid, input.Identity, input.Confirmed); err != nil {
		s.runtimeError(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, 0, "OK", map[string]int{"pid": pid})
}
func (s *Server) decodeRuntimeInput(w http.ResponseWriter, r *http.Request, value any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		s.inputDecodeError(w, err, "invalid request JSON")
		return false
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		s.inputDecodeError(w, err, "request must contain one JSON object")
		return false
	}
	return true
}

func (s *Server) inputDecodeError(w http.ResponseWriter, err error, message string) {
	status := http.StatusBadRequest
	var limit *http.MaxBytesError
	if errors.As(err, &limit) {
		status, message = http.StatusRequestEntityTooLarge, "request JSON exceeds 1 MiB"
	}
	s.writeJSON(w, status, 10001, message, nil)
}
