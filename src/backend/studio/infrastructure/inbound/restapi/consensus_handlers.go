package restapi

import (
	"net/http"

	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

func (s *Server) listConsensus(w http.ResponseWriter, r *http.Request) {
	if _, err := s.runtime.Workspace.GetProject(r.Context(), r.PathValue("id")); err != nil {
		s.runtimeError(w, err)
		return
	}
	v, err := s.runtime.Workspace.ListConsensus(r.Context(), r.PathValue("id"))
	s.result(w, map[string]any{"items": v}, err)
}

type consensusInput struct {
	Category        *string `json:"category"`
	Title           *string `json:"title"`
	Content         *string `json:"content"`
	SourceMessageID *string `json:"source_message_id"`
	Pinned          *bool   `json:"pinned"`
	Revision        int64   `json:"revision"`
}

func (i consensusInput) apply(v chatroom.ConsensusItem) chatroom.ConsensusItem {
	if i.Category != nil {
		v.Category = *i.Category
	}
	if i.Title != nil {
		v.Title = *i.Title
	}
	if i.Content != nil {
		v.Content = *i.Content
	}
	if i.SourceMessageID != nil {
		v.SourceMessageID = *i.SourceMessageID
	}
	if i.Pinned != nil {
		v.Pinned = *i.Pinned
	}
	return v
}
func (s *Server) createConsensus(w http.ResponseWriter, r *http.Request) {
	var input consensusInput
	if !s.decodeRuntimeInput(w, r, &input) {
		return
	}
	v, err := s.runtime.Workspace.SaveConsensus(r.Context(), input.apply(chatroom.ConsensusItem{ProjectID: r.PathValue("id")}))
	s.created(w, v, err)
}
func (s *Server) updateConsensus(w http.ResponseWriter, r *http.Request) {
	var input consensusInput
	if !s.decodeRuntimeInput(w, r, &input) {
		return
	}
	v, err := s.runtime.Workspace.GetConsensus(r.Context(), r.PathValue("id"))
	if err != nil {
		s.runtimeError(w, err)
		return
	}
	if input.Revision < 1 {
		s.runtimeError(w, chatroom.ErrConflict)
		return
	}
	// The repository compares this expected revision in the UPDATE itself.
	v.Revision = input.Revision
	v, err = s.runtime.Workspace.SaveConsensus(r.Context(), input.apply(v))
	s.result(w, v, err)
}
func (s *Server) deleteConsensus(w http.ResponseWriter, r *http.Request) {
	s.result(w, map[string]string{"id": r.PathValue("id")}, s.runtime.Workspace.DeleteConsensus(r.Context(), r.PathValue("id")))
}
