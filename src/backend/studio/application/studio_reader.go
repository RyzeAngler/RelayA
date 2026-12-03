package application

import (
	"context"
	"errors"

	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

type StudioReadOnlyReader interface {
	ReadConsensus(context.Context, string) ([]chatroom.ConsensusItem, error)
	ReadMessages(context.Context, string, int64) ([]chatroom.RoomMessage, error)
	ReadGitDiff(context.Context, string) (chatroom.GitDiff, error)
}
type projectReader interface {
	GetProject(context.Context, string) (chatroom.Project, error)
}
type roomReader interface {
	GetRoom(context.Context, string) (chatroom.Room, error)
}
type messageReader interface {
	MessagesAfter(context.Context, string, int64) ([]chatroom.RoomMessage, error)
}
type consensusReader interface {
	ListConsensus(context.Context, string) ([]chatroom.ConsensusItem, error)
}

type StudioReader struct {
	projects  projectReader
	rooms     roomReader
	messages  messageReader
	consensus consensusReader
	git       GitDiffReader
}

func NewStudioReader(projects projectReader, rooms roomReader, messages messageReader, consensus consensusReader, git GitDiffReader) (*StudioReader, error) {
	if projects == nil || rooms == nil || messages == nil || consensus == nil || git == nil {
		return nil, errors.New("studio reader requires project, room, message, consensus and Git readers")
	}
	return &StudioReader{projects: projects, rooms: rooms, messages: messages, consensus: consensus, git: git}, nil
}
func (r *StudioReader) ReadConsensus(ctx context.Context, id string) ([]chatroom.ConsensusItem, error) {
	if _, err := r.projects.GetProject(ctx, id); err != nil {
		return nil, err
	}
	return r.consensus.ListConsensus(ctx, id)
}
func (r *StudioReader) ReadMessages(ctx context.Context, id string, after int64) ([]chatroom.RoomMessage, error) {
	if _, err := r.rooms.GetRoom(ctx, id); err != nil {
		return nil, err
	}
	messages, err := r.messages.MessagesAfter(ctx, id, after)
	if err != nil {
		return nil, err
	}
	committed := []chatroom.RoomMessage{}
	for _, message := range messages {
		if !message.InProgress() {
			committed = append(committed, message)
		}
	}
	return committed, nil
}
func (r *StudioReader) ReadGitDiff(ctx context.Context, id string) (chatroom.GitDiff, error) {
	project, err := r.projects.GetProject(ctx, id)
	if err != nil {
		return chatroom.GitDiff{}, err
	}
	diff, err := r.git.ReadDiff(ctx, project.RootPath)
	if errors.Is(err, chatroom.ErrNotGitRepository) {
		return chatroom.GitDiff{}, nil
	}
	return diff, err
}
