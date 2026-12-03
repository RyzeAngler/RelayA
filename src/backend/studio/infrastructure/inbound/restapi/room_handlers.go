package restapi

import (
	"fmt"
	"net/http"

	"github.com/google/uuid"
	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

func (s *Server) listRooms(w http.ResponseWriter, r *http.Request) {
	if _, err := s.runtime.Workspace.GetProject(r.Context(), r.PathValue("id")); err != nil {
		s.runtimeError(w, err)
		return
	}
	v, err := s.runtime.Workspace.ListRooms(r.Context(), r.PathValue("id"))
	s.result(w, map[string]any{"rooms": v}, err)
}

type roomAgentInput struct {
	AgentType       agentruntime.AgentType `json:"agent_type"`
	DisplayName     string                 `json:"display_name"`
	ModelName       string                 `json:"model_name"`
	ReasoningEffort string                 `json:"reasoning_effort"`
	FastMode        bool                   `json:"fast_mode"`
}

func (input roomAgentInput) agent(roomID string) chatroom.RoomAgent {
	return chatroom.RoomAgent{RoomID: roomID, AgentType: input.AgentType, DisplayName: input.DisplayName,
		ModelName: input.ModelName, ReasoningEffort: input.ReasoningEffort, FastMode: input.FastMode}
}

func (s *Server) createRoom(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Title         string                 `json:"title"`
		HostAgentType agentruntime.AgentType `json:"host_agent_type"`
		MaxHops       *int                   `json:"max_handoff_hops"`
		Agents        []roomAgentInput       `json:"agents"`
	}
	if !s.decodeRuntimeInput(w, r, &input) {
		return
	}
	hops := 2
	if input.MaxHops != nil {
		hops = *input.MaxHops
	}
	agents, hostID, err := initialRoomMembers(input.Agents, input.HostAgentType)
	if err != nil {
		s.runtimeError(w, err)
		return
	}
	room, err := s.runtime.Workspace.CreateRoomWithAgents(r.Context(), chatroom.Room{ProjectID: r.PathValue("id"), Title: input.Title, HostAgentID: hostID, MaxHandoffHops: hops}, agents)
	s.created(w, room, err)
}

// A creation request names a provider before its room member has an ID.
func initialRoomMembers(inputs []roomAgentInput, hostType agentruntime.AgentType) ([]chatroom.RoomAgent, string, error) {
	members := make([]chatroom.RoomAgent, 0, len(inputs))
	var hostID string
	for _, input := range inputs {
		member := input.agent("")
		if hostType != "" && member.AgentType == hostType {
			if hostID != "" {
				return nil, "", fmt.Errorf("%w: 默认主持人必须对应一位成员", chatroom.ErrInvalidArgument)
			}
			member.ID = uuid.NewString()
			hostID = member.ID
		}
		members = append(members, member)
	}
	if hostType != "" && hostID == "" {
		return nil, "", fmt.Errorf("%w: 默认主持人必须是已选成员", chatroom.ErrInvalidArgument)
	}
	return members, hostID, nil
}

func (s *Server) renameRoom(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Title string `json:"title"`
	}
	if s.decodeRuntimeInput(w, r, &input) {
		room, err := s.runtime.Workspace.RenameRoom(r.Context(), r.PathValue("id"), input.Title)
		s.result(w, room, err)
	}
}

func (s *Server) patchRoomAgent(w http.ResponseWriter, r *http.Request) {
	var patch application.RoomAgentSettings
	if s.decodeRuntimeInput(w, r, &patch) {
		agent, err := s.runtime.Workspace.PatchRoomAgent(r.Context(), r.PathValue("id"), patch)
		s.result(w, agent, err)
	}
}
func (s *Server) getRoom(w http.ResponseWriter, r *http.Request) {
	room, err := s.runtime.Workspace.GetRoom(r.Context(), r.PathValue("id"))
	if err != nil {
		s.runtimeError(w, err)
		return
	}
	agents, err := s.runtime.Workspace.ListRoomAgents(r.Context(), room.ID)
	s.result(w, map[string]any{"room": room, "agents": agents}, err)
}
func (s *Server) deleteRoom(w http.ResponseWriter, r *http.Request) {
	s.result(w, map[string]string{"id": r.PathValue("id")}, s.runtime.Workspace.DeleteRoom(r.Context(), r.PathValue("id")))
}
func (s *Server) listRoomAgents(w http.ResponseWriter, r *http.Request) {
	if _, err := s.runtime.Workspace.GetRoom(r.Context(), r.PathValue("id")); err != nil {
		s.runtimeError(w, err)
		return
	}
	v, err := s.runtime.Workspace.ListRoomAgents(r.Context(), r.PathValue("id"))
	s.result(w, map[string]any{"agents": v}, err)
}
func (s *Server) addRoomAgent(w http.ResponseWriter, r *http.Request) {
	var input roomAgentInput
	if !s.decodeRuntimeInput(w, r, &input) {
		return
	}
	v, err := s.runtime.Workspace.CreateRoomAgent(r.Context(), input.agent(r.PathValue("id")))
	s.created(w, v, err)
}
func (s *Server) removeRoomAgent(w http.ResponseWriter, r *http.Request) {
	s.result(w, map[string]string{"id": r.PathValue("id")}, s.runtime.Workspace.DeleteRoomAgent(r.Context(), r.PathValue("id")))
}
