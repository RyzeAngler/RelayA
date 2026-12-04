package application

import (
	"context"
	"fmt"
	"strings"

	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

// MemoryEntry is exactly one line of the human-readable shared memory file.
type MemoryEntry struct {
	Timestamp string `json:"timestamp"`
	Agent     string `json:"agent"`
	Content   string `json:"content"`
}

type MemoryRequest struct {
	RequestID       string `json:"request_id"`
	Content         string `json:"content"`
	SourceMessageID string `json:"source_message_id,omitempty"`
}

type MemoryFileStore interface {
	ListMemory(context.Context, string, string, string) ([]MemoryEntry, error)
	AppendMemory(context.Context, string, string, string, string, MemoryEntry) (MemoryEntry, error)
}

type MemoryAttribution interface {
	MemoryAuthor(context.Context, string, string, string, string) (string, error)
}

type SessionMemoryService struct {
	rooms    RoomStore
	projects ProjectStore
	messages MemoryAttribution
	files    MemoryFileStore
}

func NewSessionMemoryService(rooms RoomStore, projects ProjectStore, messages MemoryAttribution, files MemoryFileStore) *SessionMemoryService {
	return &SessionMemoryService{rooms, projects, messages, files}
}

func (s *SessionMemoryService) root(ctx context.Context, roomID, session string) (string, error) {
	r, err := s.rooms.GetRoom(ctx, roomID)
	if err != nil {
		return "", err
	}
	if !chatroom.IsFileSession(session) || r.ActiveSessionID != session {
		return "", chatroom.ErrConflict
	}
	p, err := s.projects.GetProject(ctx, r.ProjectID)
	return p.RootPath, err
}

func (s *SessionMemoryService) List(ctx context.Context, room, session string) ([]MemoryEntry, error) {
	root, err := s.root(ctx, room, session)
	if err != nil {
		return nil, err
	}
	return s.files.ListMemory(ctx, root, room, session)
}

func (s *SessionMemoryService) Append(ctx context.Context, room, session string, request MemoryRequest) (MemoryEntry, error) {
	entry := MemoryEntry{Agent: "user", Content: request.Content}
	root, err := s.root(ctx, room, session)
	if err != nil {
		return entry, err
	}
	if !chatroom.IsFileSession(request.RequestID) || strings.TrimSpace(entry.Content) == "" || len(entry.Content) > 64<<10 {
		return entry, fmt.Errorf("%w: 共享记忆需要请求凭据及 1 到 65536 字节的内容", chatroom.ErrInvalidArgument)
	}
	if request.SourceMessageID != "" {
		entry.Agent, err = s.messages.MemoryAuthor(ctx, room, session, request.SourceMessageID, entry.Content)
		if err != nil {
			return entry, err
		}
	}
	return s.files.AppendMemory(ctx, root, room, session, request.RequestID, entry)
}
