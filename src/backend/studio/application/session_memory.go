package application

import (
	"context"
	"fmt"
	"strings"

	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

// MemoryEntry adds the storage identity and revision to the public JSONL fields.
type MemoryEntry struct {
	Timestamp string `json:"timestamp"`
	Agent     string `json:"agent"`
	Content   string `json:"content"`
	ID        string `json:"id,omitempty"`
	Version   int    `json:"version,omitempty"`
}

type MemoryRequest struct {
	RequestID       string `json:"request_id"`
	Content         string `json:"content"`
	SourceMessageID string `json:"source_message_id,omitempty"`
}

type MemoryChangeRequest struct {
	RequestID       string `json:"request_id"`
	ExpectedVersion int    `json:"expected_version"`
	Content         string `json:"content,omitempty"`
}

type MemoryChangeReceipt struct {
	ID      string `json:"id"`
	Version int    `json:"version"`
	Digest  string `json:"digest"`
	Status  string `json:"status"`
}

type MemoryFileStore interface {
	ListMemory(context.Context, string, string, string) ([]MemoryEntry, error)
	AppendMemory(context.Context, string, string, string, string, MemoryEntry) (MemoryEntry, error)
	ChangeMemory(context.Context, string, string, string, string, string, MemoryChangeRequest) (MemoryChangeReceipt, error)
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

func (s *SessionMemoryService) Change(ctx context.Context, room, session, item, kind string, req MemoryChangeRequest) (MemoryChangeReceipt, error) {
	var receipt MemoryChangeReceipt
	root, err := s.root(ctx, room, session)
	if err != nil {
		return receipt, err
	}
	if !chatroom.IsFileSession(item) || !chatroom.IsFileSession(req.RequestID) || req.ExpectedVersion < 1 {
		return receipt, fmt.Errorf("%w: 共享记忆需要有效的条目、操作凭据和预期版本", chatroom.ErrInvalidArgument)
	}
	switch kind {
	case "edit":
		if strings.TrimSpace(req.Content) == "" || len(req.Content) > 64<<10 {
			return receipt, fmt.Errorf("%w: 共享记忆需要 1 到 65536 字节的内容", chatroom.ErrInvalidArgument)
		}
	case "delete":
		if req.Content != "" {
			return receipt, chatroom.ErrInvalidArgument
		}
	default:
		return receipt, chatroom.ErrInvalidArgument
	}
	return s.files.ChangeMemory(ctx, root, room, session, item, kind, req)
}
